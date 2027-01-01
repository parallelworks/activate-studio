package index

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
)

// boot is the Studio started on the main folder kb, with all a start does
// before its first sync, done by the time it returns.
func (f *fixture) boot(kb string) *fixture {
	f.t.Helper()
	env := map[string]string{"KB_ROOT": kb, "INDEX_BASE": f.base, "GUFI_BIN": gufiBin, "STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0"}
	for k, v := range testEnv {
		env[k] = v
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		f.t.Fatal(err)
	}
	cfg.Auth.JWKSURL = signIn
	n := &fixture{t: f.t, kb: kb, base: f.base, a: app.New(cfg, slog.New(slog.DiscardHandler), nil, nil), mux: http.NewServeMux()}
	Register(n.mux, n.a)
	n.ix = Of(n.a)
	n.ix.atStart(context.Background())
	n.ix.openAtStart(context.Background())
	return n
}

// switches are what an administrator, or a stop, does between starts.
// "choice damaged", "choice lost", "sync state damaged" and "place opened"
// are what the disk can do between starts.
var switches = []string{"on", "off", "folder changed", "folder back", "killed turning on", "killed turning off", "choice damaged", "choice lost", "sync state damaged", "place opened"}

// Each pair of switches, from a Studio with it off and one with it on,
// each switch followed by a start and the last by two: after every start,
// no tree others can open holds a private file's text while the state is
// not off; off never comes from something that could not be read; and the
// page has a way back to a working Studio.
func TestEachPairOfSwitches(t *testing.T) {
	apart(t)
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	for _, from := range []bool{false, true} {
		for _, a := range switches {
			for _, b := range switches {
				name := map[bool]string{false: "from off", true: "from on"}[from] + ", " + a + ", then " + b
				t.Run(name, func(t *testing.T) {
					f := stepsFixture(t, from)
					other := filepath.Join(filepath.Dir(f.kb), "other")
					write(t, filepath.Join(other, "o.md"), "qzjvother\n")
					cur := f.boot(f.kb)
					safe(t, cur, "at first")
					for i, s := range []string{a, b} {
						kb := cur.kb
						switch s {
						case "on", "off":
							cur.try(s == "on")
						case "folder changed":
							kb = other
						case "folder back":
							kb = f.kb
						case "killed turning on", "killed turning off":
							cur.killedAt("saved", s == "killed turning on")
						case "choice damaged":
							os.WriteFile(filepath.Join(cur.base, "index-access.json"), []byte("{"), 0o600)
						case "choice lost":
							os.Remove(filepath.Join(cur.base, "index-access.json"))
						case "sync state damaged":
							os.WriteFile(filepath.Join(cur.base, "sweep-state-ctime.json"), nil, 0o644)
						case "place opened":
							os.MkdirAll(cur.place(), 0o755)
							os.Chmod(cur.place(), 0o777)
						}
						// A build the start began (built again whole) is
						// done before what it left is looked at.
						cur = cur.boot(kb).settled()
						safe(t, cur, s+", started")
						if i == 1 {
							cur.ix.Sweep(context.Background(), func(string) {})
							safe(t, cur, s+", synced")
							cur = cur.boot(cur.kb).settled()
							safe(t, cur, s+", started again")
						}
					}
				})
			}
		}
	}
}

// try turns it on or off where the page allows it, as an administrator
// would; a refusal changes nothing.
func (f *fixture) try(on bool) {
	f.t.Helper()
	code, body, raw := f.do("POST", "/api/index/access", map[string]any{"on": on, "place": f.place(), "confirm": true})
	if code != 200 {
		if code != 409 && code != 400 {
			f.t.Fatalf("%d %s", code, raw)
		}
		f.t.Logf("refused: %d %s", code, raw)
		return
	}
	if job, _ := body["job"].(map[string]any); job != nil {
		if j := f.finished(int(job["id"].(float64))); j.State != "done" {
			f.t.Fatal(*j.Error)
		}
	}
}

// killedAt is the Studio on f's folder killed at step of turning it on or
// off, where the page allows that; nothing where it does not.
func (f *fixture) killedAt(step string, on bool) {
	f.t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run", "^TestAccessTableChild$")
	cmd.Env = append(os.Environ(), "INDEX_TABLE_CHILD="+step, "INDEX_ACCESS_KB="+f.kb, "INDEX_ACCESS_BASE="+f.base, "INDEX_ACCESS_ON="+map[bool]string{true: "1", false: ""}[on])
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	if err != nil && (!errors.As(err, &ee) || ee.ExitCode() != -1) {
		f.t.Fatalf("the child: %v %s", err, out)
	}
}

