package pwcode

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
)

// A process that stands in for a daemon: this test binary, under a
// daemon's command line, until it is killed.
func init() {
	if os.Getenv("PWC_SLEEP") != "" {
		time.Sleep(time.Minute)
		os.Exit(0)
	}
}

const (
	studioHost = "studio.example"
	otherHost  = "other.example"
)

// The platform a daemon's process runs on, as its pw resolves it.
func TestProcessPlatform(t *testing.T) {
	contexts := map[string]string{"mine": studioHost, "theirs": otherHost}
	one := map[string]string{"mine": studioHost, "also-mine": studioHost}
	named := func(h string) string { return "pwt_" + base64.RawURLEncoding.EncodeToString([]byte(h)) }
	for _, c := range []struct {
		name  string
		f     process
		host  string
		fixed bool
	}{
		{"--context", process{args: "/usr/bin/pw code daemon run --context theirs"}, otherHost, true},
		{"--context=", process{args: "pw code[v8.1.2] daemon run --context=mine"}, studioHost, true},
		{"started as pw piko", process{args: "/usr/bin/pw piko daemon run --context theirs"}, otherHost, true},
		{"as pw piko, its version named", process{args: "pw piko[v8.4.0] daemon run --context=mine"}, studioHost, true},
		{"another program's daemon", process{args: "pw pikoo daemon run --context mine"}, "", false},
		{"--context before code", process{args: "pw --context theirs code daemon run", env: true}, otherHost, true},
		{"--context the CLI does not have", process{args: "pw code daemon run --context gone"}, "", true},
		{"--platform-host wins", process{args: "pw code daemon run --context theirs --platform-host https://Studio.Example/"}, studioHost, true},
		{"two contexts", process{args: "pw --context mine code daemon run --context theirs"}, "", false},
		{"a flag not known", process{args: "pw code daemon run --context mine --server x"}, "", false},
		{"not a daemon", process{args: "/usr/bin/vim notes"}, "", false},
		{"its environment's platform", process{args: "pw code daemon run --context mine", env: true, pwHost: otherHost}, otherHost, true},
		{"its environment's key", process{args: "pw code daemon run --context mine", env: true, apiKey: named(otherHost)}, otherHost, true},
		{"a key that names none", process{args: "pw code daemon run --context mine", env: true, apiKey: "set"}, "", true},
		{"PW_CONTEXT", process{args: "pw code daemon run", env: true, pwContext: "theirs"}, otherHost, true},
		{"the current context, unchanged since", process{args: "pw code daemon run", env: true, started: 1000, changed: 900}, studioHost, false},
		{"the current context, changed since", process{args: "pw code daemon run", env: true, started: 1000, changed: 1100}, "", false},
		{"the current context, changed as it started", process{args: "pw code daemon run", env: true, started: 1000, changed: 999}, "", false},
		{"no file to date", process{args: "pw code daemon run", env: true, started: 1000}, "", false},
		{"its environment hidden", process{args: "pw code[v8.1.2] daemon run", started: 1000, changed: 900}, "", false},
		// pw there is signed in to one platform: what wrote its file when
		// does not matter, nor that its environment is hidden.
		{"one platform", process{args: "pw code[v8.1.2] daemon run", started: 1000, changed: 1100, contexts: one}, studioHost, false},
		{"one other platform", process{args: "pw code[v8.1.2] daemon run", contexts: map[string]string{"theirs": otherHost}}, otherHost, false},
		{"one platform, its environment's another", process{args: "pw code daemon run", env: true, pwHost: otherHost, contexts: one}, otherHost, true},
		{"one platform, the login's another", process{args: "pw code[v8.1.2] daemon run", pwHost: otherHost, contexts: one}, "", false},
		{"one platform, the login's key another's", process{args: "pw code[v8.1.2] daemon run", apiKey: named(otherHost), contexts: one}, "", false},
		{"one platform, the login's key its own", process{args: "pw code[v8.1.2] daemon run", apiKey: named(studioHost), pwHost: studioHost, contexts: one}, studioHost, false},
		{"a context with no platform", process{args: "pw code[v8.1.2] daemon run", contexts: map[string]string{"mine": studioHost, "x": ""}}, "", false},
		{"not signed in", process{args: "pw code[v8.1.2] daemon run", contexts: map[string]string{}}, "", false},
	} {
		c.f.uid, c.f.me = "501", "501"
		if c.f.current = "mine"; c.f.contexts == nil {
			c.f.contexts = contexts
		}
		if host, fixed := c.f.platformHost(); host != c.host || fixed != c.fixed {
			t.Errorf("%s: %q %v", c.name, host, fixed)
		}
		if c.host == "" && c.f.unknown("") == "" {
			t.Errorf("%s: no reason", c.name)
		}
		c.f.me = "502"
		if host, _ := c.f.platformHost(); host != "" {
			t.Errorf("%s: another account's process gave %q", c.name, host)
		}
	}
}

