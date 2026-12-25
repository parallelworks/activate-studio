package index

import (
	"context"
	"database/sql"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// rollupFixture is on, with teams/g1 and teams/g2 of one mode, owner and
// group, open each to another account by its access list alone, and teams
// to both: as gufi_rollup sees them, alike.
func rollupFixture(t *testing.T) *fixture {
	os.RemoveAll(recordsDir())
	f := stepsFixture(t, false)
	for _, g := range []string{"g1", "g2"} {
		write(t, filepath.Join(f.kb, "teams", g, g+"-secret.md"), "qzjv"+g+"\n")
		os.Chmod(filepath.Join(f.kb, "teams", g), 0o750)
	}
	os.Chmod(filepath.Join(f.kb, "teams"), 0o750)
	setfacl(t, "-m", "u:54321:rx,u:54322:rx", filepath.Join(f.kb, "teams"))
	setfacl(t, "-m", "u:54321:rx", filepath.Join(f.kb, "teams", "g1"))
	setfacl(t, "-m", "u:54322:rx", filepath.Join(f.kb, "teams", "g2"))
	f.build()
	f.switchAccess(true, "")
	g := f.boot(f.kb).settled()
	if g.a.FolderState() != app.FoldersOn {
		t.Fatalf("on: %v %q", g.a.FolderState(), g.ix.unknown)
	}
	g.sync()
	return g
}

func rollUp(t *testing.T, tree string, args ...string) {
	t.Helper()
	cmd := exec.Command(filepath.Join(gufiBin, "gufi_rollup"), append(append([]string{"-n", "1"}, args...), tree)...)
	cmd.Env = append(os.Environ(), "LD_LIBRARY_PATH="+filepath.Join(filepath.Dir(gufiBin), "lib"))
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("gufi_rollup: %v %s", err, b)
	}
}

// namesIn is each folder of the tree, by its path in it, with the names
// its database holds, its own entries and any rolled up into it.
func namesIn(t *testing.T, tree string) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	filepath.WalkDir(tree, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.Name() != "db.db" {
			return nil
		}
		db, err := sql.Open("sqlite", sqliteuri.File(p, "mode=ro"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		rel, _ := filepath.Rel(tree, filepath.Dir(p))
		for _, q := range []string{"SELECT name FROM entries", "SELECT name FROM pentries_rollup"} {
			rows, err := db.Query(q)
			if err != nil {
				continue
			}
			for rows.Next() {
				var n string
				rows.Scan(&n)
				out[rel] = append(out[rel], n)
			}
			rows.Close()
		}
		return nil
	})
	return out
}

// GUFI's rollup over the tree, whole and below its top: the pass after
// closes each database it wrote in, the sync reads those folders again,
// and every name is back in its own folder only.
func TestTheTreeRolledUpByHand(t *testing.T) {
	for _, args := range [][]string{nil, {"--min-level", "1"}} {
		t.Run(strings.Join(append([]string{"rollup"}, args...), " "), func(t *testing.T) {
			g := rollupFixture(t)
			tree := g.ix.P.GufiIndex
			rollUp(t, tree, args...)
			// What the rollup did: the names of a folder open to one account
			// in a database another may read.
			names := namesIn(t, tree)
			teams := filepath.Join(tree, "teams")
			if !slices.Contains(names["teams"], "g2-secret.md") || rolledUp(filepath.Join(teams, "db.db")) == "" {
				t.Fatalf("the rollup did not reach teams: %v", names)
			}
			g.sync()
			names = namesIn(t, tree)
			for rel, in := range names {
				if why := rolledUp(filepath.Join(tree, rel, "db.db")); why != "" {
					t.Errorf("%s: %s", rel, why)
				}
				for _, n := range in {
					if own := map[string]string{"g1-secret.md": "teams/g1", "g2-secret.md": "teams/g2", "c.md": "closed", "secret.md": "open"}[n]; own != "" && own != rel {
						t.Errorf("%s holds %s, of %s", rel, n, own)
					}
				}
			}
			for name, own := range map[string]string{"g1-secret.md": "teams/g1", "g2-secret.md": "teams/g2", "c.md": "closed"} {
				if !slices.Contains(names[own], name) {
					t.Errorf("%s is not in %s again: %v", name, own, names[own])
				}
			}
		})
	}
}

