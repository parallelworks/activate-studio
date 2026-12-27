package terminal

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// standInPiko is the Studio's piko service as a test has it: what its check
// says, and the pw it would run, with the environment it was given.
type standInPiko struct {
	check   error
	asked   []string
	environ []string
	run     pwcode.Terminal
}

func (p *standInPiko) TerminalCheck(id string) error {
	p.asked = append(p.asked, "check "+id)
	return p.check
}

func (p *standInPiko) Terminal(_ context.Context, id string, rest, environ []string) (pwcode.Terminal, error) {
	p.asked = append(p.asked, "open "+id)
	p.environ = environ
	return p.run, p.check
}

func pikoRoutes(p *standInPiko, signIn bool) *Routes {
	a := &app.App{Log: slog.Default()}
	return &Routes{
		a: a,
		viewer: func(*http.Request) (*platform.Viewer, error) {
			if signIn {
				return &platform.Viewer{AuthEnabled: true, User: &platform.User{ID: "u"}}, nil
			}
			return &platform.Viewer{}, nil
		},
		key:        func(*platform.Viewer) (string, error) { return "", nil },
		sameOrigin: func(*http.Request) bool { return true },
		piko:       func() pikoSide { return p },
		pikoOff:    func() string { return "" },
		os:         "linux",
	}
}

// askReady is ready's answer for query: its status and body.
func askReady(t *testing.T, s *Routes, query string) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/api/terminal/ready?"+query, nil)
	r.Host = "127.0.0.1:4100"
	w := httptest.NewRecorder()
	platform.Handler(slog.Default(), s.ready)(w, r)
	var body map[string]any
	json.Unmarshal(w.Body.Bytes(), &body)
	return w.Code, body
}

// The page sends a chat's session ID, or none for piko's list; never a
// command. An ID that is not one is refused.
func TestPikoTargetIsASessionID(t *testing.T) {
	for q, want := range map[string]string{
		"kind=piko":                   pwcode.ResumePick,
		"kind=piko&session=ses_abc12": "ses_abc12",
	} {
		got, err := parseTarget(mustQuery(q))
		if err != nil || got.piko != want || !got.local {
			t.Errorf("%s: %+v %v", q, got, err)
		}
	}
	for _, q := range []string{"kind=piko&session=a%3Bb", "kind=piko&session=..%2Fx", "kind=piko&session=" + strings.Repeat("a", 300)} {
		if _, err := parseTarget(mustQuery(q)); err == nil {
			t.Errorf("%s: taken", q)
		}
	}
}

// Ready says, for each refusal, whether it stands whatever the person does
// in the chat (no button then) and in what words; a chat on this computer
// piko answered in is ready, and nothing is started for the look.
func TestPikoReadySaysWhyAndWhetherItStands(t *testing.T) {
	const id = "ses_abc12"
	for name, c := range map[string]struct {
		signIn   bool
		os, off  string
		check    error
		at       string
		known    bool
		status   int
		standing bool
		said     string
	}{
		"ready":                     {status: 200},
		"ready, piko's install off": {off: platform.PikoOffAdministrator, status: 200},
		"sign-in on":                {signIn: true, status: 409, standing: true, said: "a Studio of one person"},
		"Windows":                   {os: "windows", status: 409, standing: true, said: "not on Windows yet"},
		"run as root":               {off: platform.PikoOffRoot, status: 409, standing: true, said: platform.PikoOffRoot},
		"not installed":             {check: &pwcode.TerminalError{Why: pwcode.NoPiko}, status: 409, said: "Press Install piko"},
		"not answered yet":          {check: &pwcode.TerminalError{Why: pwcode.NotKept(id)}, known: true, status: 409, said: "has not answered in this chat yet"},
		"not a chat of theirs":      {check: &pwcode.TerminalError{Why: pwcode.NotKept(id)}, status: 409, said: "no piko chat " + id},
		"on another computer":       {at: "cluster-a", known: true, status: 409, said: "runs on cluster-a, not on this computer"},
	} {
		t.Run(name, func(t *testing.T) {
			p := &standInPiko{check: c.check}
			s := pikoRoutes(p, c.signIn)
			s.a.Providers.PikoChatAt = func(_ *http.Request, got string) (string, bool) {
				if got != id {
					t.Errorf("asked where %s runs", got)
				}
				return c.at, c.known
			}
			if c.os != "" {
				s.os = c.os
			}
			s.pikoOff = func() string { return c.off }
			code, body := askReady(t, s, "kind=piko&session="+id)
			said, _ := body["error"].(string)
			if code != c.status || (code != 200 && body["standing"] != c.standing) || !strings.Contains(said, c.said) {
				t.Fatalf("%d %v", code, body)
			}
			if slices.ContainsFunc(p.asked, func(a string) bool { return strings.HasPrefix(a, "open") }) {
				t.Fatalf("ready opened piko: %v", p.asked)
			}
		})
	}
	// The terminal switched off stands too.
	s := pikoRoutes(&standInPiko{}, false)
	s.sections = func() []string { return []string{"search"} }
	if code, body := askReady(t, s, "kind=piko&session="+id); code != 403 || body["standing"] != true {
		t.Fatalf("off: %d %v", code, body)
	}
}

