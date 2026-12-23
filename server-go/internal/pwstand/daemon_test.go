//go:build !windows

package pwstand

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The texts below are what pw 7.141.1 and its pw code daemon said, run for
// real under a HOME of their own: the stand-in must say them byte for byte,
// since the Studio's handling of them is what the multi-user bed tests.

const (
	unsignedErr    = `stream error: executing request: Post "/api/openai/v1/chat/completions": unsupported protocol scheme ""`
	unsignedNotice = "\nConnection interrupted (executing request: Post \"/api/openai/v1/chat/completions\": unsupported protocol scheme \"\").\nRetrying in about 1s… (attempt 1/10)\n\n"
	expiredNotice  = "\n⚠️ Authentication failed: your sign-in, token or API key is expired or invalid.\nRun `/auth` to sign in again without leaving this session.\n"
	expiredErr     = `authentication expired or invalid (run /auth to sign in again): API error 401 Unauthorized: {"error":"Unauthorized"}`
	noModel        = "model is required: pass one or set a default with the interactive TUI"
	notLive        = "session is not live; attach it first"
)

// home is a person's HOME with nothing in it, and their environment.
func home(t *testing.T) (string, func(string) string) {
	t.Helper()
	dir := t.TempDir()
	env := map[string]string{"HOME": dir, "PWSTAND_RETRY_SCALE": "0"}
	return dir, func(k string) string { return env[k] }
}

// platformFor is a platform that takes key as account's and refuses the rest.
func platformFor(t *testing.T, account, key string) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(401)
			fmt.Fprint(w, Refused)
			return
		}
		switch r.URL.Path {
		case "/api/auth/whoami":
			json.NewEncoder(w).Encode(account)
		case "/api/openai/v1/chat/completions":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":\"answers %s\"}}]}\n\ndata: [DONE]\n\n", account)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func do(t *testing.T, d *daemon, method, path, body string) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	d.ServeHTTP(w, r)
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func session(t *testing.T, d *daemon) string {
	t.Helper()
	code, s := do(t, d, "POST", "/v1/sessions", `{"workspace":"~","model":"stand/model-a"}`)
	if code != 200 {
		t.Fatalf("create: %d %v", code, s)
	}
	return s["id"].(string)
}