// The pass after a rollup closes what it wrote in at once, before any
// sync: a start's pass looks in every database.
func TestARolledUpTreeAtAStart(t *testing.T) {
	g := rollupFixture(t)
	tree := g.ix.P.GufiIndex
	rollUp(t, tree)
	// As at a start: the guard has seen nothing yet.
	g.ix.rolls = rollGuard{}
	stale := g.ix.mirrorAll(context.Background(), func(string) {})
	if !stale["teams"] {
		t.Errorf("teams is not read again: %v", stale)
	}
	for _, rel := range []string{"", "teams"} {
		if got := access(t, filepath.Join(tree, rel, "db.db")); got != closed {
			t.Errorf("%q's database after the start's pass: %s", rel, got)
		}
	}
}

// A database the pass saw unchanged is not opened again; one changed since
// is, whoever changed it.
func TestThePassLooksOnlyInWhatChanged(t *testing.T) {
	g := rollupFixture(t)
	g.ix.rolls = rollGuard{}
	// An hour on, past the two seconds of rollTicks.
	later(t, time.Hour)
	opened := opens(t)
	pass := func() (looked, rolled int) {
		opened.Store(0)
		var r atomic.Int64
		foreign, done := g.ix.rolls.pass(func(string) {})
		m := g.ix.mirror()
		m.Foreign = func(p string, st os.FileInfo) bool {
			closes := foreign(p, st)
			if closes {
				r.Add(1)
			}
			return closes
		}
		_, err := m.Tree(context.Background(), "", g.ix.P.GufiIndex, false, false)
		done(err == nil)
		return int(opened.Load()), int(r.Load())
	}
	all, _ := pass()
	again, _ := pass()
	rollUp(t, g.ix.P.GufiIndex, "--min-level", "1")
	_, rolled := pass()
	if all < 6 || again != 0 || rolled == 0 {
		t.Errorf("databases opened at the first pass %d, at the next with nothing changed %d; rolled up found after %d", all, again, rolled)
	}
}

// E1: on, the machine or container made again with another id, then
// INDEX_BASE lost at the same start, the library on its own disks: the
// warning, not the line.
func TestMadeAgainAndINDEX_BASELost(t *testing.T) {
	os.RemoveAll(recordsDir())
	id := "m1"
	standInDisk(t, func(_ string, d config.DiskID) config.DiskID { d.Machine = id; return d })
	f := stepsFixture(t, true)
	f.boot(f.kb).settled()
	id = "m2"
	if g := f.boot(f.kb).settled(); g.a.FolderState() != app.FoldersOn {
		t.Fatalf("made again, all there: %v", g.a.FolderState())
	}
	os.RemoveAll(f.base)
	os.MkdirAll(f.base, 0o755)
	id = "m3"
	g := f.boot(f.kb).settled()
	v := g.accessView()
	if g.a.FolderState() != app.FoldersOff || len(v.DiskGone) == 0 || len(v.Elsewhere) != 0 || !strings.HasPrefix(v.DiskGone[0], "Everyone who signs in can open the library now.") {
		t.Errorf("made again, INDEX_BASE lost: %v, warning %q, lines %q", g.a.FolderState(), v.DiskGone, v.Elsewhere)
	}
}

