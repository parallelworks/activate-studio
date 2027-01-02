package pwcode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
)

// endpointStand is the endpoint daemon, for tests: its sessions and the
// model each is on now.
type endpointStand struct {
	mu     sync.Mutex
	pid    int
	host   string
	models map[string]string
	asked  []string
	// noState: a session's state names no model, its record does.
	noState bool
	// running: the sessions in a turn, as the list's status says.
	running map[string]bool
}

func (d *endpointStand) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if r.URL.Path == "/v1/status" {
		send(w, 200, map[string]any{"protocolVersion": 2, "version": "v", "pid": d.pid, "sessions": len(d.models), "platformHost": d.host})
		return
	}
	d.asked = append(d.asked, r.Method+" "+r.URL.Path)
	id, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/v1/sessions/"), "/")
	switch {
	case r.Method == "POST" && r.URL.Path == "/v1/sessions":
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		model, _ := b["model"].(string)
		d.models["e1"] = model
		send(w, 200, map[string]any{"id": "e1", "model": model})
	case r.URL.Path == "/v1/sessions":
		rows := []any{}
		for id := range d.models {
			status := "idle"
			if d.running[id] {
				status = "running"
			}
			rows = append(rows, map[string]any{"id": id, "status": status})
		}
		send(w, 200, rows)
	case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/state") && d.noState:
		send(w, 200, map[string]any{"id": id})
	case r.Method == "GET" && d.models[id] != "":
		send(w, 200, map[string]any{"id": id, "model": d.models[id]})
	default:
		send(w, 200, map[string]any{})
	}
}

func (d *endpointStand) took() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := d.asked
	d.asked = nil
	return out
}

// endpointBed is a Studio of one with piko's install on, a pw that records
// how it was run, and the endpoint daemon answering once pw started it.
type endpointBed struct {
	s     *Service
	stand *endpointStand
	ran   string
	env   map[string]string
	auth  atomic.Bool
}

const goodProcess = "uid 1\nme 1\nenv yes\nargs pw code daemon run\nfile %s/.credentials\nPW_CONTEXT \nPW_PLATFORM_HOST \n"

func newEndpointBed(t *testing.T, more map[string]string) *endpointBed {
	t.Helper()
	base, err := os.MkdirTemp("", "pwe")
	if err != nil {
		t.Fatal(err)
	}
	return newEndpointBedAt(t, base, more)
}

// newEndpointBedAt is the bed with the Studio's folder base.
func newEndpointBedAt(t *testing.T, base string, more map[string]string) *endpointBed {
	t.Helper()
	t.Cleanup(func() { os.Chmod(filepath.Join(base, "piko", "no-sign-in"), 0o700); os.RemoveAll(base) })
	dir := t.TempDir()
	// Every folder the test's own: the account's daemon here is a stand-in
	// in a state folder of the test's, never the computer's.
	state, err := os.MkdirTemp("", "pws")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(state) })
	b := &endpointBed{stand: &endpointStand{pid: endedPid(t), host: "activate.parallel.works", models: map[string]string{}}, ran: filepath.Join(dir, "ran")}
	pw := filepath.Join(dir, "pw")
	os.WriteFile(pw, []byte("#!/bin/sh\n{ echo \"args $*\"; env; } > "+b.ran+"\nmkdir -p \"$XDG_STATE_HOME/pw/code-sessions\" && touch \"$XDG_STATE_HOME/pw/asked\"\n"), 0o755)
	b.env = map[string]string{"STUDIO_PIKO_SETUP": "on", "PW_CLI": pw, "PATH": "/usr/bin:/bin", "HOME": "/home/me", "LANG": "C.UTF-8",
		"PW_API_KEY": "pwt_secret.abc", "PW_CONTEXT": "mine", "PW_PLATFORM_HOST": studioHost, "OPENAI_API_KEY": "sk-studio",
		"XDG_STATE_HOME": state, "ANTHROPIC_API_KEY": "sk-ant-studio", "STUDIO_SESSION_SECRET": "studio-secret", "HTTPS_PROXY": "http://proxy.example:3128",
		"XDG_CONFIG_HOME": endpointList(t, map[string]string{"lab": "https://lab.example.org/v1", "other": "https://other.example.org/v1"})}
	for k, v := range more {
		b.env[k] = v
	}
	b.s = New(platform.New(platform.Options{IndexBase: base, Home: t.TempDir(), AuthEnabled: b.auth.Load,
		LookupEnv: func(k string) (string, bool) { v, ok := b.env[k]; return v, ok }}))
	b.s.checkPlatform = true
	if es := b.s.endpointState(); !strings.HasPrefix(b.s.stateHome(), state) || b.s.EndpointsOn() && !strings.HasPrefix(es, base) && es != b.s.shortState() {
		t.Fatalf("a folder outside the test's: %s %s", b.s.stateHome(), b.s.endpointState())
	}
	b.s.processOf = func(at daemonAt, _ int) (string, error) {
		if !at.endpoint {
			return "uid 1\nme 1\nargs pw code daemon run\n", nil
		}
		return strings.ReplaceAll(goodProcess, "%s", b.s.NoSignIn()), nil
	}
	stop, done := make(chan struct{}), make(chan struct{})
	// Waited for: it reads what a later test may change.
	t.Cleanup(func() { close(stop); <-done })
	go func() {
		defer close(done)
		pwDir := filepath.Join(b.s.endpointState(), "pw")
		for {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
			if _, err := os.Stat(filepath.Join(pwDir, "asked")); err == nil {
				pwcodetest.Listen(t, filepath.Join(pwDir, "code-"+HostKey()+".sock"), b.stand)
				return
			}
		}
	}()
	return b
}

