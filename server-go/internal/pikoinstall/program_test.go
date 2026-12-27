package pikoinstall

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// placesStandIn is platform's search over a PATH of one folder and a
// chosen location, as FindCLI does it.
type placesStandIn struct{ path, chosen string }

func (s *placesStandIn) UsualCLI() (string, string) {
	if s.path != "" {
		return s.path, platform.SourcePath
	}
	return "", platform.SourceNone
}
func (s *placesStandIn) FindCLI() (string, string) {
	if s.chosen != "" && fileExists(s.chosen) {
		return s.chosen, platform.SourceChosen
	}
	return s.UsualCLI()
}
func (s *placesStandIn) FoundCLIs() []platform.FoundCLI {
	var out []platform.FoundCLI
	if s.chosen != "" && fileExists(s.chosen) {
		out = append(out, platform.FoundCLI{Path: s.chosen, Where: []string{platform.SourceChosen}})
	}
	if s.path != "" {
		out = append(out, platform.FoundCLI{Path: s.path, Where: []string{platform.SourcePath}})
	}
	return out
}
func (s *placesStandIn) ChosenCLI() string { return s.chosen }
func (s *placesStandIn) ChosenCLIGone() string {
	if s.chosen != "" && !fileExists(s.chosen) {
		return s.chosen
	}
	return ""
}
func (s *placesStandIn) ChooseCLI(p string) (string, string, error) {
	s.chosen = p
	a, b := s.FindCLI()
	return a, b, nil
}

// standPW writes a stand-in pw at dir/name that prints said for
// --version, carrying piko (none where "").
func pwStandIn(t *testing.T, dir, name, said, piko string) string {
	t.Helper()
	os.MkdirAll(dir, 0o755)
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n[ \"$1\" = --version ] && echo '"+said+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if piko != "" {
		pikoStandIns[p] = piko
	}
	return p
}

var pikoStandIns = map[string]string{}

func programModule(t *testing.T, env map[string]string) (*Module, *placesStandIn, *http.ServeMux) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("stand-in programs are shell scripts")
	}
	was, wasBuilt := pikoIn, builtFor
	t.Cleanup(func() { pikoIn, builtFor = was, wasBuilt })
	pikoIn = func(p string) (string, bool) { v, ok := pikoStandIns[p]; return v, ok }
	builtFor = func(p string) string {
		if strings.Contains(p, "other-arch") {
			return "plan9/mips"
		}
		return ""
	}
	if env == nil {
		env = map[string]string{}
	}
	m := testModule(t, env)
	pl := &placesStandIn{}
	m.CLIs = pl
	m.Daemons = func() []Daemon { return nil }
	mux := http.NewServeMux()
	m.Routes(mux)
	return m, pl, mux
}

func ask(t *testing.T, mux *http.ServeMux, method, path, body string) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// Two pw programs of different versions: the one on the PATH is used and
// is the usual one; a development build, not named pw, is checked, chosen,
// listed as in use, and going back gives the usual one again.
func TestChoosingWhichPWIsRun(t *testing.T) {
	_, pl, mux := programModule(t, nil)
	dir := t.TempDir()
	pl.path = pwStandIn(t, filepath.Join(dir, "bin"), "pw", "pw version v8.6.0", "v0.17.0")
	dev := pwStandIn(t, filepath.Join(dir, "src", "core"), "pw-dev", "pw version v8.7.0-dev.3", "v0.0.0-20261226-abcdef")

	_, got := ask(t, mux, "GET", "/api/piko/program", "")
	in := got["inUse"].(map[string]any)
	if got["canChange"] != true || got["source"] != "path" || in["path"] != pl.path || in["version"] != "v8.6.0" || in["pikoVersion"] != "v0.17.0" || in["dev"] != nil {
		t.Fatalf("%v", got)
	}
	st, c := ask(t, mux, "POST", "/api/piko/program/check", `{"path":"`+dev+`"}`)
	if st != 200 || c["why"] != nil || c["version"] != "v8.7.0-dev.3" || c["dev"] != true {
		t.Fatalf("%d %v", st, c)
	}
	st, got = ask(t, mux, "PUT", "/api/piko/program", `{"path":" `+dev+` "}`)
	if st != 200 || got["source"] != "chosen" || got["inUse"].(map[string]any)["path"] != dev || pl.chosen != dev {
		t.Fatalf("%d %v", st, got)
	}
	// The usual one is still the one on the PATH, and says so.
	if u := got["usual"].(map[string]any); u["path"] != pl.path || u["version"] != "v8.6.0" || u["inUse"] != nil {
		t.Fatalf("usual: %v", u)
	}
	_, got = ask(t, mux, "GET", "/api/piko/program?all=1", "")
	found := got["found"].([]any)
	if len(found) != 2 || found[0].(map[string]any)["path"] != dev || found[0].(map[string]any)["inUse"] != true || found[1].(map[string]any)["inUse"] != nil {
		t.Fatalf("found: %v", found)
	}
	if st, got = ask(t, mux, "PUT", "/api/piko/program", `{"path":null}`); st != 200 || got["source"] != "path" || pl.chosen != "" {
		t.Fatalf("back: %d %v", st, got)
	}
}