// pwLists is pw's JSON list of items as it prints one.
func pwLists(items ...string) string {
	var out bytes.Buffer
	json.Indent(&out, []byte("["+strings.Join(items, ",")+"]"), "", "  ")
	return out.String()
}

func TestParseProcess(t *testing.T) {
	// Linux, over ssh: the platform's lines, then pw's contexts.
	f := parseProcess("uid 501\nargs /home/me/bin/pw code daemon run \nstat 77 (pw (x) y) S 1 77 77 0 -1 4194560 1 0 0 0 5 3 0 0 20 0 18 0 5000 1 2\n" +
		"btime 1000\ntck 100\nme 501\nnow 2000\nenv yes\nPW_CONTEXT \nPW_PLATFORM_HOST \nfile /home/me/.config/pw/credentials\nmtime 900\ncontexts\n" +
		pwLists(`{"name":"a","server":"https://studio.example","isCurrent":true}`, `{"name":"b","server":"other.example"}`) + "\nBye [for now]\n")
	if f.started != 1050 || f.changed != 900 || !f.env || f.current != "a" || f.contexts["b"] != otherHost || f.args != "/home/me/bin/pw code daemon run" {
		t.Fatalf("%+v", f)
	}
	if host, _ := f.platformHost(); host != studioHost {
		t.Fatal(host)
	}
	// Windows: its command line, and nothing of its environment.
	f = parseProcess("args \"C:\\Users\\me\\pw.exe\" code daemon run --context a --platform-host studio.example\r\nuid S-1-5-21\r\nme S-1-5-21\r\n")
	if host, _ := f.platformHost(); host != studioHost {
		t.Fatalf("%+v", f)
	}
	// macOS: ps's elapsed time.
	f = parseProcess("uid 501\netime 01-02:03:04\nargs pw code daemon run\nme 501\nnow 200000\n")
	if f.started != 200000-93784 || f.env {
		t.Fatalf("%+v", f)
	}
}