// turn sends text and returns the turn's events once it ends.
func turn(t *testing.T, d *daemon, id, text string) []event {
	t.Helper()
	code, m := do(t, d, "POST", "/v1/sessions/"+id+"/messages", `{"text":`+jsonString(text)+`}`)
	if code != 200 {
		t.Fatalf("message: %d %v", code, m)
	}
	tid := m["turnId"]
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		d.mu.Lock()
		var evs []event
		ended := false
		for _, e := range d.sessions[id].events {
			if e["turnId"] == tid {
				evs = append(evs, e)
				if e["turnEnd"] != nil {
					ended = true
				}
			}
		}
		d.mu.Unlock()
		if ended {
			return evs
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the turn did not end")
	return nil
}

func jsonString(s string) string { b, _ := json.Marshal(s); return string(b) }

func ofType(evs []event, typ string) []string {
	var out []string
	for _, e := range evs {
		if e["type"] == typ {
			out = append(out, fmt.Sprint(e["content"]))
		}
	}
	return out
}

func TestUnsignedTurnSaysWhatPwCodeSays(t *testing.T) {
	_, env := home(t)
	d := newTestDaemon(t, env)
	evs := turn(t, d, session(t, d), "hello")
	notices := ofType(evs, "notice")
	if len(notices) != 10 || notices[0] != unsignedNotice {
		t.Fatalf("notices: %d, first %q", len(notices), firstOr(notices))
	}
	if !strings.HasSuffix(notices[9], "(attempt 10/10)\n\n") {
		t.Errorf("last notice: %q", notices[9])
	}
	if errs := ofType(evs, "error"); len(errs) != 1 || errs[0] != unsignedErr {
		t.Errorf("error: %q", errs)
	}
}

func TestExpiredSignInSaysWhatPwCodeSays(t *testing.T) {
	_, env := home(t)
	p := platformFor(t, "ada", "key-ada")
	if err := WriteIdentity(env, "stand", Identity{Server: p.URL, Token: SignInToken("ada", time.Now().Add(-time.Hour))}); err != nil {
		t.Fatal(err)
	}
	d := newTestDaemon(t, env)
	evs := turn(t, d, session(t, d), "hello")
	if n := ofType(evs, "notice"); len(n) != 1 || n[0] != expiredNotice {
		t.Errorf("notice: %q", n)
	}
	if errs := ofType(evs, "error"); len(errs) != 1 || errs[0] != expiredErr {
		t.Errorf("error: %q", errs)
	}
}

// A session keeps the sign-in it started with, and a daemon started again
// gives its sessions the machine's sign-in then, as pw code does.
func TestSessionKeepsItsSignInUntilTheDaemonStartsAgain(t *testing.T) {
	_, env := home(t)
	d := newTestDaemon(t, env)
	old := session(t, d)
	p := platformFor(t, "ada", "key-ada")
	if err := WriteIdentity(env, "stand", Identity{Server: p.URL, APIKey: "key-ada"}); err != nil {
		t.Fatal(err)
	}
	if errs := ofType(turn(t, d, old, "one"), "error"); len(errs) != 1 || errs[0] != unsignedErr {
		t.Errorf("the session from before the sign-in: %q", errs)
	}
	if got := strings.Join(ofType(turn(t, d, session(t, d), "two"), "chunk"), ""); !strings.Contains(got, "answers ada") {
		t.Errorf("a new session: %q", got)
	}
	again := newTestDaemon(t, env)
	if got := strings.Join(ofType(turn(t, again, old, "three"), "chunk"), ""); !strings.Contains(got, "answers ada") {
		t.Errorf("the old session after the daemon started again: %q", got)
	}
}

func TestCreateNeedsAModel(t *testing.T) {
	_, env := home(t)
	code, out := do(t, newTestDaemon(t, env), "POST", "/v1/sessions", `{"workspace":"~"}`)
	if code != 422 || out["detail"] != noModel {
		t.Errorf("%d %v", code, out)
	}
}

// A session a daemon loaded is not live until a message or an attach: its
// MCP servers are not running, and pw code says so.
func TestLoadedSessionIsNotLive(t *testing.T) {
	_, env := home(t)
	id := session(t, newTestDaemon(t, env))
	d := newTestDaemon(t, env)
	code, out := do(t, d, "GET", "/v1/sessions/"+id+"/mcp", "")
	if code != 404 || out["detail"] != notLive {
		t.Errorf("before: %d %v", code, out)
	}
	do(t, d, "POST", "/v1/sessions/"+id+"/attach", "")
	r := httptest.NewRecorder()
	d.ServeHTTP(r, httptest.NewRequest("GET", "/v1/sessions/"+id+"/mcp", nil))
	if r.Code != 200 || strings.TrimSpace(r.Body.String()) != "[]" {
		t.Errorf("after attach: %d %s", r.Code, r.Body.String())
	}
}

func TestMachinePwSignIn(t *testing.T) {
	dir, env := home(t)
	run := func(stdin string, args ...string) (int, string, string) {
		var o, e bytes.Buffer
		m := &Machine{Getenv: env, In: strings.NewReader(stdin), Out: &o, Err: &e}
		return m.Run(args), o.String(), e.String()
	}
	for _, args := range [][]string{{"auth", "whoami"}, {"auth", "token", "--print"}} {
		code, _, errs := run("", args...)
		if code != 1 || !strings.HasSuffix(strings.TrimSpace(errs), "[ERROR] "+NoContext) {
			t.Errorf("%v with no sign-in: %d %q", args, code, errs)
		}
	}
	p := platformFor(t, "ada", "key-ada")
	tok := SignInToken("ada", time.Now().Add(-time.Hour))
	if err := WriteIdentity(env, "stand", Identity{Server: p.URL, Token: tok}); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := run("", "auth", "whoami"); code != 1 || !strings.Contains(errs, "[ERROR] Authentication has expired. Please authenticate again using 'pw auth'.") {
		t.Errorf("whoami, expired: %d %q", code, errs)
	}
	// pw prints an expired token all the same.
	if code, out, _ := run("", "auth", "token", "--print"); code != 0 || strings.TrimSpace(out) != tok {
		t.Errorf("token --print, expired: %d %q", code, out)
	}
	if !strings.HasPrefix(CredentialsFile(env), dir) {
		t.Errorf("credentials at %s", CredentialsFile(env))
	}
}

func firstOr(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

// newTestDaemon is newDaemon for a test: a turn's end saves its session in
// the test's folder, so what is still running as the test ends is stopped,
// nothing queued starts, and the folder goes once every session is idle
// (end saves under the lock it sets idle under). Its cleanup is registered
// after the folder's, so it runs first.
func newTestDaemon(t *testing.T, env func(string) string) *daemon {
	t.Helper()
	d := newDaemon(env)
	t.Cleanup(func() {
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			d.mu.Lock()
			running := 0
			for _, s := range d.sessions {
				s.queue, s.notes = nil, nil
				if s.status == "running" {
					running++
					if s.cancel != nil {
						s.cancel()
					}
				}
			}
			d.mu.Unlock()
			if running == 0 {
				return
			}
			if time.Now().After(deadline) {
				t.Errorf("%d turns still running as the test's folder goes", running)
				return
			}
		}
	})
	return d
}

// signedIn is a daemon whose sessions take ada's sign-in.
func signedIn(t *testing.T) *daemon {
	t.Helper()
	_, env := home(t)
	p := platformFor(t, "ada", "key-ada")
	if err := WriteIdentity(env, "stand", Identity{Server: p.URL, APIKey: "key-ada"}); err != nil {
		t.Fatal(err)
	}
	return newTestDaemon(t, env)
}

// waitFor waits until the session has an event ok takes, and returns it.
func waitFor(t *testing.T, d *daemon, id string, ok func(event) bool) event {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		d.mu.Lock()
		evs := d.sessions[id].events
		d.mu.Unlock()
		for _, e := range evs {
			if ok(e) {
				return e
			}
		}
	}
	t.Fatal("no such event")
	return nil
}