// TestAccessTableChild is the Studio killedAt kills; it ends of itself
// where the switch is refused or builds nothing.
func TestAccessTableChild(t *testing.T) {
	step := os.Getenv("INDEX_TABLE_CHILD")
	if step == "" {
		t.Skip("run by TestEachPairOfSwitches")
	}
	f := (&fixture{t: t, kb: os.Getenv("INDEX_ACCESS_KB"), base: os.Getenv("INDEX_ACCESS_BASE")}).againSignedIn()
	f.ix.accessStep = func(s string) error {
		if s == step {
			syscall.Kill(os.Getpid(), syscall.SIGKILL)
			select {}
		}
		return nil
	}
	code, body, _ := f.do("POST", "/api/index/access", map[string]any{"on": os.Getenv("INDEX_ACCESS_ON") == "1", "place": f.place(), "confirm": true})
	if job, _ := body["job"].(map[string]any); code == 200 && job != nil {
		f.finished(int(job["id"].(float64)))
	}
}

// safe checks the three things that hold after every start.
func safe(t *testing.T, g *fixture, what string) {
	t.Helper()
	state := g.a.FolderState()
	t.Logf("%s: state %v, %s in use", what, state, g.ix.P.GufiIndex[len(filepath.Dir(g.kb)):])
	// Off never comes from something that could not be read.
	if state == app.FoldersOff {
		if _, err := os.Stat(filepath.Join(g.base, "index-access.json")); err == nil {
			if _, err := config.ReadIndexAccess(g.base); err != nil {
				t.Errorf("%s: off from a choice that cannot be read: %v", what, err)
			}
		}
	}
	// No tree others can open holds a private file's text while it is
	// not off.
	if state != app.FoldersOff {
		for _, db := range openText(t, filepath.Dir(g.kb), "qzjvsecret") {
			t.Errorf("%s: state %v, and %s opens a private file's text to other accounts", what, state, db)
		}
	}
	if state == app.FoldersOn {
		tree := g.ix.P.GufiIndex
		if !g.ix.FollowsFiles() || hasText(t, tree, "qzjvsecret") || exists(filepath.Join(g.kb, "closed")) && access(t, filepath.Join(tree, "closed")) != closed {
			t.Errorf("%s: on, with %s in use", what, tree)
		}
	}
	// A way back to a working Studio.
	v := g.accessView()
	switch state {
	case app.FoldersOn, app.FoldersNotKnown:
		if v.Moved {
			break // a restart is the way, which the page says
		}
		if code, _, raw := g.do("POST", "/api/index/access", map[string]any{"on": false}); code != 200 {
			t.Errorf("%s: state %v, and it cannot be turned off: %d %s", what, state, code, raw)
		}
	default:
		if v.State != "off" {
			t.Errorf("%s: off, and the page says %q", what, v.State)
		}
		if v.Other != nil && v.Other.Root == "" {
			t.Errorf("%s: another folder's setting with no folder", what)
		}
		if !exists(filepath.Join(g.ix.P.GufiIndex, "db.db")) {
			if j, err := g.ix.StartBuild(); err != nil {
				t.Errorf("%s: off, with no index and no build: %v", what, err)
			} else if j := g.finished(j.ID); j.State != "done" {
				t.Errorf("%s: off, with no index, and the build: %+v", what, j)
			}
		}
	}
}

// openText is each database under root that other accounts can read, by
// folders they can all pass, and that holds word.
func openText(t *testing.T, root, word string) []string {
	var out []string
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.Name() != "db.db" {
			return nil
		}
		st, err := os.Stat(p)
		if err != nil || st.Mode().Perm()&0o004 == 0 {
			return nil
		}
		for dir := filepath.Dir(p); strings.HasPrefix(dir, root); dir = filepath.Dir(dir) {
			if st, err := os.Stat(dir); err != nil || st.Mode().Perm()&0o001 == 0 {
				return nil
			}
		}
		if raw(t, p, word) {
			out = append(out, p)
		}
		return nil
	})
	return out
}

