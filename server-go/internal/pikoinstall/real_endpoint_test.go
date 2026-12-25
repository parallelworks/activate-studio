package pikoinstall

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestHandAndReadWithARealPW is the endpoint trial below with the pw that
// PIKO_REAL_PW names, the token in a file: on Linux, in a network of its
// own, to try the trial itself.
func TestHandAndReadWithARealPW(t *testing.T) {
	pw := os.Getenv("PIKO_REAL_PW")
	if pw == "" {
		t.Skip("PIKO_REAL_PW names no pw")
	}
	home := t.TempDir()
	m := &Module{Home: home, Base: t.TempDir(), Getenv: func(k string) string {
		return map[string]string{"HOME": home, "PATH": "/usr/bin:/bin", "STUDIO_PIKO_TOKEN": os.Getenv("STUDIO_PIKO_TOKEN")}[k]
	}, FindPW: func() string { return pw }}
	endpointTrial(t, m, pw, false)
}

// endpointStand is an OpenAI-compatible endpoint that answers only its
// token, and keeps the token each request came with.
type endpointStand struct {
	mu    sync.Mutex
	token string
	seen  []string
}

func (s *endpointStand) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	tok := s.token
	s.seen = append(s.seen, r.Method+" "+r.URL.Path+" "+strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	s.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+tok {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":{"message":"bad token"}}`))
		return
	}
	switch {
	case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/models"):
		w.Write([]byte(`{"object":"list","data":[{"id":"coder","object":"model"}]}`))
	case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/chat/completions"):
		w.Header().Set("Content-Type", "text/event-stream")
		for _, c := range []string{
			`{"id":"c1","object":"chat.completion.chunk","model":"coder","choices":[{"index":0,"delta":{"role":"assistant","content":"read"},"finish_reason":null}]}`,
			`{"id":"c1","object":"chat.completion.chunk","model":"coder","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		} {
			fmt.Fprintf(w, "data: %s\n\n", c)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// saw is whether a request for path came with token since the last look.
func (s *endpointStand) saw(path, token string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.seen {
		if strings.Contains(x, path+" ") && strings.HasSuffix(x, " "+token) {
			return true
		}
	}
	return false
}

func (s *endpointStand) reset(token string) {
	s.mu.Lock()
	s.token, s.seen = token, nil
	s.mu.Unlock()
}

// endpointTrial hands an endpoint to the pw at pw, as the Studio does, and
// reads its token back: by piko's list, then by its daemon in a turn. On
// macOS (keychain) the token is in the Keychain, and it is read again
// after pw is replaced by a binary of another signature, as an update
// replaces it. A runner has no one to answer a dialog: a read that hangs
// is the sign the Keychain asks, and each step has a limit.
func endpointTrial(t *testing.T, m *Module, pw string, keychain bool) {
	ctx := context.Background()
	stand := &endpointStand{token: "tok-trial-1"}
	srv := httptest.NewServer(stand)
	defer srv.Close()
	e := StudioEndpoint{URL: srv.URL + "/v1", Token: "tok-trial-1"}
	step := func(what string, f func() error) {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- f() }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("%s: %v", what, err)
			}
			t.Logf("%s: done", what)
		case <-time.After(90 * time.Second):
			t.Fatalf("%s: no answer in 90 s, as if a dialog waited for a person", what)
		}
	}
	var name string
	step("hand the endpoint over", func() (err error) { name, err = m.Hand(ctx, e, "trial"); return err })
	if got, _ := m.Endpoints(); len(got) != 1 || (keychain && got[0].Token != "keychain") || (!keychain && got[0].Token != "file") {
		t.Fatalf("the list: %+v", got)
	}
	var items []string
	if keychain {
		// Where piko keeps it: the items whose attributes name the entry
		// (attributes only, never a secret).
		items = keychainItems(name)
		t.Logf("the Keychain items of %s: %q", name, items)
		if len(items) != 1 || !strings.HasPrefix(items[0], TokenService+"|") {
			t.Errorf("not one item of %s: %q", TokenService, items)
		}
		// Who reads it for piko: a program the item's access list trusts
		// reads it without asking. Measured with pw v8.3.0 on both kinds
		// of Mac: pw names /usr/bin/security, and the item trusts that one
		// program alone ("applications (1): 0: /usr/bin/security"). piko
		// runs Apple's tool to read and write it, so a pw re-signed by an
		// update reads it for that reason only: a later piko that read the
		// Keychain in another way (its own process) would ask the person,
		// and the reads below would hang.
		bin, _ := os.ReadFile(pw)
		t.Logf("pw names /usr/bin/security: %v", bytes.Contains(bin, []byte("/usr/bin/security")))
		t.Logf("the item's access: %s", keychainAccess())
		if b, err := os.ReadFile(filepath.Join(m.configHome(), "pw", "inference-servers.json")); err == nil {
			t.Logf("piko's list: %.600s", b)
		}
	}
	env := append(m.commandEnv(), "XDG_CONFIG_HOME="+m.configHome())
	read := func(token string) {
		t.Helper()
		stand.reset(token)
		step("piko's list reads "+token, func() error {
			out, err := run(env, 60*time.Second, pw, "piko", "inference-servers", "list", "--refresh")
			if err != nil || !strings.Contains(out, "inference-server/"+name+"/coder") || !stand.saw("/v1/models", token) {
				return fmt.Errorf("%v %q; the endpoint saw %q", err, out, stand.seen)
			}
			return nil
		})
		step("the daemon reads "+token, func() error { return daemonTurn(t, env, pw, name, stand, token) })
	}
	read("tok-trial-1")
	if keychain {
		// What an update does: another binary, of another signature, in
		// pw's place.
		next := pw + ".next"
		b, err := os.ReadFile(pw)
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(next, b, 0o755)
		if out, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", "--identifier", "com.example.pw-next", next).CombinedOutput(); err != nil {
			t.Fatalf("codesign: %v %s", err, out)
		}
		if err := os.Rename(next, pw); err != nil {
			t.Fatal(err)
		}
		out, _ := exec.Command("/usr/bin/codesign", "-dv", pw).CombinedOutput()
		t.Logf("pw replaced: %.400s", out)
		read("tok-trial-1")
	}
	e.Token = "tok-trial-2"
	step("a new key", func() error { return m.Follow(ctx, &e) })
	if keychain {
		// piko's auth puts the new key in a new item and takes the old one
		// away: one item still.
		if now := keychainItems(name); len(now) != 1 || !strings.HasPrefix(now[0], TokenService+"|") {
			t.Errorf("not one item after a new key: %q, then %q", items, now)
		}
	}
	read("tok-trial-2")
	if keychain {
		// The item removed by hand, as in Keychain Access: what piko's
		// list, the Studio's list and a chat say, and a new hand-over puts
		// it right.
		items := keychainItems(name)
		if len(items) == 1 {
			_, acct, _ := strings.Cut(items[0], "|")
			if out, err := exec.Command("/usr/bin/security", "delete-generic-password", "-s", TokenService, "-a", acct).CombinedOutput(); err != nil {
				t.Fatalf("delete the item: %v %s", err, out)
			}
		}
		out, err := run(env, 60*time.Second, pw, "piko", "inference-servers", "list", "--refresh")
		t.Logf("item gone, piko's list: %v %.600s", err, out)
		list, err := m.Endpoints()
		t.Logf("item gone, the Studio's list: %+v %v", list, err)
		models, failed, err := m.Models(ctx)
		t.Logf("item gone, the picker's list: %+v %+v %v", models, failed, err)
		t.Logf("item gone, a chat: %s", daemonSays(t, env, pw, name))
		step("hand over again", func() error { _, err := m.Hand(ctx, e, ""); return err })
		if now := keychainItems(name); len(now) != 1 {
			t.Errorf("after the hand-over: %q", now)
		}
		read("tok-trial-2")
	}
	step("remove", func() error { return m.Remove(ctx, name) })
	if got, _ := m.Endpoints(); len(got) != 0 {
		t.Errorf("left in the list: %+v", got)
	}
	if keychain {
		if left := keychainItems(name); len(left) > 0 {
			t.Errorf("left in the Keychain: %q", left)
		}
	}
}

// keychainItems is the generic passwords of the login keychain whose
// service or account names name, as "service|account": from the
// keychain's attributes, which `security dump-keychain` gives without -d,
// so no secret is read.
func keychainItems(name string) []string {
	out, _ := exec.Command("/usr/bin/security", "dump-keychain").Output()
	var items []string
	for _, rec := range strings.Split(string(out), "keychain: ") {
		if !strings.Contains(rec, `class: "genp"`) {
			continue
		}
		attr := func(k string) string {
			i := strings.Index(rec, `"`+k+`"<blob>="`)
			if i < 0 {
				return ""
			}
			v := rec[i+len(k)+len(`""<blob>="`):]
			return v[:max(strings.Index(v, `"`), 0)]
		}
		svce, acct := attr("svce"), attr("acct")
		if strings.Contains(svce, name) || strings.Contains(acct, name) || strings.Contains(svce, "inference") {
			items = append(items, svce+"|"+acct)
		}
	}
	return items
}