func (b *endpointBed) started() string {
	v, _ := os.ReadFile(b.ran)
	return string(v)
}

func endpointSession(model string) *jsonv.Object {
	return jsonv.NewObject("workspace", "/w", "agent", "studio", "model", model, "permissionMode", "accept-edits")
}

// The endpoint daemon is started with the start command alone, a sign-in
// folder of the Studio's that is empty and 0500, and an environment of a
// short list: none of the Studio's keys, tokens or platform variables, which
// piko's commands would inherit.
func TestEndpointDaemonStartsWithNoSignIn(t *testing.T) {
	b := newEndpointBed(t, nil)
	ctx := context.Background()
	v, err := CreateSession(ctx, b.s.Endpoint(), endpointSession("inference-server/lab/coder"))
	if err != nil || jsonv.Str(jsonv.Path(v, "id")) != "e1" {
		t.Fatal(v, err)
	}
	ran := b.started()
	if !strings.HasPrefix(ran, "args code daemon start\n") {
		t.Errorf("started with %q", strings.SplitN(ran, "\n", 2)[0])
	}
	for _, leak := range []string{"pwt_secret", "PW_API_KEY", "PW_CONTEXT", "PW_PLATFORM_HOST", "sk-studio", "sk-ant-studio", "studio-secret", "STUDIO_"} {
		if strings.Contains(ran, leak) {
			t.Errorf("its environment has %s:\n%s", leak, ran)
		}
	}
	for _, want := range []string{"PW_CREDENTIALS_DIR=" + b.s.NoSignIn() + "\n", "XDG_STATE_HOME=" + b.s.endpointState() + "\n", "HOME=/home/me\n", "HTTPS_PROXY=http://proxy.example:3128\n"} {
		if !strings.Contains(ran, want) {
			t.Errorf("its environment lacks %q:\n%s", want, ran)
		}
	}
	fi, err := os.Stat(b.s.NoSignIn())
	if err != nil || fi.Mode().Perm() != 0o500 {
		t.Fatalf("the sign-in folder: %v %v", fi, err)
	}
	if es, _ := os.ReadDir(b.s.NoSignIn()); len(es) != 0 {
		t.Errorf("the sign-in folder has %v", es)
	}
	if !strings.HasPrefix(b.s.endpointState(), filepath.Dir(b.s.NoSignIn())) {
		t.Errorf("its state is outside the Studio's folder: %s", b.s.endpointState())
	}
	if !b.s.EndpointHas("e1") || !strings.Contains(b.s.ResumeCommand("e1"), "PW_CREDENTIALS_DIR=") {
		t.Errorf("resume: %s", b.s.ResumeCommand("e1"))
	}
}