// The script reads a real process on this computer: its command line, its
// start and what its environment says, and no credential.
func TestReadsAProcess(t *testing.T) {
	dir := t.TempDir()
	cred := filepath.Join(dir, ".credentials")
	os.WriteFile(cred, []byte(`{"currentIdentity":"mine","identities":{"mine":{"server":"https://studio.example"},"theirs":{"server":"https://other.example"}}}`), 0o600)
	old := time.Now().Add(-time.Hour)
	os.Chtimes(cred, old, old)
	start := func(env []string, args ...string) int {
		exe, _ := os.Executable()
		cmd := exec.Command(exe)
		cmd.Args = append([]string{"/opt/bin/pw"}, args...)
		cmd.Env = append([]string{"PWC_SLEEP=1", "HOME=" + dir, "PW_CREDENTIALS_DIR=" + dir}, env...)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
		time.Sleep(100 * time.Millisecond)
		return cmd.Process.Pid
	}
	// Windows tells no other process's environment, so the Studio reads its
	// own credentials file there: the same one, as for a daemon of this user.
	s := New(newPlatform(t, map[string]string{"PW_CREDENTIALS_DIR": dir}))
	s.checkPlatform = true
	host := func(pid int) string {
		return s.daemonHost(context.Background(), daemonAt{}, jsonv.NewObject("pid", float64(pid)), &platformSeen{})
	}
	if got := host(start(nil, "code", "daemon", "run", "--context", "theirs")); got != otherHost {
		out, err := s.readProcess(context.Background(), daemonAt{}, os.Getpid())
		t.Fatalf("--context: %q\n%s %v", got, out, err)
	}
	if got := host(start(nil, "code", "daemon", "run", "--context", "mine", "--platform-host", studioHost)); got != studioHost {
		t.Fatalf("--platform-host: %q", got)
	}
	if got := host(start(nil, "vim")); got != "" {
		t.Fatalf("not a daemon: %q", got)
	}
	// The rest is told by the environment, which some systems hide.
	key := "pwt_" + base64.RawURLEncoding.EncodeToString([]byte(otherHost)) + ".very-secret"
	pid := start([]string{"PW_API_KEY=" + key}, "code", "daemon", "run")
	out, err := s.readProcess(context.Background(), daemonAt{}, pid)
	if err != nil || strings.Contains(out, "very-secret") {
		t.Fatal("the credential was printed", err)
	}
	if !strings.Contains(out, "env yes") {
		if runtime.GOOS == "linux" {
			t.Fatal(out)
		}
		if got := host(pid); got != "" {
			t.Fatalf("no environment: %q", got)
		}
		return
	}
	if got := host(pid); got != otherHost {
		t.Fatalf("PW_API_KEY: %q", got)
	}
	pid = start(nil, "code", "daemon", "run")
	if got := host(pid); got != studioHost {
		t.Fatalf("the current context: %q", got)
	}
	os.Chtimes(cred, time.Now().Add(time.Minute), time.Now().Add(time.Minute))
	if got := host(pid); got != "" {
		t.Fatalf("the current context, changed since: %q", got)
	}
}

// checkedDaemon is a stand-in daemon whose status is st, with the paths it
// was asked for.
type checkedDaemon struct {
	mu   sync.Mutex
	st   map[string]any
	seen []string
	sock string
}

func newCheckedDaemon(t *testing.T, st map[string]any) *checkedDaemon {
	d := &checkedDaemon{st: st}
	d.sock = pwcodetest.Socket(t, http.HandlerFunc(d.serve))
	return d
}

func (d *checkedDaemon) serve(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if r.URL.Path == "/v1/status" {
		out := map[string]any{"protocolVersion": 2, "version": "v", "pid": 4242, "sessions": 0}
		for k, v := range d.st {
			out[k] = v
		}
		send(w, 200, out)
		return
	}
	d.seen = append(d.seen, r.Method+" "+r.URL.Path)
	send(w, 200, map[string]any{"id": "s1"})
}

func (d *checkedDaemon) set(k string, v any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.st[k] = v
}

func (d *checkedDaemon) asked() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := d.seen
	d.seen = nil
	return out
}

func checkedService(t *testing.T, sock string) *Service {
	s := New(newPlatform(t, map[string]string{"PW_CODE_SOCKET": sock, "PW_GATEWAY_URL": "https://" + studioHost + "/api/openai/v1", "PW_CLI": "/bin/false"}))
	s.checkPlatform = true
	s.processOf = func(daemonAt, int) (string, error) { return "", errors.New("no process") }
	t.Cleanup(func() { s.CloseBridges() })
	return s
}