// D1's warning, on a second Studio that never had it on: Keep it off ends
// it, and touches nothing the record names. Where there is no warning,
// it is refused.
func TestKeepItOff(t *testing.T) {
	os.RemoveAll(recordsDir())
	mounted := true
	f := stepsFixture(t, false)
	standInDisk(t, func(dir string, d config.DiskID) config.DiskID {
		if mounted && filepath.Clean(dir) == filepath.Clean(f.base) {
			return config.DiskID{TopIno: 2, TopBorn: 77}
		}
		return d
	})
	f.switchAccess(true, "")
	g := f.boot(f.kb).settled()
	if code, _, raw := g.do("POST", "/api/index/access", map[string]any{"keepOff": true}); code != 409 {
		t.Errorf("no warning: %d %s", code, raw)
	}
	tree := g.ix.P.GufiIndex
	mounted = false
	os.Rename(f.base, f.base+"-disk")
	os.MkdirAll(f.base, 0o755)
	g = f.boot(f.kb).settled()
	v := g.accessView()
	if len(v.DiskGone) != 1 || !strings.HasPrefix(v.DiskGone[0], "Everyone who signs in can open the library now.") || !strings.Contains(v.DiskGone[0], "To close it at once, stop the Studio until the disk is there") {
		t.Fatalf("the warning: %q", v.DiskGone)
	}
	before := modeOf(tree)
	code, body, raw := g.do("POST", "/api/index/access", map[string]any{"keepOff": true})
	if code != 200 {
		t.Fatalf("keep it off: %d %s", code, raw)
	}
	if gone, _ := body["diskGone"].([]any); len(gone) != 0 {
		t.Errorf("the answer still warns: %s", raw)
	}
	v = g.accessView()
	if len(v.DiskGone) != 0 || len(v.Elsewhere) != 1 || strings.Contains(v.Elsewhere[0], "turn it on again") {
		t.Errorf("kept off: warning %q, lines %q", v.DiskGone, v.Elsewhere)
	}
	if recordCount() != 1 || !exists(filepath.Join(tree, "db.db")) || modeOf(tree) != before {
		t.Errorf("what the record names was touched: records %d, the tree %s (was %s)", recordCount(), modeOf(tree), before)
	}
	if h := f.boot(f.kb).settled(); h.a.FolderState() != app.FoldersOff || len(h.accessView().DiskGone) != 0 {
		t.Errorf("the next start: %v %q", h.a.FolderState(), h.accessView().DiskGone)
	}
	// The disk back: its own choice, on.
	os.RemoveAll(f.base)
	os.Rename(f.base+"-disk", f.base)
	mounted = true
	if h := f.boot(f.kb).settled(); h.a.FolderState() != app.FoldersOn {
		t.Errorf("the disk back: %v %q", h.a.FolderState(), h.ix.unknown)
	}
}

// The ways out ACCESS-CONTROL.md gives where a Studio that never had it on
// is not known because another's record cannot be told from its own: each
// leaves the other's tree and record as they are.
func TestTheWaysOutLeaveTheOthersIndex(t *testing.T) {
	for _, c := range []struct{ setup, way string }{
		{"one image", "a machine id of its own"}, {"one image", "an INDEX_BASE path of its own"}, {"one image", "a config folder of its own"},
		{"one server name", "an INDEX_BASE path of its own"}, {"one server name", "a config folder of its own"},
	} {
		way := c.way
		t.Run(c.setup+", "+way, func(t *testing.T) {
			os.RemoveAll(recordsDir())
			id := "m1"
			if c.setup == "one image" {
				standInDisk(t, func(_ string, d config.DiskID) config.DiskID { d.Machine = id; return d })
			} else {
				// Two clusters: every disk over NFS from a server of one name,
				// one export and one file system id.
				standInDisk(t, func(_ string, d config.DiskID) config.DiskID {
					return config.DiskID{Source: "nfs4:files:/export", NetFS: "a3c9:0"}
				})
			}
			f := stepsFixture(t, true)
			a := f.boot(f.kb).settled()
			tree, mode := a.ix.P.GufiIndex, modeOf(a.ix.P.GufiIndex)
			os.Rename(f.base, f.base+"-A")
			os.MkdirAll(f.base, 0o755)
			if b := f.boot(f.kb).settled(); b.a.FolderState() != app.FoldersNotKnown {
				t.Fatalf("B, never on, before: %v", b.a.FolderState())
			}
			b := *f
			switch way {
			case "a machine id of its own":
				id = "m2"
			case "an INDEX_BASE path of its own":
				b.base = f.base + "-B"
				os.MkdirAll(b.base, 0o755)
			case "a config folder of its own":
				testEnv["STUDIO_CONFIG_DIR"] = filepath.Join(filepath.Dir(f.base), "config-B")
				defer delete(testEnv, "STUDIO_CONFIG_DIR")
			}
			g := b.boot(b.kb).settled()
			if g.a.FolderState() != app.FoldersOff {
				t.Errorf("B: %v %q", g.a.FolderState(), g.ix.unknown)
			}
			if v := g.accessView(); len(v.DiskGone) > 0 {
				if code, _, raw := g.do("POST", "/api/index/access", map[string]any{"keepOff": true}); code != 200 {
					t.Errorf("keep it off: %d %s", code, raw)
				}
			}
			b.boot(b.kb).settled()
			if !exists(filepath.Join(tree, "db.db")) || recordCount() != 1 {
				t.Errorf("A's index: tree there %v, records %d", exists(filepath.Join(tree, "db.db")), recordCount())
			}
			delete(testEnv, "STUDIO_CONFIG_DIR")
			id = "m1"
			os.RemoveAll(f.base)
			os.Rename(f.base+"-A", f.base)
			if h := f.boot(f.kb).settled(); h.a.FolderState() != app.FoldersOn || modeOf(tree) != mode {
				t.Errorf("A's next start: %v %q, its tree %s (was %s)", h.a.FolderState(), h.ix.unknown, modeOf(tree), mode)
			}
		})
	}
}