// Text steered into a running turn is read at the turn's next step, or at
// once when asked (Send now, as ctrl+enter in piko), as pw code does; one
// not read yet can be taken back, and with no turn running none is taken.
func TestSteeringIsReadAtTheNextStepOrAtOnce(t *testing.T) {
	d := signedIn(t)
	id := session(t, d)
	base := "/v1/sessions/" + id
	if code, out := do(t, d, "POST", base+"/direction", `{"text":"too soon"}`); code != 200 || out["delivered"] != false {
		t.Fatalf("with no turn running: %d %v", code, out)
	}
	if code, _ := do(t, d, "POST", base+"/direction/now", ""); code != 204 {
		t.Errorf("now, with nothing steered: %d", code)
	}
	started := time.Now()
	_, m := do(t, d, "POST", base+"/messages", `{"text":"take 30s to look"}`)
	tid := m["turnId"]
	_, one := do(t, d, "POST", base+"/direction", `{"text":"also this"}`)
	_, two := do(t, d, "POST", base+"/direction", `{"text":"and that"}`)
	if one["delivered"] != true || one["id"] == "" || two["id"] == one["id"] {
		t.Fatalf("steered: %v %v", one, two)
	}
	if code, out := do(t, d, "POST", base+"/direction/withdraw", `{"ids":[`+jsonString(two["id"].(string))+`]}`); code != 200 || fmt.Sprint(out["withdrawn"]) != fmt.Sprint([]any{two["id"]}) {
		t.Errorf("withdraw: %d %v", code, out)
	}
	// A page opened now reads that the turn runs, since when, and what waits.
	_, queued := do(t, d, "POST", base+"/messages", `{"text":"next turn"}`)
	if _, o := do(t, d, "GET", base, ""); o["turnStartedAt"] == nil || fmt.Sprint(o["steered"]) != fmt.Sprintf("[map[noteId:%s text:also this]]", one["id"]) ||
		fmt.Sprint(o["queued"]) != fmt.Sprintf("[map[text:next turn turnId:%s]]", queued["turnId"]) {
		t.Errorf("detail: %v %v %v", o["turnStartedAt"], o["steered"], o["queued"])
	}
	if code, _ := do(t, d, "POST", base+"/direction/now", ""); code != 204 {
		t.Errorf("now: %d", code)
	}
	note := waitFor(t, d, id, func(e event) bool { return e["type"] == "user_note" })
	if note["content"] != "also this" || note["noteId"] != one["id"] || note["turnId"] != tid {
		t.Errorf("note: %v", note)
	}
	done := waitFor(t, d, id, func(e event) bool { return e["type"] == "done" })
	if done["turnId"] != tid || time.Since(started) > 10*time.Second {
		t.Errorf("done after %s: %v", time.Since(started), done)
	}
	d.mu.Lock()
	read := fmt.Sprint(d.sessions[id].events)
	d.mu.Unlock()
	if strings.Contains(read, "and that") {
		t.Error("the withdrawn text was read")
	}
	if _, out := do(t, d, "POST", base+"/direction/withdraw", `{"ids":[`+jsonString(one["id"].(string))+`]}`); len(out["withdrawn"].([]any)) != 0 {
		t.Errorf("withdrawn after it was read: %v", out)
	}

	waitFor(t, d, id, func(e event) bool { return e["type"] == "done" && e["turnId"] == queued["turnId"] })

	// Without Send now, it waits for the step to end.
	_, m = do(t, d, "POST", base+"/messages", `{"text":"take 1s again"}`)
	_, three := do(t, d, "POST", base+"/direction", `{"text":"after the step"}`)
	note = waitFor(t, d, id, func(e event) bool { return e["noteId"] == three["id"] })
	chunks := ofType(turn(t, d, id, "last"), "chunk")
	if note["turnId"] != m["turnId"] || len(chunks) != 1 {
		t.Errorf("note %v, then %q", note, chunks)
	}
}