// What fails is said in one sentence, and the choice made before stays.
func TestAProgramIsCheckedBeforeItIsKept(t *testing.T) {
	_, pl, mux := programModule(t, nil)
	dir := t.TempDir()
	pl.path = pwStandIn(t, filepath.Join(dir, "bin"), "pw", "pw version v8.6.0", "v0.17.0")
	kept := pwStandIn(t, filepath.Join(dir, "rel"), "pw", "pw version v8.5.0", "v0.13.0")
	if st, _ := ask(t, mux, "PUT", "/api/piko/program", `{"path":"`+kept+`"}`); st != 200 {
		t.Fatal(st)
	}
	hello := pwStandIn(t, dir, "hello", "hello", "")
	old := pwStandIn(t, dir, "pw-old", "pw version v8.2.0", "v0.8.0")
	bare := pwStandIn(t, dir, "pw-bare", "pw version v8.6.0", "")
	arch := pwStandIn(t, dir, "pw-other-arch", "pw version v8.6.0", "v0.17.0")
	noRun := filepath.Join(dir, "not-a-program")
	os.WriteFile(noRun, []byte("x"), 0o644)
	for path, want := range map[string]string{
		"bin/pw":                 "The location has to be a full path, such as /Users/me/bin/pw.",
		filepath.Join(dir, "no"): "There is nothing at " + filepath.Join(dir, "no") + ".",
		dir:                      dir + " is a folder, not a program.",
		hello:                    hello + " does not answer --version as pw does.",
		noRun:                    noRun + " is not marked as a program this computer may run.",
		old:                      old + " carries piko 0.8.0; this Studio works with piko 0.9.0 or newer (pw v8.3.0).",
		bare:                     bare + " carries no piko, so piko cannot run from it.",
		arch:                     arch + " is built for plan9/mips, not for this computer (" + runtime.GOOS + "/" + runtime.GOARCH + ").",
	} {
		if _, c := ask(t, mux, "POST", "/api/piko/program/check", `{"path":"`+path+`"}`); c["why"] != want {
			t.Errorf("check %s: %v", path, c["why"])
		}
		if st, c := ask(t, mux, "PUT", "/api/piko/program", `{"path":"`+path+`"}`); st != 422 || c["error"] != want {
			t.Errorf("put %s: %d %v", path, st, c)
		}
		if pl.chosen != kept {
			t.Fatalf("after %s the choice is %q", path, pl.chosen)
		}
	}
}

// A chosen file that is gone is said, where the Studio goes on with
// another.
func TestAChosenPWThatIsGoneIsSaid(t *testing.T) {
	_, pl, mux := programModule(t, nil)
	dir := t.TempDir()
	pl.path = pwStandIn(t, filepath.Join(dir, "bin"), "pw", "pw version v8.6.0", "v0.17.0")
	pl.chosen = filepath.Join(dir, "gone", "pw-dev")
	_, got := ask(t, mux, "GET", "/api/piko/program", "")
	if got["chosenGone"] != pl.chosen || got["source"] != "path" {
		t.Fatalf("%v", got)
	}
}

// PW_CLI names the program: the row says so, and nothing changes it here;
// nor on a Studio people sign in to.
func TestPWCLIIsChangedWhereTheStudioStarts(t *testing.T) {
	m, pl, mux := programModule(t, map[string]string{"PW_CLI": "/opt/pw/pw"})
	pl.path = pwStandIn(t, t.TempDir(), "pw", "pw version v8.6.0", "v0.17.0")
	_, got := ask(t, mux, "GET", "/api/piko/program", "")
	if got["canChange"] != false || got["env"] != "/opt/pw/pw" {
		t.Fatalf("%v", got)
	}
	st, c := ask(t, mux, "PUT", "/api/piko/program", `{"path":"`+pl.path+`"}`)
	if st != 409 || c["error"] != "PW_CLI names the pw this Studio runs (/opt/pw/pw); it is changed where the Studio is started." {
		t.Fatalf("%d %v", st, c)
	}
	if st, _ := ask(t, mux, "POST", "/api/piko/program/check", `{"path":"`+pl.path+`"}`); st != 409 {
		t.Fatal(st)
	}
	_ = m
}