// On, then off before a restart, with a file added before either: the
// plain index in use keeps its own sync state, so the next syncs add the
// file. Kept over it, the new build's state said the file was there.
func TestOnThenOffBeforeARestart(t *testing.T) {
	f := stepsFixture(t, false)
	g := f.boot(f.kb)
	later := filepath.Join(f.kb, "open", "late.md")
	write(t, later, "qzjvlate\n")
	// Seen as changed by its folder's time, not this second's.
	future := time.Now().Add(2 * time.Second)
	os.Chtimes(later, future, future)
	os.Chtimes(filepath.Dir(later), future, future)
	g.switchAccess(true, "")
	g.switchAccess(false, "")
	h := g.boot(f.kb)
	if h.a.FolderState() != app.FoldersOff {
		t.Fatal(h.a.FolderState())
	}
	h.ix.Sweep(context.Background(), func(string) {})
	if !hasText(t, h.ix.P.GufiIndex, "qzjvlate") {
		t.Error("the file added before the switch is not in the index after a sync")
	}
	if exists(h.ix.nextSyncDir()) || exists(filepath.Join(f.place(), "kb")) {
		t.Error("the new tree, or its sync state, is left")
	}
}

// A choice for another main folder: off for this one, the page says so,
// that folder's tree stays closed, one a stop cut off is removed, turning
// it on here is refused until an administrator removes what it left, and
// that folder comes back with it on.
func TestAnotherMainFolder(t *testing.T) {
	f := stepsFixture(t, true)
	tree := f.ix.P.GufiIndex
	other := filepath.Join(filepath.Dir(f.kb), "other")
	write(t, filepath.Join(other, "o.md"), "qzjvother\n")
	// As a stop left a build of it.
	a := readAccess(t, f.base)
	a.Pending = filepath.Join(f.place(), "kb-pending")
	write(t, filepath.Join(a.Pending, "db.db"), "x")
	config.SaveIndexAccess(f.base, a)

	g := f.boot(other)
	v := g.accessView()
	if g.a.FolderState() != app.FoldersOff || v.Other == nil || v.Other.Root != config.RootOf(f.kb) || v.Other.Tree != tree {
		t.Fatalf("%v %+v", g.a.FolderState(), v)
	}
	if st, err := os.Stat(tree); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("that folder's tree: %v %v", st, err)
	}
	if exists(a.Pending) || readAccess(t, f.base).Pending != "" {
		t.Error("the build a stop cut off is left")
	}
	if code, _, raw := g.do("POST", "/api/index/access", map[string]any{"on": true, "place": g.place(), "confirm": true}); code != 409 || !strings.Contains(raw, "main folder before") {
		t.Errorf("%d %s", code, raw)
	}
	back := g.boot(f.kb)
	if back.a.FolderState() != app.FoldersOn || back.ix.P.GufiIndex != tree {
		t.Fatalf("back: %v %s, want %s", back.a.FolderState(), back.ix.P.GufiIndex, tree)
	}
	safe(t, back, "back")

	// Removed by an administrator, on the other folder's page.
	g = back.boot(other)
	if code, _, raw := g.do("POST", "/api/index/access", map[string]any{"removeOther": true}); code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	if exists(tree) || exists(filepath.Join(f.base, "index-access.json")) {
		t.Error("left after it was removed")
	}
	if h := g.boot(f.kb); h.a.FolderState() != app.FoldersOff {
		t.Errorf("that folder after: %v", h.a.FolderState())
	}
}

// A change of the setting is let go as its job is seen to end: a second
// change, sent the moment the first's job reads done, is not refused as
// one under way.
func TestAChangeIsFreeOnceItsJobReadsDone(t *testing.T) {
	f := stepsFixture(t, false)
	g := f.boot(f.kb)
	for _, on := range []bool{true, false} {
		place := ""
		if on {
			place = g.place()
		}
		code, body, raw := g.do("POST", "/api/index/access", map[string]any{"on": on, "place": place, "confirm": true})
		if code != 200 {
			t.Fatalf("on %v: %d %s", on, code, raw)
		}
		job, _ := body["job"].(map[string]any)
		if job == nil {
			continue
		}
		id := int(job["id"].(float64))
		// The first moment the job is seen to end, under the lock that
		// marks it ended.
		for {
			g.ix.mu.Lock()
			end := g.ix.lastFinished
			ended := end != nil && end.ID == id
			busy := g.ix.changingAccess
			g.ix.mu.Unlock()
			if ended {
				if end.State != "done" {
					t.Fatalf("on %v: %s", on, end.State)
				}
				if busy {
					t.Fatalf("on %v: the change is still held as its job reads done", on)
				}
				break
			}
			time.Sleep(50 * time.Microsecond)
		}
	}
}