// A message sent while a turn runs waits, and is the next turn.
func TestAMessageSentDuringATurnIsTheNextTurn(t *testing.T) {
	d := signedIn(t)
	id := session(t, d)
	_, first := do(t, d, "POST", "/v1/sessions/"+id+"/messages", `{"text":"take 1s first"}`)
	_, second := do(t, d, "POST", "/v1/sessions/"+id+"/messages", `{"text":"second"}`)
	if first["queued"] != false || second["queued"] != true {
		t.Fatalf("%v %v", first, second)
	}
	waitFor(t, d, id, func(e event) bool { return e["type"] == "done" && e["turnId"] == first["turnId"] })
	e := waitFor(t, d, id, func(e event) bool { return e["type"] == "user_message" && e["turnId"] == second["turnId"] })
	waitFor(t, d, id, func(e event) bool { return e["type"] == "done" && e["turnId"] == second["turnId"] })
	if e["content"] != "second" {
		t.Errorf("%v", e)
	}
}

// A daemon from an older pw code, as ~/.pw-code-lacks names it: without
// direction/now it has no such route, and without turn-started its detail
// does not say when the running turn began.
func TestAnOlderDaemonLacksWhatItNames(t *testing.T) {
	dir, env := home(t)
	p := platformFor(t, "ada", "key-ada")
	if err := WriteIdentity(env, "stand", Identity{Server: p.URL, APIKey: "key-ada"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".pw-code-lacks"), []byte("direction-now turn-started\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := newTestDaemon(t, env)
	id := session(t, d)
	base := "/v1/sessions/" + id
	do(t, d, "POST", base+"/messages", `{"text":"take 2s to look"}`)
	_, steered := do(t, d, "POST", base+"/direction", `{"text":"also this"}`)
	if code, out := do(t, d, "POST", base+"/direction/now", ""); code != 404 || out["code"] != "not_found" {
		t.Errorf("now: %d %v", code, out)
	}
	if _, o := do(t, d, "GET", base, ""); o["status"] != "running" || o["turnStartedAt"] != nil {
		t.Errorf("detail: %v %v", o["status"], o["turnStartedAt"])
	}
	// What was steered is read at the next step all the same.
	if note := waitFor(t, d, id, func(e event) bool { return e["type"] == "user_note" }); note["noteId"] != steered["id"] {
		t.Errorf("note: %v", note)
	}
}