// The moved check's counts heed the request, stop past narrowEnough, and
// say what they could not read.
func TestTheMovedCheckIsBounded(t *testing.T) {
	dir := t.TempDir()
	for i := range narrowEnough + 50 {
		p := filepath.Join(dir, "lib", "d", strings.Repeat("x", 1)+string(rune('a'+i%26))+strings.Repeat("y", i/26))
		os.MkdirAll(p, 0o700)
	}
	os.Chmod(filepath.Join(dir, "lib"), 0o755)
	os.Chmod(filepath.Join(dir, "lib", "d"), 0o755)
	n, err := narrowIn(context.Background(), filepath.Join(dir, "lib"))
	if err != nil || !n.capped || n.folders != narrowEnough || n.count(n.folders) != "at least 2000" {
		t.Errorf("capped: %+v %v", n, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := narrowIn(ctx, filepath.Join(dir, "lib")); err == nil {
		t.Error("a cancelled check went on")
	}
	tree := filepath.Join(dir, "tree", "a")
	os.MkdirAll(tree, 0o755)
	os.WriteFile(filepath.Join(tree, "db.db"), []byte("not a database"), 0o644)
	if n, err := narrowInTree(context.Background(), filepath.Join(dir, "tree")); err != nil || n.unread != 1 || n.files != 0 {
		t.Errorf("a database that cannot be read: %+v %v", n, err)
	}
}

// D7 with a database of the index from before that cannot be read, and no
// narrow ones in those that can: said, and the second yes.
func TestMovedWithADatabaseThatCannotBeRead(t *testing.T) {
	os.RemoveAll(recordsDir())
	f := stepsFixture(t, false)
	filepath.WalkDir(f.kb, func(p string, d os.DirEntry, _ error) error {
		if d.IsDir() {
			os.Chmod(p, 0o755)
		} else {
			os.Chmod(p, 0o644)
		}
		return nil
	})
	f.build()
	f.switchAccess(true, "")
	g := f.boot(f.kb).settled()
	os.WriteFile(filepath.Join(g.ix.P.GufiIndex, "open", "db.db"), []byte("not a database"), 0o644)
	to := filepath.Join(filepath.Dir(f.kb), "new", "kb")
	os.MkdirAll(filepath.Dir(to), 0o755)
	if b, err := exec.Command("cp", "-r", f.kb, to).CombinedOutput(); err != nil {
		t.Fatalf("%s", b)
	}
	os.RemoveAll(f.kb)
	h := *f
	h.kb = to
	g = h.boot(h.kb).settled()
	code, body, raw := g.do("POST", "/api/index/access", map[string]any{"moved": true})
	c, _ := body["check"].(map[string]any)
	if code != 200 || c["unreadBefore"] != float64(1) || !strings.Contains(raw, "cannot be read, so whether it kept folders or files from some accounts cannot be told") {
		t.Errorf("the check: %d %s", code, raw)
	}
	if code, _, raw := g.do("POST", "/api/index/access", map[string]any{"moved": true, "confirm": true}); code != 409 {
		t.Errorf("one yes: %d %s", code, raw)
	}
}

// later puts rollNow d ahead, for the test.
func later(t *testing.T, d time.Duration) {
	was := rollNow
	t.Cleanup(func() { rollNow = was })
	rollNow = func() time.Time { return time.Now().Add(d) }
}

// bootBefore is boot up to the start's pass: as the server is when it
// first answers.
func (f *fixture) bootBefore(kb string) *fixture {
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
	return n
}

// opens counts the databases the guard opens from here on.
func opens(t *testing.T) *atomic.Int64 {
	n := new(atomic.Int64)
	was := openDatabase
	t.Cleanup(func() { openDatabase = was })
	// The walk looks in databases from several goroutines at once.
	openDatabase = func(p string) string { n.Add(1); return was(p) }
	return n
}

// A tree rolled up while the Studio was stopped, whole and below its top,
// from a copy put back, or with the notes cut short: at the start, before
// its pass, only administrators open the library and the tree's top is
// closed to other accounts; the pass closes what the rollup wrote in, and
// opens the rest.
func TestRolledUpWhileStopped(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
		then func(t *testing.T, g *fixture) bool // whether every database is looked in
	}{
		{"whole", nil, nil},
		{"below its top", []string{"--min-level", "1"}, nil},
		{"a copy put back", nil, func(t *testing.T, g *fixture) bool {
			tree := g.ix.P.GufiIndex
			if b, err := exec.Command("cp", "-a", tree, tree+".copy").CombinedOutput(); err != nil {
				t.Fatalf("%s", b)
			}
			os.RemoveAll(tree)
			os.Rename(tree+".copy", tree)
			return true
		}},
		{"the notes cut short", []string{"--min-level", "1"}, func(t *testing.T, g *fixture) bool {
			file := g.ix.rollFile(g.ix.P.GufiIndex)
			st, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			os.Truncate(file, st.Size()-5)
			return true
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			later(t, time.Hour)
			g := rollupFixture(t)
			tree := g.ix.P.GufiIndex
			if !exists(g.ix.rollFile(tree)) {
				t.Fatal("nothing noted")
			}
			rollUp(t, tree, c.args...)
			all := false
			if c.then != nil {
				all = c.then(t, g)
			}
			n := opens(t)
			h := g.bootBefore(g.kb)
			if h.a.FolderState() != app.FoldersNotKnown || modeOf(tree) != "drwx------" {
				t.Errorf("before the start's pass: %v, the top %s", h.a.FolderState(), modeOf(tree))
			}
			if v := h.accessView(); (v.Looking == lookingLine) != all || !all && v.Looking != checkingLine {
				t.Errorf("the card while it looks: %q", v.Looking)
			}
			stale := h.ix.mirrorAll(context.Background(), func(string) {})
			if h.a.FolderState() != app.FoldersOn || modeOf(tree) == "drwx------" {
				t.Errorf("after the pass: %v, the top %s", h.a.FolderState(), modeOf(tree))
			}
			for _, rel := range []string{"teams", "open", "closed"} {
				if why := rolledUp(filepath.Join(tree, rel, "db.db")); why != "" && (access(t, filepath.Join(tree, rel, "db.db")) != closed || !stale[rel]) {
					t.Errorf("%s %s, yet %s, read again %v", rel, why, access(t, filepath.Join(tree, rel, "db.db")), stale[rel])
				}
			}
			if all && n.Load() < 6 || !all && n.Load() == 0 {
				t.Errorf("databases opened %d, every one %v", n.Load(), all)
			}
			h.ix.Sweep(context.Background(), func(string) {})
			for rel := range namesIn(t, tree) {
				if why := rolledUp(filepath.Join(tree, rel, "db.db")); why != "" {
					t.Errorf("after the sync, %s: %s", rel, why)
				}
			}
		})
	}
}

// A start with nothing changed since the last pass opens no database; one
// after a pass that ran within two seconds of a database's change opens
// that one again.
func TestAStartWithNothingChanged(t *testing.T) {
	later(t, time.Hour)
	g := rollupFixture(t)
	n := opens(t)
	h := g.boot(g.kb)
	if n.Load() != 0 || h.a.FolderState() != app.FoldersOn {
		t.Errorf("nothing changed: %d databases opened, %v", n.Load(), h.a.FolderState())
	}
	rollNow = time.Now
	db := filepath.Join(h.ix.P.GufiIndex, "open", "db.db")
	// Its change time now, and nothing the pass puts back.
	os.Chtimes(db, time.Unix(1e9, 0), time.Unix(1e9, 0))
	h.ix.mirrorAll(context.Background(), func(string) {})
	n.Store(0)
	h.ix.mirrorAll(context.Background(), func(string) {})
	if n.Load() != 1 {
		t.Errorf("changed within two seconds of the pass: opened %d at the next", n.Load())
	}
	later(t, time.Hour)
	h.ix.mirrorAll(context.Background(), func(string) {})
	n.Store(0)
	h.ix.mirrorAll(context.Background(), func(string) {})
	if n.Load() != 0 {
		t.Errorf("then noted: opened %d at the next", n.Load())
	}
}

// Off, or never on: no notes, nothing looked in, nothing opened.
func TestOffLooksInNothing(t *testing.T) {
	os.RemoveAll(recordsDir())
	n := opens(t)
	f := stepsFixture(t, false)
	f.build()
	g := f.boot(f.kb).settled()
	g.sync()
	if g.a.FolderState() != app.FoldersOff || n.Load() != 0 || exists(filepath.Join(f.base, rollDir)) {
		t.Errorf("never on: %v, opened %d, notes %v", g.a.FolderState(), n.Load(), exists(filepath.Join(f.base, rollDir)))
	}
	f.switchAccess(true, "")
	g = f.boot(f.kb).settled()
	g.sync()
	f.switchAccess(false, "")
	n.Store(0)
	g = f.boot(f.kb).settled()
	g.sync()
	if g.a.FolderState() != app.FoldersOff || n.Load() != 0 || exists(filepath.Join(f.base, rollDir)) {
		t.Errorf("turned off: %v, opened %d, notes %v", g.a.FolderState(), n.Load(), exists(filepath.Join(f.base, rollDir)))
	}
}

// Turning it on notes what the build wrote: the start that puts the tree
// in use does not look in every database.
func TestTurnedOnNotesItsBuild(t *testing.T) {
	os.RemoveAll(recordsDir())
	later(t, time.Hour)
	f := stepsFixture(t, false)
	f.switchAccess(true, "")
	n := opens(t)
	h := f.bootBefore(f.kb)
	if v := h.accessView(); v.Looking != checkingLine {
		t.Errorf("the first start after turning it on looks in every database: %q", v.Looking)
	}
	h.ix.openAtStart(context.Background())
	if h.settled(); h.a.FolderState() != app.FoldersOn || n.Load() > 2 {
		t.Errorf("%v, opened %d", h.a.FolderState(), n.Load())
	}
}

// A pass stopped before its end notes nothing: the next looks again.
func TestAStoppedPassNotesNothing(t *testing.T) {
	later(t, time.Hour)
	g := rollupFixture(t)
	g.ix.rolls = rollGuard{}
	n := opens(t)
	ctx, cancel := context.WithCancel(context.Background())
	var seen atomic.Int64
	m := g.ix.mirror()
	foreign, done := g.ix.rolls.pass(func(string) {})
	m.Foreign = func(p string, st os.FileInfo) bool {
		if seen.Add(1) == 2 {
			cancel()
		}
		return foreign(p, st)
	}
	m.Ctx = ctx
	_, err := m.Tree(ctx, "", g.ix.P.GufiIndex, false, false)
	done(err == nil && ctx.Err() == nil)
	n.Store(0)
	g.ix.mirrorAll(context.Background(), func(string) {})
	all := 0
	filepath.WalkDir(g.ix.P.GufiIndex, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Name() == "db.db" {
			all++
		}
		return nil
	})
	if n.Load() != int64(all) {
		t.Errorf("after a stopped pass, the next opened %d of %d", n.Load(), all)
	}
}