// Each piko running says which program it runs, and one that runs
// another than the one in use is marked.
func TestEachRunningPikoSaysItsProgram(t *testing.T) {
	m, pl, mux := programModule(t, nil)
	dir := t.TempDir()
	pl.path = pwStandIn(t, filepath.Join(dir, "bin"), "pw", "pw version v8.6.0", "v0.17.0")
	dev := pwStandIn(t, filepath.Join(dir, "src"), "pw-dev", "pw version v8.7.0-dev.3", "(devel)")
	pl.chosen = dev
	was := exeOf
	t.Cleanup(func() { exeOf = was })
	exeOf = func(pid int) string {
		if pid == 11 {
			return pl.path
		}
		return dev
	}
	at := func(name string, pid int, v string) Daemon {
		return Daemon{Name: name, State: func(context.Context) *DaemonState { return &DaemonState{PID: pid, Version: v} }}
	}
	m.Daemons = func() []Daemon {
		return []Daemon{at("piko", 11, "v8.6.0"), at("the Studio's own piko", 12, "v8.7.0-dev.3"),
			{Name: "the endpoints' piko", State: func(context.Context) *DaemonState { return nil }}}
	}
	_, got := ask(t, mux, "GET", "/api/piko/program", "")
	run := got["running"].([]any)
	if len(run) != 2 {
		t.Fatalf("%v", run)
	}
	a, o := run[0].(map[string]any), run[1].(map[string]any)
	if a["shared"] != true || a["differs"] != true || a["path"] != pl.path || o["differs"] != nil || o["path"] != dev {
		t.Fatalf("%v", run)
	}
	if got["inUse"].(map[string]any)["dev"] != true || got["inUse"].(map[string]any)["pikoVersion"] != nil {
		t.Fatalf("a piko built from a working copy: %v", got["inUse"])
	}
}

// pikoStandIn is a daemon whose program, turns and restarts the test
// sets and counts; it starts again from whatever program is in use.
type pikoStandIn struct {
	mu       sync.Mutex
	name     string
	pid      int
	exe      string
	turns    int
	busy     bool
	restarts int
	from     func() string
}

func (p *pikoStandIn) daemon() Daemon {
	return Daemon{
		Name: p.name,
		State: func(context.Context) *DaemonState {
			p.mu.Lock()
			defer p.mu.Unlock()
			return &DaemonState{PID: p.pid}
		},
		Turns: func(context.Context) (int, error) { p.mu.Lock(); defer p.mu.Unlock(); return p.turns, nil },
		Busy:  func(context.Context) bool { p.mu.Lock(); defer p.mu.Unlock(); return p.busy },
		Stop:  func(context.Context) error { return nil },
		Start: func(context.Context) error {
			p.mu.Lock()
			defer p.mu.Unlock()
			p.restarts++
			p.pid += 100
			p.exe = p.from()
			return nil
		},
	}
}

func (p *pikoStandIn) said() (string, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.exe, p.restarts
}
func (p *pikoStandIn) setTurns(n int) { p.mu.Lock(); p.turns = n; p.mu.Unlock() }
func (p *pikoStandIn) setBusy(b bool) { p.mu.Lock(); p.busy = b; p.mu.Unlock() }