// everything is each way a client reaches a daemon with the person's work.
func everything(ctx context.Context, c Client) map[string]error {
	out := map[string]error{}
	_, out["create"] = CreateSession(ctx, c, jsonv.NewObject("workspace", "/w", "prompt", "secret"))
	_, out["send"] = c.Call(ctx, http.MethodPost, "/v1/sessions/s1/messages", map[string]string{"text": "secret"}, 0)
	_, out["attach"] = c.Call(ctx, http.MethodPost, "/v1/sessions/s1/attach", map[string]any{}, 0)
	_, out["get"] = GetSession(ctx, c, "s1")
	_, out["models"] = c.Call(ctx, http.MethodGet, "/v1/models", nil, 0)
	if b, ok := c.(interface {
		GetBytes(context.Context, string, int64) (*Bytes, error)
	}); ok {
		_, out["bytes"] = b.GetBytes(ctx, "/v1/sessions/s1/images/1", 1000)
	}
	if st, ok := c.(interface {
		GetStream(context.Context, string) (*Stream, error)
	}); ok {
		v, err := st.GetStream(ctx, "/v1/sessions/s1/file")
		if v != nil {
			v.Body.Close()
		}
		out["stream"] = err
	}
	if d, ok := c.(interface {
		Dial(context.Context) (io.ReadWriteCloser, error)
	}); ok {
		conn, err := d.Dial(ctx)
		if conn != nil {
			conn.Close()
		}
		out["events"] = err
	}
	return out
}

func wantRefused(t *testing.T, errs map[string]error, host string) {
	t.Helper()
	for what, err := range errs {
		pe := OnAnotherPlatform(err)
		if pe == nil || pe.Daemon != host || pe.Studio != studioHost {
			t.Errorf("%s: %v", what, err)
		}
		var ae *apierr.Error
		if !errors.As(err, &ae) || ae.Status != http.StatusConflict {
			t.Errorf("%s: not a 409: %v", what, err)
		}
	}
}

// Nothing of the person's reaches a daemon on another platform, or one
// that does not say.
func TestRefusesAnotherPlatform(t *testing.T) {
	ctx := context.Background()
	for _, host := range []string{otherHost, ""} {
		d := newCheckedDaemon(t, map[string]any{"platformHost": host})
		s := checkedService(t, d.sock)
		wantRefused(t, everything(ctx, s.Local()), host)
		_, err := s.EnsureDaemon(ctx)
		wantRefused(t, map[string]error{"ensure": err}, host)
		if got := d.asked(); len(got) != 0 {
			t.Fatalf("the daemon was sent %v", got)
		}
		want := "piko on this computer runs on other.example; this Studio uses studio.example."
		if host == "" {
			want = "piko on this computer does not say which ACTIVATE platform it runs on; this Studio uses studio.example."
		}
		if pe := s.LastRefused(s.Local()); pe == nil || pe.Error() != want {
			t.Fatal(pe)
		}
		// On the Studio's, all of it goes.
		d.set("platformHost", "https://"+studioHost)
		for what, err := range everything(ctx, s.Local()) {
			if err != nil && what != "stream" {
				t.Errorf("%s: %v", what, err)
			}
		}
		if got := strings.Join(d.asked(), " "); !strings.Contains(got, "POST /v1/sessions ") {
			t.Fatal(got)
		}
		if _, err := s.EnsureDaemon(ctx); err != nil || s.LastRefused(s.Local()) != nil {
			t.Fatal(err)
		}
	}
}

// Without a field in its status, the daemon's process tells, asked once
// for each pid.
func TestPlatformByProcess(t *testing.T) {
	ctx := context.Background()
	d := newCheckedDaemon(t, map[string]any{})
	s := checkedService(t, d.sock)
	reads, args := 0, "pw code daemon run --platform-host "+studioHost
	s.processOf = func(at daemonAt, pid int) (string, error) {
		reads++
		return "uid 1\nme 1\nargs " + args + "\n", nil
	}
	for range 3 {
		if _, err := GetSession(ctx, s.Local(), "s1"); err != nil {
			t.Fatal(err)
		}
	}
	if reads != 1 {
		t.Fatal(reads)
	}
	// Another daemon in its place is looked at afresh.
	args = "pw code daemon run --platform-host " + otherHost
	d.set("pid", 4343)
	d.asked()
	_, err := GetSession(ctx, s.Local(), "s1")
	wantRefused(t, map[string]error{"get": err}, otherHost)
	if got := d.asked(); len(got) != 0 || reads != 2 {
		t.Fatal(got, reads)
	}
}