// GUFI 0.7.0 marks a rolled up folder by rollupscore, later versions by
// isrolledup: each version's index, plain, holds no rollup, and rolled up,
// is found. STUDIO_GUFI_VERSIONS lists GUFI installs (each with bin and
// lib), separated by colons; the GUFI the tests run is always one.
func TestRolledUpByEachGUFI(t *testing.T) {
	installs := []string{filepath.Dir(gufiBin)}
	if v := os.Getenv("STUDIO_GUFI_VERSIONS"); v != "" {
		installs = append(installs, strings.Split(v, ":")...)
	}
	for _, inst := range installs {
		t.Run(filepath.Base(inst), func(t *testing.T) {
			run := func(tool string, args ...string) {
				cmd := exec.Command(filepath.Join(inst, "bin", tool), args...)
				cmd.Env = append(os.Environ(), "LD_LIBRARY_PATH="+filepath.Join(inst, "lib")+":"+filepath.Join(inst, "lib64"))
				if b, err := cmd.CombinedOutput(); err != nil {
					t.Skipf("%s: %v %s", tool, err, b)
				}
			}
			dir := t.TempDir()
			src := filepath.Join(dir, "lib")
			for _, f := range []string{"a/f.md", "a/b/g.md", "c/h.md"} {
				write(t, filepath.Join(src, f), "x\n")
			}
			run("gufi_dir2index", "-n", "1", src, filepath.Join(dir, "plain"))
			if b, err := exec.Command("cp", "-a", filepath.Join(dir, "plain"), filepath.Join(dir, "rolled")).CombinedOutput(); err != nil {
				t.Fatalf("%s", b)
			}
			run("gufi_rollup", "-n", "1", filepath.Join(dir, "rolled", "lib"))
			dbs := 0
			filepath.WalkDir(filepath.Join(dir, "plain"), func(p string, d fs.DirEntry, err error) error {
				if err == nil && d.Name() == "db.db" {
					dbs++
					if why := rolledUp(p); why != "" {
						t.Errorf("plain %s: %s", p, why)
					}
				}
				return nil
			})
			if dbs != 5 {
				t.Errorf("%d databases", dbs)
			}
			// The top, with the folders below in it, and a folder with none,
			// marked rolled up by that version's own column.
			for _, rel := range []string{"", "c"} {
				if why := rolledUp(filepath.Join(dir, "rolled", "lib", rel, "db.db")); !strings.HasPrefix(why, "holds what") {
					t.Errorf("rolled up %q: %q", rel, why)
				}
			}
		})
	}
	// One that is not GUFI's cannot be read, which closes it all the same.
	p := filepath.Join(t.TempDir(), "db.db")
	db, _ := sql.Open("sqlite", sqliteuri.File(p, ""))
	db.Exec("CREATE TABLE summary (name TEXT)")
	db.Close()
	if why := rolledUp(p); !strings.HasPrefix(why, "cannot be read") {
		t.Errorf("not GUFI's: %q", why)
	}
	// A version without the rollup tables: no rollup.
	p = filepath.Join(t.TempDir(), "db.db")
	db, _ = sql.Open("sqlite", sqliteuri.File(p, ""))
	db.Exec("CREATE TABLE summary (name TEXT, isroot INT, isrolledup INT); INSERT INTO summary VALUES ('lib', 1, 0)")
	db.Close()
	if why := rolledUp(p); why != "" {
		t.Errorf("without the rollup tables: %q", why)
	}
}