// After a change, the Studio's own piko starts again on the new program
// once nothing has run in it for a while, and not during a turn; the
// account's piko, shared with the person's terminal, stays on the old one
// and is said to, until Start it again, which also waits for it to be idle.
func TestRunningPikosMoveOnceIdle(t *testing.T) {
	m, pl, mux := programModule(t, nil)
	dir := t.TempDir()
	pl.path = pwStandIn(t, filepath.Join(dir, "bin"), "pw", "pw version v8.6.0", "v0.17.0")
	older := pwStandIn(t, filepath.Join(dir, "old"), "pw", "pw version v8.5.0", "v0.13.0")
	wasIdle, wasEvery := moveIdle, waitEvery
	t.Cleanup(func() { moveIdle, waitEvery = wasIdle, wasEvery })
	moveIdle, waitEvery = 50*time.Millisecond, 50*time.Millisecond
	inUse := func() string { p, _ := pl.FindCLI(); return p }
	acct := &pikoStandIn{name: "piko", pid: 11, exe: pl.path, from: inUse}
	own := &pikoStandIn{name: "the Studio's own piko", pid: 12, exe: pl.path, turns: 1, from: inUse}
	wasExe := exeOf
	t.Cleanup(func() { exeOf = wasExe })
	exeOf = func(pid int) string {
		for _, p := range []*pikoStandIn{acct, own} {
			p.mu.Lock()
			hit := p.pid == pid
			p.mu.Unlock()
			if hit {
				e, _ := p.said()
				return e
			}
		}
		return ""
	}
	m.Daemons = func() []Daemon { return []Daemon{acct.daemon(), own.daemon()} }

	if code, got := ask(t, mux, "PUT", "/api/piko/program", `{"path":"`+older+`"}`); code != 200 {
		t.Fatalf("%d %v", code, got)
	}
	// A turn runs in the Studio's own piko: it waits.
	time.Sleep(300 * time.Millisecond)
	if _, n := own.said(); n != 0 {
		t.Fatal("started again during a turn")
	}
	_, got := ask(t, mux, "GET", "/api/piko/program", "")
	run := got["running"].([]any)
	if o := run[1].(map[string]any); o["moving"] != true || o["turns"] != float64(1) || o["differs"] != true {
		t.Fatalf("the wait is not said: %v", o)
	}
	// The turn ends, but piko still counts it busy (a command left running
	// in the background, say): it waits on.
	own.setBusy(true)
	own.setTurns(0)
	time.Sleep(300 * time.Millisecond)
	if _, n := own.said(); n != 0 {
		t.Fatal("started again while piko said it was busy")
	}
	own.setBusy(false)
	waitFor(t, func() bool { e, n := own.said(); return n == 1 && e == older })
	// The account's piko is not moved without the person.
	if e, n := acct.said(); n != 0 || e != pl.path {
		t.Fatalf("the shared piko was started again: %s %d", e, n)
	}
	_, got = ask(t, mux, "GET", "/api/piko/program", "")
	run = got["running"].([]any)
	if a, o := run[0].(map[string]any), run[1].(map[string]any); a["differs"] != true || a["path"] != pl.path || o["differs"] != nil || o["moving"] != nil {
		t.Fatalf("%v", run)
	}
	// Start it again.
	if code, got := ask(t, mux, "POST", "/api/piko/program/restart", `{"name":"piko"}`); code != 200 {
		t.Fatalf("%d %v", code, got)
	}
	waitFor(t, func() bool { e, n := acct.said(); return n == 1 && e == older })
	if code, _ := ask(t, mux, "POST", "/api/piko/program/restart", `{"name":"no such piko"}`); code != 404 {
		t.Fatalf("a piko not running: %d", code)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("not within 5 s")
}

// A program of another name, as a development build often is, is not what
// a terminal's pw or piko runs whatever folder is on its PATH: Settings
// gives no line to add for it. One called pw still has its line.
func TestNoPathLineForAProgramOfAnotherName(t *testing.T) {
	m, _, mux := programModule(t, nil)
	dir := t.TempDir()
	dev := pwStandIn(t, filepath.Join(dir, "src"), "pw-dev", "pw version v8.7.0-dev.3", "(devel)")
	m.FindPW = func() string { return dev }
	if _, got := ask(t, mux, "GET", "/api/piko/offer", ""); got["path"] != nil {
		t.Fatalf("a line for %s: %v", dev, got["path"])
	}
	rel := pwStandIn(t, filepath.Join(dir, "bin"), "pw", "pw version v8.6.0", "v0.17.0")
	m.FindPW = func() string { return rel }
	if _, got := ask(t, mux, "GET", "/api/piko/offer", ""); got["path"] == nil {
		t.Fatal("no line for a program called pw")
	}
}

// A pw slow to answer once (a first run under the system's own scan, a
// network folder) is refused that time, and checked again the next: only
// a pass is kept.
func TestARefusalIsCheckedAgain(t *testing.T) {
	m, _, _ := programModule(t, nil)
	dir := t.TempDir()
	slow := filepath.Join(dir, "src", "pw-slow")
	os.MkdirAll(filepath.Dir(slow), 0o755)
	once := filepath.Join(dir, "answered-once")
	script := "#!/bin/sh\n[ -e " + once + " ] && echo 'pw version v8.5.0' && exit 0\ntouch " + once + "\nexit 1\n"
	if err := os.WriteFile(slow, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	pikoStandIns[slow] = "v0.13.0"
	if p := m.checked(slow); p.Why == "" {
		t.Fatalf("the first run passed: %+v", p)
	}
	if p := m.checked(slow); p.Why != "" || p.Version != "v8.5.0" {
		t.Fatalf("the refusal was kept: %+v", p)
	}
	// A pass is kept: the file is not run again while it stays as it was.
	os.Remove(once)
	if p := m.checked(slow); p.Why != "" {
		t.Fatalf("a pass was not kept: %+v", p)
	}
}