// The check is the daemon's process, not its status: its status naming
// the default platform passes nothing, and each way of reaching ACTIVATE
// is refused.
func TestEndpointDaemonCheck(t *testing.T) {
	for name, c := range map[string]struct {
		process string
		why     string
	}{
		"as the Studio starts it":         {goodProcess, ""},
		"an account sign-in":              {"uid 1\nme 1\nenv yes\nargs pw code daemon run\nfile /home/me/.config/pw/credentials\n", "it reads its sign-in from /home/me/.config/pw/credentials"},
		"a key in its environment":        {goodProcess + "PW_API_KEY pwt_x\n", "it was started with a platform's variables"},
		"a context in its environment":    {strings.Replace(goodProcess, "PW_CONTEXT \n", "PW_CONTEXT mine\n", 1), "it was started with a platform's variables"},
		"a platform host in its command":  {strings.Replace(goodProcess, "args pw code daemon run", "args pw code daemon run --platform-host other.example", 1), "it was started for a platform"},
		"another account's":               {strings.Replace(goodProcess, "uid 1", "uid 2", 1), "it runs as another account"},
		"its environment cannot be read":  {strings.Replace(goodProcess, "env yes\n", "", 1), "its environment could not be read"},
		"a sign-in folder of another one": {strings.ReplaceAll(goodProcess, "%s", "/tmp/elsewhere") + "", "it reads its sign-in from /tmp/elsewhere/.credentials"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newEndpointBed(t, nil)
			b.s.processOf = func(daemonAt, int) (string, error) { return strings.ReplaceAll(c.process, "%s", b.s.NoSignIn()), nil }
			_, err := CreateSession(context.Background(), b.s.Endpoint(), endpointSession("inference-server/lab/coder"))
			var ee *EndpointDaemonError
			switch {
			case c.why == "" && err != nil:
				t.Fatal(err)
			case c.why != "" && (!errors.As(err, &ee) || ee.Why != c.why):
				t.Fatalf("got %v, want %q", err, c.why)
			case c.why != "" && len(b.stand.took()) != 0:
				t.Error("it was sent something")
			}
		})
	}
}

// A sign-in written into its folder while it runs: the next request is
// refused, and it starts again with a new, empty folder.
func TestEndpointSignInLeftWhileItRuns(t *testing.T) {
	b := newEndpointBed(t, nil)
	ctx := context.Background()
	e := b.s.Endpoint()
	if _, err := CreateSession(ctx, e, endpointSession("inference-server/lab/coder")); err != nil {
		t.Fatal(err)
	}
	b.stand.took()
	d := b.s.NoSignIn()
	os.Chmod(d, 0o700)
	os.WriteFile(filepath.Join(d, ".credentials"), []byte(`{"currentIdentity":"x"}`), 0o600)
	_, err := e.Call(ctx, http.MethodPost, "/v1/sessions/e1/messages", jsonv.NewObject("text", "secret"), 0)
	var ee *EndpointDaemonError
	if !errors.As(err, &ee) || !ee.SignIn {
		t.Fatalf("after a sign-in was left: %v", err)
	}
	if got := b.stand.took(); len(got) != 0 {
		t.Fatalf("it was sent %v", got)
	}
	if _, err := b.s.StartEndpointAgain(ctx); err != nil {
		t.Fatal(err)
	}
	if es, _ := os.ReadDir(d); len(es) != 0 {
		t.Errorf("the new folder has %v", es)
	}
	if left, _ := filepath.Glob(d + ".left-*"); len(left) != 1 {
		t.Errorf("the old folder: %v", left)
	}
	if _, err := e.Call(ctx, http.MethodPost, "/v1/sessions/e1/messages", jsonv.NewObject("text", "hi"), 0); err != nil {
		t.Error(err)
	}
}

// Only on a Studio of one, only with piko's install on.
func TestEndpointDaemonOnlyOnAStudioOfOne(t *testing.T) {
	b := newEndpointBed(t, nil)
	b.auth.Store(true)
	if b.s.EndpointsOn() || b.s.endpointState() != "" {
		t.Fatal("on with sign-ins")
	}
	if _, err := CreateSession(context.Background(), b.s.Endpoint(), endpointSession("inference-server/lab/coder")); err == nil || b.started() != "" {
		t.Fatalf("started on a Studio several people use: %v", err)
	}
	off := newEndpointBed(t, map[string]string{"STUDIO_PIKO_SETUP": "off"})
	if off.s.EndpointsOn() {
		t.Fatal("on with the install off")
	}
	// Default unchanged: an endpoint session goes where it went before.
	if err := off.s.endpointElsewhere(http.MethodPost, "/v1/sessions", endpointSession("inference-server/lab/coder")); err != nil {
		t.Error(err)
	}
}

