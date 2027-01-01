package terminal

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/sessions"
)

func TestParseTarget(t *testing.T) {
	cases := []struct {
		name, query string
		local       bool
		site        string
		fails       bool
	}{
		{"default is this computer", "", true, "", false},
		{"local", "kind=local", true, "", false},
		{"ssh destination", "kind=ssh&destination=ada%40host.example", false, "ssh://ada@host.example", false},
		{"ssh with a port", "kind=ssh&destination=host&port=2222", false, "ssh://host:2222", false},
		{"an ssh destination that is not one", "kind=ssh&destination=host%3Brm%20-rf", false, "", true},
		{"a cluster", "kind=pw&site=cluster-a", false, "cluster-a", false},
		{"a cluster by its address", "kind=pw&site=pw%3A%2F%2Fada%2Fcluster-a", false, "pw://ada/cluster-a", false},
		{"a cluster name with a shell word", "kind=pw&site=cluster-a%3B%20rm", false, "", true},
		{"an unknown kind", "kind=ftp", false, "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := parseTarget(mustQuery(c.query))
			if c.fails {
				if err == nil {
					t.Fatalf("want an error, got %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.local != c.local || got.site != c.site {
				t.Fatalf("got %+v, want local=%v site=%q", got, c.local, c.site)
			}
		})
	}
}

func mustQuery(raw string) map[string][]string {
	v, _ := url.ParseQuery(raw)
	return v
}

// TestCommandBuildsLoginShell checks the argv the PTY runs, without
// connecting anywhere.
func TestCommandBuildsLoginShell(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	// The app starts from the desktop, where no TERM names a terminal, or
	// from a terminal of its own whose COLORTERM is not the page's.
	t.Setenv("TERM", "dumb")
	t.Setenv("COLORTERM", "rxvt-xpm")
	pool := remote.New(remote.Options{
		Getenv:      os.Getenv,
		PwCLI:       func() string { return "/bin/echo" },
		GatewayBase: func() string { return "" },
	})
	s := &Routes{pool: pool}

	local, err := s.command(target{local: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(local.Args, " "); got != "/bin/sh -l" {
		t.Fatalf("local shell: got %q", got)
	}
	// The shell is for a person: not the deployment's own key.
	t.Setenv("PW_API_KEY", "deployment-key")
	scrubbed, err := s.command(target{local: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, kv := range scrubbed.Env {
		if strings.HasPrefix(kv, "PW_API_KEY=") {
			t.Fatalf("the local shell inherits the deployment's key: %q", kv)
		}
	}

	ssh, err := s.command(target{site: "ssh://ada@host.example"}, "")
	if err != nil {
		t.Fatal(err)
	}
	if ssh.Args[0] != "ssh" || !contains(ssh.Args, "-tt") || ssh.Args[len(ssh.Args)-1] != "ada@host.example" {
		t.Fatalf("ssh argv: got %q", ssh.Args)
	}

	if _, err := s.command(target{site: "cluster-a"}, ""); err == nil {
		t.Fatal("a pw ssh login without a key must be refused")
	}
	pw, err := s.command(target{site: "cluster-a"}, "own-key")
	if err != nil {
		t.Fatal(err)
	}
	if pw.Args[len(pw.Args)-1] != "cluster-a" || !contains(pw.Args, "ssh") {
		t.Fatalf("pw ssh argv: got %q", pw.Args)
	}

	// The page draws with xterm.js whatever the server inherited, and a
	// shell that is not told so cannot move the cursor: zsh's line editor
	// writes a bare space for Backspace and appends a shorter history
	// line after the longer one instead of overwriting it.
	for _, c := range []struct {
		name string
		cmd  *exec.Cmd
	}{{"local", local}, {"ssh", ssh}, {"pw", pw}} {
		if got := envValue(c.cmd, "TERM"); got != "xterm-256color" {
			t.Errorf("%s shell: TERM is %q, want %q", c.name, got, "xterm-256color")
		}
		// xterm.js draws 24-bit color, and a program that is not told so
		// falls back to the 256-color palette: piko's band behind a message
		// is then a fixed grey instead of a step off the terminal's own
		// background.
		if got := envValue(c.cmd, "COLORTERM"); got != "truecolor" {
			t.Errorf("%s shell: COLORTERM is %q, want %q", c.name, got, "truecolor")
		}
	}
}

// envValue is what cmd runs with, or what it inherits when it names none.
func envValue(cmd *exec.Cmd, name string) string {
	env := cmd.Env
	if env == nil {
		env = os.Environ()
	}
	for _, kv := range env {
		if k, v, _ := strings.Cut(kv, "="); k == name {
			return v
		}
	}
	return ""
}

func contains(words []string, want string) bool {
	for _, w := range words {
		if w == want {
			return true
		}
	}
	return false
}

// TestReadyGatesTheTerminal checks the preflight the page asks before
// opening a socket, whose answer a refused WebSocket cannot show: a cluster
// needs the viewer's own key, and this computer needs sign-in off, as
// agentsites.LocalSiteAllowed has it.
func TestReadyGatesTheTerminal(t *testing.T) {
	pool := remote.New(remote.Options{Getenv: os.Getenv, PwCLI: func() string { return "/bin/echo" }, GatewayBase: func() string { return "" }})
	signedIn := &Routes{
		a:    &app.App{Log: slog.Default()},
		pool: pool,
		viewer: func(*http.Request) (*platform.Viewer, error) {
			return &platform.Viewer{AuthEnabled: true, User: &platform.User{ID: "u"}}, nil
		},
		key: func(*platform.Viewer) (string, error) { return "", nil },
	}
	req := httptest.NewRequest(http.MethodGet, "/api/terminal/ready?kind=pw&site=cluster-a", nil)
	if _, err := signedIn.ready(httptest.NewRecorder(), req); err == nil {
		t.Fatal("a cluster with no key of the viewer's own must be refused")
	}
	local := httptest.NewRequest(http.MethodGet, "/api/terminal/ready?kind=local", nil)
	if _, err := signedIn.ready(httptest.NewRecorder(), local); err == nil {
		t.Fatal("with sign-in on, a shell on this computer must be refused")
	}
	host := httptest.NewRequest(http.MethodGet, "/api/terminal/ready?kind=ssh&destination=ada@host.example", nil)
	if _, err := signedIn.ready(httptest.NewRecorder(), host); err == nil {
		t.Fatal("with sign-in on, a shell on an ssh host must be refused: it logs in with the Studio's own keys")
	}

	alone := &Routes{
		a:      &app.App{Log: slog.Default()},
		pool:   pool,
		viewer: func(*http.Request) (*platform.Viewer, error) { return &platform.Viewer{}, nil },
		key:    func(*platform.Viewer) (string, error) { return "", nil },
	}
	local.Host = "127.0.0.1:4100"
	if v, err := alone.ready(httptest.NewRecorder(), local); err != nil {
		t.Fatalf("without sign-in this computer needs no key: %v", err)
	} else if v == nil {
		t.Fatal("ready says nothing")
	}
}

// TestTerminalFollowsTheSections checks that a deployment whose pages
// leave out the terminal refuses it, and one that lists it does not. (With
// sign-in off, the server answers only at the Studio's own addresses before
// any route: sessions.Own.)
func TestTerminalFollowsTheSections(t *testing.T) {
	pool := remote.New(remote.Options{Getenv: os.Getenv, PwCLI: func() string { return "/bin/echo" }, GatewayBase: func() string { return "" }})
	open := func(sections []string) *Routes {
		return &Routes{
			a:        &app.App{Log: slog.Default()},
			pool:     pool,
			viewer:   func(*http.Request) (*platform.Viewer, error) { return &platform.Viewer{}, nil },
			key:      func(*platform.Viewer) (string, error) { return "k", nil },
			sections: func() []string { return sections },
		}
	}
	ask := func(s *Routes) error {
		r := httptest.NewRequest(http.MethodGet, "/api/terminal/ready?kind=pw&site=cluster-a", nil)
		_, err := s.ready(httptest.NewRecorder(), r)
		return err
	}
	if err := ask(open(nil)); err != nil {
		t.Errorf("refused: %v", err)
	}
	if err := ask(open([]string{"search", "settings", "help"})); err == nil {
		t.Error("a deployment whose pages leave out the terminal must refuse it")
	}
	if err := ask(open([]string{"search", "terminal", "settings"})); err != nil {
		t.Errorf("a deployment that lists the terminal refused it: %v", err)
	}
}

// A request the server answered only in warn mode (a Studio the workflow
// started, or in a container, that knows no address of its own) opens a
// terminal only as before the server's check: sent to an IP address,
// localhost or a name under .localhost, or through a proxy that names the
// host. Any other request was decided by the server's check.
func TestAWarnedTerminalKeepsItsOwnRule(t *testing.T) {
	pool := remote.New(remote.Options{Getenv: os.Getenv, PwCLI: func() string { return "/bin/echo" }, GatewayBase: func() string { return "" }})
	open := func(signIn bool) *Routes {
		return &Routes{
			a:    &app.App{Log: slog.Default()},
			pool: pool,
			viewer: func(*http.Request) (*platform.Viewer, error) {
				if signIn {
					return &platform.Viewer{AuthEnabled: true, User: &platform.User{ID: "u"}}, nil
				}
				return &platform.Viewer{}, nil
			},
			key:      func(*platform.Viewer) (string, error) { return "k", nil },
			sections: func() []string { return nil },
		}
	}
	ask := func(s *Routes, host, fwd string, warned bool) error {
		r := httptest.NewRequest(http.MethodGet, "/api/terminal/ready?kind=pw&site=cluster-a", nil)
		r.Host = host
		if fwd != "" {
			r.Header.Set("X-Forwarded-Host", fwd)
		}
		if warned {
			r = sessions.MarkWarned(r)
		}
		_, err := s.ready(httptest.NewRecorder(), r)
		return err
	}
	alone := open(false)
	for _, h := range []string{"127.0.0.1:4100", "localhost:4100", "[::1]:4100", "studio.localhost", "192.168.1.5:4100"} {
		if err := ask(alone, h, "", true); err != nil {
			t.Errorf("warned, host %s refused: %v", h, err)
		}
	}
	if err := ask(alone, "studio.example.org:4100", "", true); err == nil {
		t.Error("warned, a name with no proxy must be refused")
	}
	if err := ask(alone, "127.0.0.1:4100", "studio-1.sessions.example.net", true); err != nil {
		t.Errorf("warned, through the session ingress refused: %v", err)
	}
	if err := ask(alone, "workstation:4100", "", false); err != nil {
		t.Errorf("the server's check let it through: %v", err)
	}
	if err := ask(open(true), "studio.example.org", "", false); err != nil {
		t.Errorf("with sign-in on a name is the deployment's own: %v", err)
	}
}

// TestLocalShellOverWebSocket runs a real shell in a PTY and types into it.
func TestLocalShellOverWebSocket(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("no /bin/sh")
	}
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("TERM", "dumb")
	s := &Routes{
		a:          &app.App{Log: slog.Default()},
		viewer:     func(*http.Request) (*platform.Viewer, error) { return &platform.Viewer{}, nil },
		key:        func(*platform.Viewer) (string, error) { return "", nil },
		sameOrigin: func(*http.Request) bool { return true },
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/terminal/socket", s.socket)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	origin := "http://" + strings.TrimPrefix(srv.URL, "http://")
	ws, err := websocket.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/terminal/socket?kind=local&cols=100&rows=30", "", origin)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer ws.Close()
	ws.PayloadType = websocket.BinaryFrame
	_ = ws.SetReadDeadline(time.Now().Add(20 * time.Second))

	// The echo of this line holds STUDIO_%s_OK; only the shell's answer
	// holds STUDIO_terminal_OK, so finding it proves output came back.
	line := []byte("printf 'STUDIO_%s_OK\\n' terminal\n")
	if _, err := ws.Write(append([]byte{frameInput}, line...)); err != nil {
		t.Fatalf("write: %v", err)
	}
	// The shell is told what terminal draws it, whatever this process has.
	// The command's own echo holds no "TERM=", so only the answer matches.
	term := []byte("printf '%s=%s\\n' TERM \"$TERM\"\n")
	if _, err := ws.Write(append([]byte{frameInput}, term...)); err != nil {
		t.Fatalf("write: %v", err)
	}
	// A resize the shell ignores but the PTY must accept.
	if _, err := ws.Write(append([]byte{frameResize}, []byte(`{"cols":120,"rows":40}`)...)); err != nil {
		t.Fatalf("resize: %v", err)
	}

	var out bytes.Buffer
	for {
		var b []byte
		if err := websocket.Message.Receive(ws, &b); err != nil {
			t.Fatalf("read: %v (output so far %q)", err, out.String())
		}
		if len(b) == 0 {
			continue
		}
		switch b[0] {
		case frameOutput:
			out.Write(b[1:])
			seen := out.String()
			if i := strings.Index(seen, "TERM="); i >= 0 {
				rest := seen[i+len("TERM="):]
				if j := strings.IndexAny(rest, "\r\n"); j >= 0 && rest[:j] != "xterm-256color" {
					t.Fatalf("the shell's TERM is %q, want %q", rest[:j], "xterm-256color")
				}
			}
			// Both answers, whichever the shell runs first.
			if strings.Contains(seen, "TERM=xterm-256color") && strings.Contains(seen, "STUDIO_terminal_OK") {
				return
			}
		case frameExit:
			t.Fatalf("shell exited before the marker: %q", out.String())
		}
	}
}

// TestLibraryShellStartsInItsFolder checks a shell asked for by library:
// it opens on the system the library is on, in its folder, and a library
// the viewer does not see, or one on this computer with sign-in on, is
// refused.
func TestLibraryShellStartsInItsFolder(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	here := t.TempDir()
	roots := []kb.LibraryRoot{
		{Lib: kb.Library{ID: "notes", Label: "Notes"}, Root: here},
		{Lib: kb.Library{ID: "proj", Label: "Project"}, Site: "ssh://ada@host.example", Root: "/data/proj x", SSH: true},
		{Lib: kb.Library{ID: "runs", Label: "Runs"}, Site: "cluster-a", Root: "/home/ada/ada's runs"},
	}
	pool := remote.New(remote.Options{Getenv: os.Getenv, PwCLI: func() string { return "/bin/echo" }, GatewayBase: func() string { return "" }})
	open := func(signIn bool) *Routes {
		return &Routes{
			a:    &app.App{Log: slog.Default()},
			pool: pool,
			viewer: func(*http.Request) (*platform.Viewer, error) {
				if signIn {
					return &platform.Viewer{AuthEnabled: true, User: &platform.User{ID: "u"}}, nil
				}
				return &platform.Viewer{}, nil
			},
			key:   func(*platform.Viewer) (string, error) { return "own-key", nil },
			roots: func(*http.Request) ([]kb.LibraryRoot, error) { return roots, nil },
		}
	}
	ask := func(s *Routes, id string) (target, error) {
		r := httptest.NewRequest(http.MethodGet, "/api/terminal/ready?kind=library&library="+id, nil)
		r.Host = "127.0.0.1:4100"
		t, _, err := s.prepare(r)
		return t, err
	}
	alone := open(false)

	got, err := ask(alone, "notes")
	if err != nil || !got.local || got.dir != here {
		t.Fatalf("a library here: got %+v, %v", got, err)
	}
	cmd, err := alone.command(got, "")
	if err != nil || cmd.Dir != here {
		t.Fatalf("the shell here starts in %q (%v), want %q", cmd.Dir, err, here)
	}

	got, err = ask(alone, "proj")
	if err != nil || got.site != "ssh://ada@host.example" || got.dir != "/data/proj x" {
		t.Fatalf("a library over ssh: got %+v, %v", got, err)
	}
	cmd, err = alone.command(got, "")
	if err != nil {
		t.Fatal(err)
	}
	if last := cmd.Args[len(cmd.Args)-1]; !strings.HasPrefix(last, "cd -- '/data/proj x';") || !contains(cmd.Args, "ada@host.example") {
		t.Fatalf("ssh argv: got %q", cmd.Args)
	}

	got, err = ask(alone, "runs")
	if err != nil || got.site != "cluster-a" || got.dir != "/home/ada/ada's runs" {
		t.Fatalf("a library on a cluster: got %+v, %v", got, err)
	}
	if typed := string(remote.TypeCd(got.dir)); typed != ` cd -- '/home/ada/ada'\''s runs'`+"\r" {
		t.Fatalf("the cd typed on a cluster: %q", typed)
	}

	if _, err := ask(alone, "elsewhere"); err == nil {
		t.Fatal("a library the viewer does not see must be refused")
	}
	if _, err := ask(open(true), "notes"); err == nil {
		t.Fatal("with sign-in on, a library on this computer must be refused, as this computer's shell is")
	}
	if _, err := ask(open(true), "proj"); err == nil {
		t.Fatal("with sign-in on, a library on an ssh host must be refused: it logs in with the Studio's own keys")
	}
	if got, err := ask(open(true), "runs"); err != nil || got.site != "cluster-a" {
		t.Fatalf("with sign-in on, a library on a cluster opens with the viewer's own key: got %+v, %v", got, err)
	}

	// The menu leaves out what it would refuse.
	list := func(s *Routes) string {
		v, err := s.libraries(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/terminal/libraries", nil))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(v)
		return string(b)
	}
	if l := list(alone); !strings.Contains(l, `"notes"`) || !strings.Contains(l, `"proj"`) || !strings.Contains(l, `"runs"`) {
		t.Fatalf("sign-in off lists %s", l)
	}
	if l := list(open(true)); strings.Contains(l, `"notes"`) || strings.Contains(l, `"proj"`) || !strings.Contains(l, `"runs"`) {
		t.Fatalf("sign-in on lists %s", l)
	}
}

// TestWorkspaceStartsBeforeItsShell checks that a shell on the viewer's own
// workspace first asks for the workspace to start, with the viewer's key,
// and says so in the pane, and only then runs pw ssh: pw ssh connects only
// to a running workspace, and an idle one is scaled down.
func TestWorkspaceStartsBeforeItsShell(t *testing.T) {
	// The spawn stand-in marks that the shell started, then echoes its
	// arguments, so the start can check the shell has not run yet.
	dir := t.TempDir()
	marker := filepath.Join(dir, "spawned")
	script := filepath.Join(dir, "spawn")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n: > '"+marker+"'\necho \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	spawn := func(k string) string {
		if k == "STUDIO_REMOTE_SPAWN" {
			return script
		}
		return os.Getenv(k)
	}
	var woke []string
	shellBeforeStart := false
	s := &Routes{
		a:    &app.App{Log: slog.Default()},
		pool: remote.New(remote.Options{Getenv: spawn, PwCLI: func() string { return "/bin/echo" }, GatewayBase: func() string { return "" }}),
		viewer: func(*http.Request) (*platform.Viewer, error) {
			return &platform.Viewer{AuthEnabled: true, User: &platform.User{ID: "u"}}, nil
		},
		key:        func(*platform.Viewer) (string, error) { return "own-key", nil },
		sameOrigin: func(*http.Request) bool { return true },
		wake: func(_ context.Context, key string) error {
			woke = append(woke, key)
			if _, err := os.Stat(marker); err == nil {
				shellBeforeStart = true
			}
			return nil
		},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/terminal/socket", s.socket)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	ws, err := websocket.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/terminal/socket?kind=pw&site=workspace", "", srv.URL)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer ws.Close()
	_ = ws.SetReadDeadline(time.Now().Add(20 * time.Second))
	var out bytes.Buffer
	for {
		var b []byte
		if err := websocket.Message.Receive(ws, &b); err != nil {
			t.Fatalf("read: %v (output so far %q)", err, out.String())
		}
		if len(b) == 0 {
			continue
		}
		if b[0] == frameOutput {
			out.Write(b[1:])
		}
		if b[0] == frameExit {
			break
		}
	}
	// The note comes first; then the spawn stand-in's echo of the site,
	// which runs only once the start has returned.
	got := out.String()
	if !strings.HasPrefix(got, "Starting your workspace") || !strings.HasSuffix(strings.TrimRight(got, "\r\n"), "\nworkspace") {
		t.Fatalf("pane output: %q", got)
	}
	if len(woke) != 1 || woke[0] != "own-key" {
		t.Fatalf("workspace starts: %q, want one with the viewer's own key", woke)
	}
	if shellBeforeStart {
		t.Fatal("the shell started before the workspace start returned")
	}
}

// TestWorkspaceStartEndsWithItsPage checks that a page closed while its
// workspace starts ends the start: the hijacked request's context lasts
// until the handler returns, so nothing else would.
func TestWorkspaceStartEndsWithItsPage(t *testing.T) {
	ended := make(chan struct{})
	s := &Routes{
		a:    &app.App{Log: slog.Default()},
		pool: remote.New(remote.Options{Getenv: os.Getenv, PwCLI: func() string { return "/bin/echo" }, GatewayBase: func() string { return "" }}),
		viewer: func(*http.Request) (*platform.Viewer, error) {
			return &platform.Viewer{AuthEnabled: true, User: &platform.User{ID: "u"}}, nil
		},
		key:        func(*platform.Viewer) (string, error) { return "own-key", nil },
		sameOrigin: func(*http.Request) bool { return true },
		wake: func(ctx context.Context, _ string) error {
			select {
			case <-ctx.Done():
				close(ended)
				return ctx.Err()
			case <-time.After(30 * time.Second):
				return nil
			}
		},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/terminal/socket", s.socket)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	ws, err := websocket.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/terminal/socket?kind=pw&site=workspace", "", srv.URL)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	_ = ws.SetReadDeadline(time.Now().Add(10 * time.Second))
	var b []byte
	if err := websocket.Message.Receive(ws, &b); err != nil || len(b) == 0 || b[0] != frameOutput {
		t.Fatalf("first frame %q, %v: want the start note", b, err)
	}
	_ = ws.Close()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the workspace start went on after its page closed")
	}
}

// TestWorkspaceStartsAheadOnlyWhereItIsPlus checks that the page's
// start-ahead asks for a start only where people sign in (there + is the
// viewer's workspace), at most once every few minutes, and never without
// the viewer's own key.
func TestWorkspaceStartsAheadOnlyWhereItIsPlus(t *testing.T) {
	var asked []string
	routes := func(signIn bool, key string) *Routes {
		return &Routes{
			a: &app.App{Log: slog.Default()},
			viewer: func(*http.Request) (*platform.Viewer, error) {
				if signIn {
					return &platform.Viewer{AuthEnabled: true, User: &platform.User{ID: "u"}}, nil
				}
				return &platform.Viewer{}, nil
			},
			key:        func(*platform.Viewer) (string, error) { return key, nil },
			sameOrigin: func(*http.Request) bool { return true },
			startAhead: func(k string) { asked = append(asked, k) },
		}
	}
	post := func(s *Routes) {
		if _, err := s.startWorkspace(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/terminal/workspace/start", nil)); err != nil {
			t.Fatal(err)
		}
	}
	post(routes(false, "cli-key"))
	if len(asked) != 0 {
		t.Fatalf("with sign-in off + is this computer, so nothing starts ahead: %q", asked)
	}
	post(routes(true, ""))
	if len(asked) != 0 {
		t.Fatalf("without the viewer's own key nothing starts: %q", asked)
	}
	on := routes(true, "own-key")
	post(on)
	post(on)
	if len(asked) != 1 || asked[0] != "own-key" {
		t.Fatalf("signed in, one start ahead with the viewer's key: %q", asked)
	}
}

// While the settings file is not read the terminal is off, whatever the
// pages say, with a sentence of its own.
func TestTerminalIsOffWhileTheSettingsAreNotRead(t *testing.T) {
	s := &Routes{
		a: &app.App{Log: slog.Default()},
		viewer: func(*http.Request) (*platform.Viewer, error) {
			return &platform.Viewer{AuthEnabled: true, User: &platform.User{ID: "u"}}, nil
		},
		key:      func(*platform.Viewer) (string, error) { return "k", nil },
		sections: func() []string { return []string{"chat", "terminal"} },
		closed:   func() bool { return true },
	}
	if s.on() {
		t.Error("on")
	}
	r := httptest.NewRequest(http.MethodGet, "/api/terminal/ready?kind=pw&site=cluster-a", nil)
	if _, err := s.ready(httptest.NewRecorder(), r); err == nil || !strings.Contains(err.Error(), "settings file") {
		t.Errorf("refusal: %v", err)
	}
}

// TestNoticeReachesOnlyAProgramInFront: a notice (mode 2031's report) is
// written to the PTY while a program the shell started is in front, and
// dropped while the shell itself is, as after a program that set the mode
// was killed: it would be typed at the prompt.
func TestNoticeReachesOnlyAProgramInFront(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("no /bin/sh")
	}
	t.Setenv("SHELL", "/bin/sh")
	s := &Routes{
		a:          &app.App{Log: slog.Default()},
		viewer:     func(*http.Request) (*platform.Viewer, error) { return &platform.Viewer{}, nil },
		key:        func(*platform.Viewer) (string, error) { return "", nil },
		sameOrigin: func(*http.Request) bool { return true },
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/terminal/socket", s.socket)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	ws, err := websocket.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/terminal/socket?kind=local", "", srv.URL)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer ws.Close()
	ws.PayloadType = websocket.BinaryFrame
	_ = ws.SetReadDeadline(time.Now().Add(20 * time.Second))
	send := func(kind byte, s string) {
		t.Helper()
		if _, err := ws.Write(append([]byte{kind}, s...)); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	var out bytes.Buffer
	until := func(mark string) {
		t.Helper()
		for !strings.Contains(out.String(), mark) {
			var b []byte
			if err := websocket.Message.Receive(ws, &b); err != nil {
				t.Fatalf("read: %v, waiting for %q in %q", err, mark, out.String())
			}
			if len(b) > 0 && b[0] == frameOutput {
				out.Write(b[1:])
			}
		}
	}
	// The shell in front: the notice is not typed.
	send(frameInput, "printf 'SHELL_%s\\n' ready\n")
	until("SHELL_ready")
	send(frameNotice, "printf 'NOTE_%s\\n' one\n")
	// cat in front: the notice reaches it, and it writes the line back.
	send(frameInput, "printf 'CAT_%s\\n' ready; cat\n")
	until("CAT_ready")
	time.Sleep(300 * time.Millisecond)
	send(frameNotice, "to the program\n")
	until("to the program")
	send(frameInput, "\x04")
	// The shell in front again.
	send(frameInput, "printf 'BACK_%s\\n' here\n")
	until("BACK_here")
	send(frameNotice, "printf 'NOTE_%s\\n' two\n")
	send(frameInput, "printf 'DONE_%s\\n' now\n")
	until("DONE_now")
	if seen := out.String(); strings.Contains(seen, "NOTE_") {
		t.Fatalf("a notice was typed at the shell's prompt: %q", seen)
	}
}