// daemonTurn starts pw's daemon with no sign-in, as the Studio's endpoint
// daemon starts, and makes a session on the endpoint with a first message:
// the endpoint must see it with token.
func daemonTurn(t *testing.T, env []string, pw, name string, stand *endpointStand, token string) error {
	c, stop, err := endpointDaemon(env, pw)
	if err != nil {
		return err
	}
	defer stop()
	work := t.TempDir()
	body, _ := json.Marshal(map[string]any{"workspace": work, "model": "inference-server/" + name + "/coder", "prompt": "Say read.", "remoteControl": false})
	r, err := c.Post("http://daemon/v1/sessions", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	b := new(bytes.Buffer)
	b.ReadFrom(r.Body)
	r.Body.Close()
	if r.StatusCode/100 != 2 {
		return fmt.Errorf("session: %d %s", r.StatusCode, b)
	}
	for i := 0; i < 300; i++ {
		if stand.saw("/v1/chat/completions", token) {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("the endpoint saw no turn with %s: %q", token, stand.seen)
}

func run(env []string, limit time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		err = fmt.Errorf("no answer in %s", limit)
	}
	return string(out), err
}

// endpointDaemon starts pw's daemon as the Studio's endpoint daemon starts
// (no sign-in, a state folder of its own), and gives a client of its
// socket and what stops it.
func endpointDaemon(env []string, pw string) (*http.Client, func(), error) {
	state, err := os.MkdirTemp("", "pwk")
	if err != nil {
		return nil, nil, err
	}
	signIn := filepath.Join(state, "no-sign-in")
	os.Mkdir(signIn, 0o500)
	denv := append(append([]string{}, env...), "XDG_STATE_HOME="+state, "PW_CREDENTIALS_DIR="+signIn)
	stop := func() {
		run(denv, 30*time.Second, pw, "code", "daemon", "stop")
		os.RemoveAll(state)
	}
	if out, err := run(denv, 60*time.Second, pw, "code", "daemon", "start"); err != nil {
		stop()
		return nil, nil, fmt.Errorf("daemon start: %v %s", err, out)
	}
	var sock string
	for i := 0; i < 100 && sock == ""; i++ {
		if s, _ := filepath.Glob(filepath.Join(state, "pw", "code-*.sock")); len(s) > 0 {
			sock = s[0]
		}
		time.Sleep(100 * time.Millisecond)
	}
	if sock == "" {
		stop()
		return nil, nil, fmt.Errorf("no daemon socket in %s", state)
	}
	return &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}}, stop, nil
}