// What the endpoint daemon is sent is what is listed: no sign-in route, no
// command or setting that is not listed, and a session's model is read
// before each send.
func TestEndpointDaemonIsSentWhatIsListed(t *testing.T) {
	b := newEndpointBed(t, nil)
	ctx := context.Background()
	e := b.s.Endpoint()
	if _, err := CreateSession(ctx, e, endpointSession("inference-server/lab/coder")); err != nil {
		t.Fatal(err)
	}
	b.stand.took()
	refused := []struct {
		method, route string
		body          any
	}{
		{"POST", "/v1/sessions", endpointSession("platform/gpt-5")},
		{"POST", "/v1/sessions", endpointSession("platform/qwen-coder")},
		{"POST", "/v1/sessions", endpointSession("inference-server/lab/coder").Set("allocation", "a1")},
		{"POST", "/v1/sessions", endpointSession("inference-server/lab/coder").Set("claudeAccount", "work")},
		{"POST", "/v1/sessions", endpointSession("inference-server/lab/coder").Set("remoteControl", true)},
		{"PATCH", "/v1/sessions/e1/settings", jsonv.NewObject("remoteControl", true)},
		{"POST", "/v1/sessions/e1/reauthenticate", nil},
		{"POST", "/v1/sessions/e1/auth", jsonv.NewObject("credential", "x")},
		{"GET", "/v1/sessions/e1/claude-code/accounts", nil},
		{"GET", "/v1/sessions/e1/pull-requests", nil},
		{"GET", "/v1/sessions/e1/github-images/a", nil},
		{"POST", "/v1/sessions/e1/background", nil},
		{"POST", "/v1/sessions/e1/commands", jsonv.NewObject("name", "auth")},
		{"POST", "/v1/sessions/e1/commands", jsonv.NewObject("name", "login")},
		{"POST", "/v1/sessions/e1/commands", jsonv.NewObject("name", "model", "args", "platform/x")},
		{"POST", "/v1/sessions/e1/commands", jsonv.NewObject("name", "rc")},
		{"POST", "/v1/sessions/e1/commands", jsonv.NewObject("name", "a-command-of-a-later-piko")},
		{"PATCH", "/v1/sessions/e1/settings", jsonv.NewObject("model", "platform/gpt-5")},
		{"PATCH", "/v1/sessions/e1/settings", jsonv.NewObject("allocation", "a1")},
		{"PATCH", "/v1/sessions/e1/settings", jsonv.NewObject("claudeAccount", "work")},
		{"GET", "/v1/claude-code/accounts", nil},
		{"POST", "/v1/claude-code/logins", nil},
		{"GET", "/v1/something-new", nil},
	}
	for _, c := range refused {
		if _, err := e.Call(ctx, c.method, c.route, c.body, 0); err == nil {
			t.Errorf("%s %s %v went", c.method, c.route, c.body)
		}
	}
	if got := b.stand.took(); len(got) != 0 {
		t.Fatalf("the daemon was sent %v", got)
	}
	for _, c := range []struct {
		method, route string
		body          any
	}{
		{"GET", "/v1/sessions/e1", nil},
		{"GET", "/v1/sessions/e1/history?before=9&prefix=p", nil},
		{"GET", "/v1/sessions/e1/search?q=a&before=9&prefix=p", nil},
		{"POST", "/v1/sessions/e1/messages", jsonv.NewObject("text", "hi")},
		{"POST", "/v1/sessions/e1/commands", jsonv.NewObject("name", "goal", "args", "tests pass")},
		{"POST", "/v1/sessions/e1/commands", jsonv.NewObject("name", "compact")},
		{"PATCH", "/v1/sessions/e1/settings", jsonv.NewObject("permissionMode", "read-only", "effort", "high")},
		{"PATCH", "/v1/sessions/e1/settings", jsonv.NewObject("model", "inference-server/lab/other")},
		{"POST", "/v1/sessions/e1/approvals/a1", jsonv.NewObject("decision", "allow")},
		{"POST", "/v1/sessions/e1/interrupt", nil},
	} {
		if _, err := e.Call(ctx, c.method, c.route, c.body, 0); err != nil {
			t.Errorf("%s %s: %v", c.method, c.route, err)
		}
	}
	// Another endpoint is another owner's: a settings change does not take
	// the session there, and it is only read.
	b.stand.took()
	if _, err := e.Call(ctx, "PATCH", "/v1/sessions/e1/settings", jsonv.NewObject("model", "inference-server/other/coder"), 0); err == nil || !strings.Contains(err.Error(), "only moving the chat") {
		t.Errorf("to another endpoint: %v", err)
	}
	if got := b.stand.took(); !slices.Equal(got, []string{"GET /v1/sessions/e1/state"}) {
		t.Errorf("to another endpoint, the daemon was sent %v", got)
	}
	// The model changed in a terminal: nothing more is sent.
	b.stand.mu.Lock()
	b.stand.models["e1"] = "platform/gpt-5"
	b.stand.mu.Unlock()
	b.stand.took()
	if _, err := e.Call(ctx, "POST", "/v1/sessions/e1/messages", jsonv.NewObject("text", "secret"), 0); err == nil || !strings.Contains(err.Error(), "platform/gpt-5") {
		t.Errorf("after the model changed: %v", err)
	}
	if got := b.stand.took(); !slices.Equal(got, []string{"GET /v1/sessions/e1/state"}) {
		t.Errorf("sent %v", got)
	}
}