// piko opens over the terminal's socket as the program the service gives,
// started with the environment a shell here has: none of the deployment's
// secrets.
func TestPikoOpensInTheTerminal(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("no /bin/sh")
	}
	t.Setenv("PW_API_KEY", "pwt_deployment.secret")
	t.Setenv("STUDIO_TEST_PLAIN", "kept")
	p := &standInPiko{run: pwcode.Terminal{Daemon: "account", PW: "/bin/sh",
		Args: []string{"-c", `printf 'piko on %s %s\n' "$1" "${PW_API_KEY:-none}"`, "sh", "ses_abc12"}, Env: []string{"PATH=/usr/bin:/bin"}}}
	s := pikoRoutes(p, false)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/terminal/socket", s.socket)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	ws, err := websocket.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/terminal/socket?kind=piko&session=ses_abc12", "", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	_ = ws.SetReadDeadline(time.Now().Add(20 * time.Second))
	var out bytes.Buffer
	for done := false; !done; {
		var b []byte
		if err := websocket.Message.Receive(ws, &b); err != nil {
			t.Fatalf("read: %v (%q)", err, out.String())
		}
		switch b[0] {
		case frameOutput:
			out.Write(b[1:])
		case frameExit:
			done = true
		}
	}
	if !strings.Contains(out.String(), "piko on ses_abc12 none") {
		t.Fatalf("output %q", out.String())
	}
	if !slices.Equal(p.asked, []string{"check ses_abc12", "open ses_abc12"}) {
		t.Fatalf("asked %v", p.asked)
	}
	env := strings.Join(p.environ, "\n")
	if strings.Contains(env, "pwt_deployment") || !strings.Contains(env, "STUDIO_TEST_PLAIN=kept") {
		t.Fatalf("piko was given the deployment's secrets, or not the shell's environment")
	}
}

// piko's list of chats, from the + arrow's menu: no session, the list word.
func TestPikoListOpensWithNoSession(t *testing.T) {
	p := &standInPiko{}
	if code, _ := askReady(t, pikoRoutes(p, false), "kind=piko"); code != 200 || !slices.Equal(p.asked, []string{"check " + pwcode.ResumePick}) {
		t.Fatalf("%d %v", code, p.asked)
	}
}

// The + arrow's list offers piko only where it opens: the list of
// libraries says so, from the same rules, since the page does not know the
// system it runs on.
func TestPikoOfferedWhereItOpens(t *testing.T) {
	for name, c := range map[string]struct {
		signIn  bool
		os, off string
		want    bool
	}{
		"a Studio of one":    {want: true},
		"piko's install off": {off: platform.PikoOffAdministrator, want: true},
		"sign-in on":         {signIn: true},
		"Windows":            {os: "windows"},
		"run as root":        {off: platform.PikoOffRoot},
	} {
		t.Run(name, func(t *testing.T) {
			s := pikoRoutes(&standInPiko{}, c.signIn)
			s.roots = func(*http.Request) ([]kb.LibraryRoot, error) { return nil, nil }
			if c.os != "" {
				s.os = c.os
			}
			s.pikoOff = func() string { return c.off }
			v, err := s.libraries(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/terminal/libraries", nil))
			if err != nil {
				t.Fatal(err)
			}
			b, _ := json.Marshal(v)
			var got struct{ Piko *bool }
			json.Unmarshal(b, &got)
			if got.Piko == nil || *got.Piko != c.want {
				t.Fatalf("libraries %s, want piko %v", b, c.want)
			}
		})
	}
}