// daemonSays is what a chat on endpoint name is told by the endpoint
// daemon: the session's record once its first turn ends, or what refused
// it.
func daemonSays(t *testing.T, env []string, pw, name string) string {
	c, stop, err := endpointDaemon(env, pw)
	if err != nil {
		return err.Error()
	}
	defer stop()
	body, _ := json.Marshal(map[string]any{"workspace": t.TempDir(), "model": "inference-server/" + name + "/coder", "prompt": "Say read.", "remoteControl": false})
	r, err := c.Post("http://d/v1/sessions", "application/json", bytes.NewReader(body))
	if err != nil {
		return err.Error()
	}
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode/100 != 2 {
		return fmt.Sprintf("session: %d %.600s", r.StatusCode, b)
	}
	var made struct{ ID string }
	json.Unmarshal(b, &made)
	for i := 0; i < 150; i++ {
		time.Sleep(200 * time.Millisecond)
		r, err := c.Get("http://d/v1/sessions")
		if err != nil {
			continue
		}
		var list []struct{ ID, Status string }
		json.NewDecoder(r.Body).Decode(&list)
		r.Body.Close()
		if i > 5 && !slices.ContainsFunc(list, func(x struct{ ID, Status string }) bool { return x.ID == made.ID && x.Status == "running" }) {
			break
		}
	}
	r, err = c.Get("http://d/v1/sessions/" + made.ID)
	if err != nil {
		return err.Error()
	}
	b, _ = io.ReadAll(r.Body)
	r.Body.Close()
	return fmt.Sprintf("%.1500s", b)
}

// keychainAccess is the access lists of piko's items in the login keychain
// (`security dump-keychain -a`, which reads no secret), shortened.
func keychainAccess() string {
	out, _ := exec.Command("/usr/bin/security", "dump-keychain", "-a").Output()
	var b strings.Builder
	for _, rec := range strings.Split(string(out), "keychain: ") {
		if !strings.Contains(rec, TokenService) {
			continue
		}
		for _, line := range strings.Split(rec, "\n") {
			l := strings.TrimSpace(line)
			if strings.Contains(l, "applications") || strings.HasPrefix(l, "0:") || strings.HasPrefix(l, "1:") || strings.HasPrefix(l, "2:") || strings.Contains(l, "description") || strings.HasPrefix(l, "/") {
				b.WriteString(l + "; ")
			}
		}
	}
	return fmt.Sprintf("%.1500s", b.String())
}