// A Studio on no platform refuses any daemon.
func TestNoPlatformOfItsOwn(t *testing.T) {
	d := newCheckedDaemon(t, map[string]any{"platformHost": otherHost})
	s := New(newPlatform(t, map[string]string{"PW_CODE_SOCKET": d.sock, "OPENAI_BASE_URL": "http://127.0.0.1:9/v1", "OPENAI_API_KEY": "x"}))
	s.checkPlatform = true
	if _, err := GetSession(context.Background(), s.Local(), "s1"); s.p.StudioHost() == "" && OnAnotherPlatform(err) == nil {
		t.Fatal(err)
	}
}

// TestHelperCheckedDaemon is the far end of a bridge to a daemon.
func TestHelperCheckedDaemon(t *testing.T) {
	if os.Getenv("PWC_CHECKED") == "" {
		t.Skip("a helper")
	}
	pwcodetest.ServeStdio(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f, _ := os.OpenFile(os.Getenv("PWC_LOG"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		fmt.Fprintln(f, r.Method, r.URL.Path)
		f.Close()
		if r.URL.Path == "/v1/status" {
			host, _ := os.ReadFile(os.Getenv("PWC_HOSTFILE"))
			send(w, 200, map[string]any{"protocolVersion": 2, "pid": 99, "sessions": 0, "platformHost": string(host)})
			return
		}
		send(w, 200, map[string]any{"id": "s1"})
	}))
	os.Exit(0)
}

// A cluster's daemon, over pw ssh, is checked on the same connection.
func TestRemoteRefusesAnotherPlatform(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	log, hostFile := filepath.Join(dir, "log"), filepath.Join(dir, "host")
	exe, _ := os.Executable()
	s := checkedService(t, filepath.Join(dir, "none.sock"))
	s.SetBridgeSpawn(func(resource, key string) *exec.Cmd {
		cmd := exec.Command(exe, "-test.run=TestHelperCheckedDaemon")
		cmd.Env = append(os.Environ(), "PWC_CHECKED=1", "PWC_LOG="+log, "PWC_HOSTFILE="+hostFile)
		return cmd
	})
	sent := func() string {
		b, _ := os.ReadFile(log)
		os.Remove(log)
		return strings.ReplaceAll(strings.ReplaceAll(string(b), "GET /v1/status\n", ""), "\n", " ")
	}
	c := s.Remote("pw://me/cluster-a", "key")
	for _, host := range []string{otherHost, ""} {
		os.WriteFile(hostFile, []byte(host), 0o644)
		wantRefused(t, everything(ctx, c), host)
		wantRefused(t, map[string]error{"machine": s.CheckMachine(ctx, "pw://me/cluster-a", "key")}, host)
		if got := sent(); got != "" {
			t.Fatalf("the daemon was sent %s", got)
		}
	}
	if pe := s.LastRefused(c); pe == nil || !strings.HasPrefix(pe.Error(), "piko on cluster-a does not say") {
		t.Fatal(pe)
	}
	os.WriteFile(hostFile, []byte(studioHost), 0o644)
	if _, err := CreateSession(ctx, c, jsonv.NewObject("workspace", "/w")); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckMachine(ctx, "pw://me/cluster-a", "key"); err != nil {
		t.Fatal(err)
	}
	if got := sent(); got != "POST /v1/sessions " {
		t.Fatal(got)
	}
}

