//go:build !windows

package chat

import (
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// rowOf is the listed session id of /api/code/sessions.
func rowOf(t *testing.T, base, id string) map[string]any {
	t.Helper()
	list := get(t, base+"/api/code/sessions")
	rows, _ := list["sessions"].([]any)
	for _, r := range rows {
		if o, _ := r.(map[string]any); o["id"] == id {
			return o
		}
	}
	t.Fatalf("session %s is not listed: %v", id, list["sessions"])
	return nil
}

// pwOffPath is a pw in a folder no new terminal has on its PATH.
func pwOffPath(t *testing.T) string {
	pw := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(pw, []byte("#!/bin/sh\necho 'pw version v8.6.0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return pw
}

// A session of the Studio's pw on this computer is listed with the command
// that opens it in a terminal here, naming pw by its full path when it is
// in a folder a new terminal does not look in.
func TestThisComputersSessionIsListedWithItsResumeCommand(t *testing.T) {
	pw := pwOffPath(t)
	f := &fakePW{routes: map[string]http.HandlerFunc{"GET /v1/sessions": func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"id":"s9","autoName":"Broken build"}]`))
	}}}
	m, base := pwModule(t, f, map[string]string{"PW_CLI": pw})
	m.pf.FindCLI()
	title := "Why does the build fail?"
	m.Conv.CreateWith(&title, "", []conversations.Message{{ID: "u1", Role: "user", Content: &title}},
		&conversations.PWCodeLink{Site: "local", Session: "s9", CreatedAt: m.Conv.Now()})
	got, _ := rowOf(t, base, "s9")["resumeCommand"].(string)
	if want := pw + " code --resume s9"; got != want {
		t.Errorf("resume command %q, want %q", got, want)
	}
}

// A chat on an endpoint is listed with the command that reaches the
// endpoint daemon: its state folder and its empty sign-in folder, with no
// --context, as that daemon runs.
func TestAnEndpointChatIsListedWithTheEndpointDaemonsResumeCommand(t *testing.T) {
	f := &fakePW{script: helloTurn}
	e := &fakePW{script: helloTurn, model: "inference-server/lab/coder", routes: map[string]http.HandlerFunc{
		"GET /v1/sessions": serveAs("application/json", `[{"id":"s1","status":"idle"}]`)}}
	m, base, _, _ := endpointOnlyBed(t, f, e, "", true)
	pw := pwOffPath(t)
	m.pf.ChooseCLI(pw)
	m.pf.FindCLI()
	c := m.Conv.Create(nil, "")
	post(t, base, hello(c.ID, map[string]any{"newChatEngine": "pwcode"}))
	l := m.Conv.Get(c.ID).PWCode
	if l == nil || l.Endpoint != "lab" || l.Session != "s1" {
		t.Fatalf("link %+v", l)
	}
	got, _ := rowOf(t, base, l.Session)["resumeCommand"].(string)
	want := shellWord(pw) + " code --resume " + shellWord(l.Session)
	if !strings.HasPrefix(got, "XDG_STATE_HOME=") || !strings.Contains(got, " PW_CREDENTIALS_DIR=") || !strings.HasSuffix(got, " "+want) {
		t.Errorf("resume command %q, want the endpoint daemon's folders and then %q", got, want)
	}
	if strings.Contains(got, "--context") {
		t.Errorf("the endpoint daemon runs with no context: %q", got)
	}
}

// pw is named bare where every new terminal finds it, and by its path
// elsewhere: a pw chosen in Settings, or set by PW_CLI, always by its
// path, as a terminal may find another pw first.
func TestPWIsNamedByItsPathWhereANewTerminalDoesNotLook(t *testing.T) {
	for _, c := range []struct{ cli, source, want string }{
		{"", platform.SourceNone, "pw"},
		{"/usr/local/bin/pw", platform.SourcePath, "pw"},
		{"/usr/bin/pw", platform.SourcePath, "pw"},
		{"/usr/local/bin/pw", platform.SourceCommon, "/usr/local/bin/pw"},
		{"/usr/local/bin/pw", platform.SourceChosen, "/usr/local/bin/pw"},
		{"/usr/bin/pw", platform.SourceEnv, "/usr/bin/pw"},
		{"/home/me/.local/bin/pw", platform.SourcePath, "/home/me/.local/bin/pw"},
		{"/opt/my tools/pw", platform.SourceChosen, "'/opt/my tools/pw'"},
		{"/usr/local/bin/pw-8.6", platform.SourcePath, "/usr/local/bin/pw-8.6"},
	} {
		if got := pwWord(c.cli, c.source); got != c.want {
			t.Errorf("pwWord(%q, %s) = %q, want %q", c.cli, c.source, got, c.want)
		}
	}
}

// Settings, piko names the folder chats on the endpoint are kept in, and
// only where the viewer has one.
func TestTheFolderOfChatsOnTheEndpointIsNamedWhereThereAreSome(t *testing.T) {
	f := &fakePW{script: helloTurn}
	e := &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base, _, _ := endpointOnlyBed(t, f, e, "", true)
	if out := get(t, base+"/api/chat/pwcode/kept"); len(out) != 0 {
		t.Errorf("no chat on the endpoint: %v", out)
	}
	c := m.Conv.Create(nil, "")
	post(t, base, hello(c.ID, map[string]any{"newChatEngine": "pwcode"}))
	if l := m.Conv.Get(c.ID).PWCode; l == nil || l.Endpoint != "lab" {
		t.Fatalf("link %+v", l)
	}
	folder, _ := get(t, base+"/api/chat/pwcode/kept")["folder"].(string)
	if !strings.HasSuffix(folder, "/pw/code-sessions") || !filepath.IsAbs(folder) {
		t.Errorf("folder %q, want the endpoint daemon's sessions folder", folder)
	}
}

// The folder chats on the endpoint are kept in is the endpoint daemon's,
// the one its command names, read without starting anything: with its
// daemon not answering and pw logging each run, asking for the folder runs
// no pw, asks no daemon, and makes no file or folder.
func TestTheFolderOfChatsOnTheEndpointIsReadWithoutStartingAnything(t *testing.T) {
	bin := t.TempDir()
	log := filepath.Join(bin, "calls")
	os.WriteFile(filepath.Join(bin, "pw"), []byte("#!/bin/sh\necho \"$*\" >> "+log+"\n[ \"$1\" = --version ] && echo 'pw version v8.6.0'\nexit 0\n"), 0o755)
	t.Setenv("PW_CLI", filepath.Join(bin, "pw"))
	f := &fakePW{script: helloTurn}
	e := &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base, _, _ := endpointOnlyBed(t, f, e, "", true)
	c := m.Conv.Create(nil, "")
	post(t, base, hello(c.ID, map[string]any{"newChatEngine": "pwcode"}))
	l := m.Conv.Get(c.ID).PWCode
	if l == nil || l.Endpoint != "lab" {
		t.Fatalf("link %+v", l)
	}
	settle(m)
	state := pwSites().Daemon.EndpointStateFolder()
	if cmd := pwSites().Daemon.Command(l.Session, ""); state == "" || !strings.HasPrefix(cmd, "XDG_STATE_HOME="+shellWord(state)+" ") {
		t.Fatalf("the folder %q is not the one the command names: %q", state, cmd)
	}
	// From here its daemon does not answer.
	thaw := freeze(t, e, "")
	defer thaw()
	took := func(p *fakePW) int {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.calls
	}
	paths := func() []string {
		var out []string
		for _, root := range []string{m.A.Cfg.IndexBase, os.Getenv("HOME")} {
			filepath.WalkDir(root, func(p string, _ fs.DirEntry, err error) error {
				if err == nil {
					out = append(out, p)
				}
				return nil
			})
		}
		return out
	}
	ranBefore, _ := os.ReadFile(log)
	asked, askedAccount, before := took(e), took(f), paths()
	folder, _ := get(t, base+"/api/chat/pwcode/kept")["folder"].(string)
	if want := filepath.Join(state, "pw", "code-sessions"); folder != want {
		t.Errorf("folder %q, want %q", folder, want)
	}
	if ran, _ := os.ReadFile(log); string(ran) != string(ranBefore) {
		t.Errorf("pw was run: %q", strings.TrimPrefix(string(ran), string(ranBefore)))
	}
	if took(e) != asked || took(f) != askedAccount {
		t.Errorf("a daemon was asked: endpoint %d, account %d", took(e)-asked, took(f)-askedAccount)
	}
	if after := paths(); strings.Join(after, "\n") != strings.Join(before, "\n") {
		t.Errorf("files changed:\nbefore %q\nafter  %q", before, after)
	}
}

// A session on this computer of a Studio its launcher started is listed
// with the launcher's command too (openCommand); a Studio started some
// other way, as from a workflow, has none, and neither has a Studio people
// sign in to, which the launcher's piko refuses.
func TestThisComputersSessionIsListedWithTheLaunchersCommand(t *testing.T) {
	launcher := filepath.Join(t.TempDir(), "current", "bin", "activate-studio")
	if err := os.MkdirAll(filepath.Dir(launcher), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(launcher, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		env    map[string]string
		signIn bool
		want   string
	}{
		{"launcher", map[string]string{"STUDIO_LAUNCHER": launcher}, false, launcher + " piko -r s9"},
		{"no launcher", map[string]string{}, false, ""},
		{"sign-in", map[string]string{"STUDIO_LAUNCHER": launcher}, true, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fakePW{routes: map[string]http.HandlerFunc{"GET /v1/sessions": func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`[{"id":"s9","autoName":"Broken build"}]`))
			}}}
			c.env["PW_CLI"] = pwOffPath(t)
			m, base := pwModule(t, f, c.env)
			m.pf.FindCLI()
			if c.signIn {
				m.A.Cfg.Auth.JWKSURL = "https://id.platform.example/jwks"
			}
			title := "Why does the build fail?"
			m.Conv.CreateWith(&title, "", []conversations.Message{{ID: "u1", Role: "user", Content: &title}},
				&conversations.PWCodeLink{Site: "local", Session: "s9", CreatedAt: m.Conv.Now()})
			if c.signIn {
				// With sign-in the sessions of this computer are not
				// offered at all; none listed has the launcher's command.
				list := get(t, base+"/api/code/sessions")
				rows, _ := list["sessions"].([]any)
				for _, r := range rows {
					if o, _ := r.(map[string]any); o["openCommand"] != nil {
						t.Errorf("listed with the launcher's command: %v", o)
					}
				}
				return
			}
			row := rowOf(t, base, "s9")
			got, _ := row["openCommand"].(string)
			if got != c.want {
				t.Errorf("open command %q, want %q", got, c.want)
			}
			if r, _ := row["resumeCommand"].(string); r == "" {
				t.Error("the resume command is still listed beside it")
			}
		})
	}
}

// The launcher is named bare where a folder every new terminal has holds an
// activate-studio that is the same file (a package's /usr/bin link), and by
// its path elsewhere (the Mac app's command, a tarball's own folder).
func TestTheLauncherIsNamedBareOnlyWhereEveryTerminalFindsIt(t *testing.T) {
	root := t.TempDir()
	opt := filepath.Join(root, "opt", "activate-studio", "bin", "activate-studio")
	usrBin := filepath.Join(root, "usr", "bin")
	for _, d := range []string{filepath.Dir(opt), usrBin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(opt, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(opt, filepath.Join(usrBin, "activate-studio")); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(root, "home", "me", ".local", "share", "activate-studio", "current", "bin", "activate-studio")
	saved := pathEveryTerminalHas
	pathEveryTerminalHas = map[string]bool{usrBin: true}
	t.Cleanup(func() { pathEveryTerminalHas = saved })
	for launcher, want := range map[string]string{
		filepath.Join(usrBin, "activate-studio"): "activate-studio",
		opt:                                      "activate-studio",
		other:                                    other,
		"/Users/me/Applications/ACTIVATE Studio.app/Contents/MacOS/ACTIVATE Studio": "'/Users/me/Applications/ACTIVATE Studio.app/Contents/MacOS/ACTIVATE Studio'",
	} {
		if got := launcherWord(launcher); got != want {
			t.Errorf("launcherWord(%q) = %q, want %q", launcher, got, want)
		}
	}
}