// The pass again for accounts back in a group goes by what the first
// noted: at a start with no notes it does not look in every database
// twice, what it notes is kept, and what the first closed stays closed.
func TestTheSecondPassGoesByTheFirst(t *testing.T) {
	for _, rolled := range []bool{false, true} {
		t.Run(map[bool]string{false: "plain", true: "rolled up"}[rolled], func(t *testing.T) {
			later(t, time.Hour)
			g := rollupFixture(t)
			tree := g.ix.P.GufiIndex
			if rolled {
				rollUp(t, tree, "--min-level", "1")
			}
			os.RemoveAll(filepath.Join(g.base, rollDir))
			g.ix.rolls = rollGuard{}
			me := uint32(os.Getuid())
			if err := config.SaveIndexGroups(g.base, config.IndexGroups{In: map[uint32][]uint32{}, Missed: map[uint32][]uint32{me: {uint32(os.Getgid())}}}); err != nil {
				t.Fatal(err)
			}
			n := opens(t)
			var again atomic.Bool
			stale := g.ix.mirrorAll(context.Background(), func(l string) {
				if strings.Contains(l, "in one again") {
					again.Store(true)
				}
			})
			all, rolledDBs := 0, 0
			filepath.WalkDir(tree, func(p string, d fs.DirEntry, err error) error {
				if err == nil && d.Name() == "db.db" {
					all++
					if rolledUp(p) != "" {
						rolledDBs++
					}
				}
				return nil
			})
			if !again.Load() {
				t.Fatal("no second pass")
			}
			// The first looks in each; the second only in what the first
			// closed.
			if n.Load() != int64(all+rolledDBs) {
				t.Errorf("databases opened %d, of %d, %d rolled up", n.Load(), all, rolledDBs)
			}
			h := *g
			if !h.ix.loadRolls() || len(h.ix.rolls.seen) != all-rolledDBs {
				t.Errorf("noted %d of %d", len(h.ix.rolls.seen), all-rolledDBs)
			}
			if rolled && (access(t, filepath.Join(tree, "teams", "db.db")) != closed || !stale["teams"]) {
				t.Errorf("teams after both passes: %s, read again %v", access(t, filepath.Join(tree, "teams", "db.db")), stale["teams"])
			}
		})
	}
}