// With piko's install on, a session on an endpoint never goes to the
// account's daemon or the Studio's own, and both daemons run at once, each
// asked only about its own sessions.
func TestEndpointSessionsGoToTheirDaemonAlone(t *testing.T) {
	b := newEndpointBed(t, nil)
	// lab is the entry the Studio handed piko (endpointwho.go); one the
	// person made: TestAPersonsOwnEntryGoesToTheAccountsDaemon.
	madeHere(t, b.s, map[string]string{"lab": "https://lab.example.org/v1"})
	ctx := context.Background()
	account := &standDaemon{host: b.s.p.StudioHost(), pid: 4242, sessions: []string{"theirs"}}
	os.MkdirAll(filepath.Join(b.s.stateHome(), "pw"), 0o700)
	pwcodetest.Listen(t, filepath.Join(b.s.stateHome(), "pw", "code-"+HostKey()+".sock"), account)
	for _, c := range []Client{b.s.Local(), b.s.account, b.s.own} {
		if _, err := c.Call(ctx, "POST", "/v1/sessions", endpointSession("inference-server/lab/coder"), 0); err == nil {
			t.Errorf("%v took a session on an endpoint", c)
		}
		if _, err := c.Call(ctx, "PATCH", "/v1/sessions/theirs/settings", jsonv.NewObject("model", "inference-server/lab/coder"), 0); err == nil {
			t.Errorf("%v took a move to an endpoint", c)
		}
	}
	if got := account.took(); len(got) != 0 {
		t.Fatalf("the account's daemon was sent %v", got)
	}
	if _, err := CreateSession(ctx, b.s.Endpoint(), endpointSession("inference-server/lab/coder")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.s.Endpoint().Call(ctx, "POST", "/v1/sessions/e1/messages", jsonv.NewObject("text", "hi"), 0); err != nil {
		t.Fatal(err)
	}
	if got := account.took(); len(got) != 0 {
		t.Errorf("the account's daemon was sent %v", got)
	}
	if got := b.stand.took(); !slices.Contains(got, "POST /v1/sessions/e1/messages") {
		t.Errorf("the endpoint's was sent %v", got)
	}
	if v, err := ListSessions(ctx, b.s.Local()); err != nil || strings.Contains(jsonString(v), "e1") {
		t.Errorf("the account's list: %v %v", v, err)
	}
	if got := b.stand.took(); len(got) != 0 {
		t.Errorf("listing the account's asked the endpoint's %v", got)
	}
}

func jsonString(v any) string { b, _ := jsonv.Marshal(v); return string(b) }

// A session whose state names no model is read in its record; with no
// model in either, nothing is sent.
func TestEndpointSendNeedsAModel(t *testing.T) {
	b := newEndpointBed(t, nil)
	ctx := context.Background()
	e := b.s.Endpoint()
	if _, err := CreateSession(ctx, e, endpointSession("inference-server/lab/coder")); err != nil {
		t.Fatal(err)
	}
	b.stand.mu.Lock()
	b.stand.noState = true
	b.stand.mu.Unlock()
	if _, err := e.Call(ctx, "POST", "/v1/sessions/e1/messages", jsonv.NewObject("text", "hi"), 0); err != nil {
		t.Fatalf("with the model in its record: %v", err)
	}
	b.stand.mu.Lock()
	b.stand.models["e1"] = ""
	b.stand.mu.Unlock()
	b.stand.took()
	if _, err := e.Call(ctx, "POST", "/v1/sessions/e1/messages", jsonv.NewObject("text", "secret"), 0); err == nil {
		t.Fatal("sent with no model known")
	}
	for _, got := range b.stand.took() {
		if strings.HasSuffix(got, "/messages") {
			t.Errorf("sent %s", got)
		}
	}
}

// The platform check's switch, for the other two daemons, leaves this one
// checked.
func TestEndpointCheckHasNoSwitch(t *testing.T) {
	b := newEndpointBed(t, nil)
	b.s.checkPlatform = false // and the package's tests turn the switch off
	b.s.processOf = func(daemonAt, int) (string, error) {
		return strings.ReplaceAll(goodProcess, "%s", b.s.NoSignIn()) + "PW_API_KEY pwt_x\n", nil
	}
	var ee *EndpointDaemonError
	if _, err := CreateSession(context.Background(), b.s.Endpoint(), endpointSession("inference-server/lab/coder")); !errors.As(err, &ee) {
		t.Fatalf("taken with the switch off: %v", err)
	}
}

// Started again, it waits for the one before to end: a process slow to end
// is waited for, one that does not end leaves the folder as it was.
func TestEndpointStartsAgainOnlyOnceTheOldOneEnds(t *testing.T) {
	old := stopLimit
	t.Cleanup(func() { stopLimit = old })
	for _, ends := range []bool{true, false} {
		b := newEndpointBed(t, nil)
		ctx := context.Background()
		if _, err := CreateSession(ctx, b.s.Endpoint(), endpointSession("inference-server/lab/coder")); err != nil {
			t.Fatal(err)
		}
		slow := exec.Command("sleep", "30")
		if err := slow.Start(); err != nil {
			t.Skip(err)
		}
		gone := make(chan struct{})
		go func() { slow.Wait(); close(gone) }()
		t.Cleanup(func() { slow.Process.Kill() })
		b.stand.mu.Lock()
		b.stand.pid = slow.Process.Pid
		b.stand.mu.Unlock()
		stopLimit = 5 * time.Second
		if !ends {
			stopLimit = 400 * time.Millisecond
		}
		killed := time.Now().Add(700 * time.Millisecond)
		if ends {
			time.AfterFunc(700*time.Millisecond, func() { slow.Process.Kill() })
		}
		_, err := b.s.StartEndpointAgain(ctx)
		left, _ := filepath.Glob(b.s.NoSignIn() + ".left-*")
		if ends {
			if err != nil || time.Now().Before(killed) || len(left) != 1 {
				t.Errorf("slow to end: %v, %d set aside", err, len(left))
			}
			<-gone
		} else if err == nil || !strings.Contains(err.Error(), "did not end") || len(left) != 0 {
			t.Errorf("not ending: %v, %d set aside", err, len(left))
		}
	}
}

// endedPid is the pid of a process this test started and waited for: one
// that is surely not running, as the stand's daemon is not, where a fixed
// number may be another process's on the computer the tests run on.
func endedPid(t *testing.T) int {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

// endpointList is a config folder whose piko list has these endpoints by
// name and address.
func endpointList(t *testing.T, at map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	writeEndpointList(t, dir, at)
	return dir
}

func writeEndpointList(t *testing.T, dir string, at map[string]string) {
	t.Helper()
	list := map[string]any{}
	for name, u := range at {
		list[name] = map[string]any{"url": u}
	}
	b, _ := json.Marshal(list)
	os.MkdirAll(filepath.Join(dir, "pw"), 0o700)
	if err := os.WriteFile(filepath.Join(dir, "pw", "inference-servers.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// A session is sent nothing at another address than it was made at: the
// list's address changed stops the send, with both hosts, until the person
// continues; an endpoint gone from the list stops it with nothing to go on
// to.
func TestEndpointSessionKeepsItsAddress(t *testing.T) {
	b := newEndpointBed(t, nil)
	ctx := context.Background()
	e := b.s.Endpoint()
	if _, err := CreateSession(ctx, e, endpointSession("inference-server/lab/coder")); err != nil {
		t.Fatal(err)
	}
	if name, u, err := b.s.EndpointURL("e1"); err != nil || name != "lab" || u != "https://lab.example.org/v1" {
		t.Fatalf("kept %q %q", name, u)
	}
	send := func() error {
		_, err := e.Call(ctx, "POST", "/v1/sessions/e1/messages", jsonv.NewObject("text", "secret"), 0)
		return err
	}
	if err := send(); err != nil {
		t.Fatal(err)
	}
	cfg := b.env["XDG_CONFIG_HOME"]
	writeEndpointList(t, cfg, map[string]string{"lab": "https://lab.elsewhere.example/v1"})
	b.stand.took()
	err := send()
	mv := EndpointMoved(err)
	if mv == nil || mv.Name != "lab" || jsonv.String(jsonv.Path(mv.JSON(), "was")) != "lab.example.org" || jsonv.String(jsonv.Path(mv.JSON(), "now")) != "lab.elsewhere.example" {
		t.Fatalf("moved: %v", err)
	}
	for _, got := range b.stand.took() {
		if strings.HasSuffix(got, "/messages") {
			t.Fatalf("sent at the new address: %s", got)
		}
	}
	if to := jsonv.String(jsonv.Path(mv.JSON(), "to")); to != "https://lab.elsewhere.example/v1" {
		t.Fatalf("to: %q", to)
	}
	if _, now, err := b.s.AcceptEndpointURL(ctx, "e1", "https://lab.elsewhere.example/v1"); err != nil || now != "https://lab.elsewhere.example/v1" {
		t.Fatalf("continue: %q %v", now, err)
	}
	if err := send(); err != nil {
		t.Fatalf("after continue: %v", err)
	}
	writeEndpointList(t, cfg, map[string]string{"other": "https://other.example.org/v1"})
	if mv := EndpointMoved(send()); mv == nil || mv.Now != "" || !strings.Contains(mv.Error(), "no endpoint lab") {
		t.Fatalf("gone: %v", mv)
	}
	if _, _, err := b.s.AcceptEndpointURL(ctx, "e1", ""); EndpointMoved(err) == nil {
		t.Fatalf("continued to nothing: %v", err)
	}
}

// A session moved to another endpoint in a terminal is another owner: the
// send stops, naming both endpoints, until the person goes on there.
func TestEndpointSessionMovedToAnotherEndpointStops(t *testing.T) {
	b := newEndpointBed(t, nil)
	ctx := context.Background()
	e := b.s.Endpoint()
	cfg := b.env["XDG_CONFIG_HOME"]
	writeEndpointList(t, cfg, map[string]string{"lab": "https://lab.example.org/v1", "home": "https://gpu.home.example/v1"})
	if _, err := CreateSession(ctx, e, endpointSession("inference-server/lab/coder")); err != nil {
		t.Fatal(err)
	}
	// In a terminal: the session's model is home's now.
	b.stand.mu.Lock()
	b.stand.models["e1"] = "inference-server/home/big"
	b.stand.mu.Unlock()
	b.stand.took()
	_, err := e.Call(ctx, "POST", "/v1/sessions/e1/messages", jsonv.NewObject("text", "secret"), 0)
	mv := EndpointMoved(err)
	if mv == nil || mv.Name != "home" || mv.WasName != "lab" || !strings.Contains(mv.Error(), "on your endpoint lab (lab.example.org)") || !strings.Contains(mv.Error(), "on home (gpu.home.example)") {
		t.Fatalf("moved in a terminal: %v", err)
	}
	for _, got := range b.stand.took() {
		if strings.HasSuffix(got, "/messages") {
			t.Fatalf("sent: %s", got)
		}
	}
	if name, _, err := b.s.AcceptEndpointURL(ctx, "e1", "https://gpu.home.example/v1"); err != nil || name != "home" {
		t.Fatalf("continue: %q %v", name, err)
	}
	if _, err := e.Call(ctx, "POST", "/v1/sessions/e1/messages", jsonv.NewObject("text", "secret"), 0); err != nil {
		t.Fatalf("after continue: %v", err)
	}
}

// No kept address is not a first send: the chat's link is compared with
// where the kept addresses are lost, a session neither knows is asked
// about, and a kept file that cannot be read stops the send and is left
// as it is.
func TestNoKeptAddressIsNotAFirstSend(t *testing.T) {
	b := newEndpointBed(t, nil)
	ctx := context.Background()
	e := b.s.Endpoint()
	if _, err := CreateSession(ctx, e, endpointSession("inference-server/lab/coder")); err != nil {
		t.Fatal(err)
	}
	send := func() error {
		_, err := e.Call(ctx, "POST", "/v1/sessions/e1/messages", jsonv.NewObject("text", "secret"), 0)
		return err
	}
	kept := b.s.keptFile()
	os.Remove(kept)
	// Neither the file nor a link: asked.
	if mv := EndpointMoved(send()); mv == nil || mv.Was != "" || mv.Now != "https://lab.example.org/v1" || !strings.Contains(mv.Error(), "does not know where") {
		t.Fatalf("unknown: %v", mv)
	}
	// The chat's link has it: compared with that.
	link := "https://lab.example.org/v1"
	b.s.SetLinkedEndpointURL(func(session string) (string, string) { return "lab", link })
	if err := send(); err != nil {
		t.Fatalf("the link's address: %v", err)
	}
	link = "https://lab.old.example/v1"
	if mv := EndpointMoved(send()); mv == nil || mv.Was != "https://lab.old.example/v1" {
		t.Fatalf("the link's other address: %v", mv)
	}
	// A file that cannot be read: an error, nothing sent, and not overwritten.
	os.WriteFile(kept, []byte("{not json"), 0o600)
	b.stand.took()
	if err := send(); err == nil || EndpointMoved(err) != nil || !strings.Contains(err.Error(), "could not read the addresses") {
		t.Fatalf("unreadable: %v", err)
	}
	if _, _, err := b.s.AcceptEndpointURL(ctx, "e1", "https://lab.example.org/v1"); err == nil {
		t.Fatal("continued over a file that cannot be read")
	}
	if got, _ := os.ReadFile(kept); string(got) != "{not json" {
		t.Fatalf("overwritten: %q", got)
	}
	for _, got := range b.stand.took() {
		if strings.HasSuffix(got, "/messages") {
			t.Fatalf("sent: %s", got)
		}
	}
}

// What was confirmed is what is sent to: a Continue for another address
// than the list has now is refused with the new one; and where the hosts
// are the same (another path or scheme), the sentence says the addresses.
func TestContinueIsForTheAddressShown(t *testing.T) {
	b := newEndpointBed(t, nil)
	ctx := context.Background()
	e := b.s.Endpoint()
	cfg := b.env["XDG_CONFIG_HOME"]
	if _, err := CreateSession(ctx, e, endpointSession("inference-server/lab/coder")); err != nil {
		t.Fatal(err)
	}
	writeEndpointList(t, cfg, map[string]string{"lab": "http://lab.example.org/v2"})
	_, err := e.Call(ctx, "POST", "/v1/sessions/e1/messages", jsonv.NewObject("text", "secret"), 0)
	mv := EndpointMoved(err)
	if mv == nil || !strings.Contains(mv.Error(), "at http://lab.example.org/v2 now, and this chat was sent to https://lab.example.org/v1") {
		t.Fatalf("same host: %v", err)
	}
	if was := jsonv.String(jsonv.Path(mv.JSON(), "was")); was != "https://lab.example.org/v1" {
		t.Fatalf("was: %q", was)
	}
	// Shown v2; the list has v3 by the time the person says go on.
	writeEndpointList(t, cfg, map[string]string{"lab": "http://lab.example.org/v3"})
	_, _, err = b.s.AcceptEndpointURL(ctx, "e1", "http://lab.example.org/v2")
	if mv := EndpointMoved(err); mv == nil || mv.Now != "http://lab.example.org/v3" {
		t.Fatalf("another than shown: %v", err)
	}
	if _, u, _ := b.s.EndpointURL("e1"); u != "https://lab.example.org/v1" {
		t.Fatalf("kept %q", u)
	}
	// A name and password in the list's address are never said.
	writeEndpointList(t, cfg, map[string]string{"lab": "https://me:secret-value@lab.example.org/v1x"})
	_, err = e.Call(ctx, "POST", "/v1/sessions/e1/messages", jsonv.NewObject("text", "secret"), 0)
	if mv := EndpointMoved(err); mv == nil || strings.Contains(mv.Error(), "secret-value") || strings.Contains(fmt.Sprint(mv.JSON()), "secret-value") {
		t.Fatalf("password said: %v", err)
	}
}

// The endpoint daemon is idle where none of its sessions is in a turn, and
// where it is not running at all.
func TestEndpointSessionsIdle(t *testing.T) {
	b := newEndpointBed(t, nil)
	ctx := context.Background()
	if _, err := CreateSession(ctx, b.s.Endpoint(), endpointSession("inference-server/lab/coder")); err != nil {
		t.Fatal(err)
	}
	if !b.s.EndpointSessionsIdle(ctx) {
		t.Fatal("idle, and said busy")
	}
	b.stand.mu.Lock()
	b.stand.running = map[string]bool{"e1": true}
	b.stand.mu.Unlock()
	if b.s.EndpointSessionsIdle(ctx) {
		t.Fatal("a turn running, and said idle")
	}
	none := &Service{}
	if !none.EndpointSessionsIdle(ctx) {
		t.Fatal("no daemon, and said busy")
	}
}