// A daemon the Studio starts on a machine is started on its platform.
func TestRemoteStartNamesThePlatform(t *testing.T) {
	ctx := context.Background()
	s := checkedService(t, filepath.Join(t.TempDir(), "none.sock"))
	list := ""
	s.bridges.command = func(resource, key, remote string) *exec.Cmd { return exec.Command("printf", "%s", answered(list, 0)) }
	start := func(resource string) string {
		cmd, err := s.Remote(resource, "k").(*remoteClient).command(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return cmd.Args[len(cmd.Args)-1]
	}
	list = pwLists(`{"name":"b","server":"other.example","isCurrent":true}`, `{"name":"a","server":"studio.example"}`)
	if got := start("one"); got != "pw code daemon proxy --ensure --context a --platform-host "+studioHost {
		t.Fatal(got)
	}
	list = "[]"
	if got := start("two"); got != "pw code daemon proxy --ensure --platform-host "+studioHost {
		t.Fatal(got)
	}
	// Signed in to another platform only: none is started.
	list = pwLists(`{"name":"b","server":"other.example","isCurrent":true}`)
	if got := start("three"); got != "pw code daemon proxy" {
		t.Fatal(got)
	}
}

// The relay takes nothing to a machine its check refuses, but a stop.
func TestRelayAsksFirst(t *testing.T) {
	ctx := context.Background()
	c := Relay("http://127.0.0.1:1", "k", "m1")
	c.Check = func(context.Context) error {
		return &PlatformError{Site: "cluster-a", Daemon: otherHost, Studio: studioHost}
	}
	_, err := c.Call(ctx, http.MethodPost, "/v1/sessions", map[string]string{"prompt": "secret"}, 0)
	wantRefused(t, map[string]error{"create": err}, otherHost)
	_, err = c.Call(ctx, http.MethodPost, "/v1/sessions/s1/messages", map[string]string{"text": "secret"}, 0)
	wantRefused(t, map[string]error{"send": err}, otherHost)
	if _, err = c.Call(ctx, http.MethodPost, "/v1/sessions/s1/interrupt", nil, 0); err == nil || OnAnotherPlatform(err) != nil {
		t.Fatal(err)
	}
}

// Restarting ends live sessions only where the person agreed to that many.
func TestRestart(t *testing.T) {
	ctx := context.Background()
	dir, _ := os.MkdirTemp("", "pwr")
	defer os.RemoveAll(dir)
	sock, calls, cli := filepath.Join(dir, "code.sock"), filepath.Join(dir, "calls"), filepath.Join(dir, "pw")
	os.WriteFile(cli, []byte("#!/bin/sh\necho \"$@\" >> "+calls+"\n"), 0o755)
	var mu sync.Mutex
	running, stops, st := true, 0, map[string]any{"pid": 10, "sessions": 2, "platformHost": otherHost, "protocolVersion": 2}
	pwcodetest.Listen(t, sock, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if b, _ := os.ReadFile(calls); !running && len(b) > 0 {
			running = true
			st["pid"], st["sessions"], st["platformHost"] = 11, 0, studioHost
		}
		switch {
		case !running:
			panic(http.ErrAbortHandler)
		case r.URL.Path == "/v1/status":
			send(w, 200, st)
		case r.URL.Path == "/v1/shutdown":
			stops++
			running = false
			w.WriteHeader(204)
		default:
			t.Errorf("asked %s", r.URL.Path)
		}
	}))
	s := checkedService(t, sock)
	s.p = newPlatform(t, map[string]string{"PW_CODE_SOCKET": sock, "PW_CLI": cli, "PW_GATEWAY_URL": "https://" + studioHost + "/api/openai/v1"})
	for _, agreed := range []int{0, 1} {
		_, err := s.Restart(ctx, s.Local(), agreed)
		var live *SessionsError
		if !errors.As(err, &live) || live.Sessions != 2 {
			t.Fatal(err)
		}
	}
	if stops != 0 {
		t.Fatal("stopped without being told to")
	}
	if _, err := s.Restart(ctx, s.Local(), 2); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(calls)
	if stops != 1 || strings.TrimSpace(string(b)) != "code daemon start --platform-host "+studioHost {
		t.Fatalf("%d %q", stops, b)
	}
	// One on the Studio's platform already is left running.
	if _, err := s.Restart(ctx, s.Local(), 9); err != nil || stops != 1 {
		t.Fatal(err, stops)
	}
}
