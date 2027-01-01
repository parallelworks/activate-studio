package index

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
)

// modeOf is p's mode as ls shows it, "absent" where it is not there.
func modeOf(p string) string {
	st, err := os.Lstat(p)
	if err != nil {
		return "absent"
	}
	return st.Mode().String()
}

// cpTree copies from to to as cp -a does: a copy put back later.
func cpTree(t *testing.T, from, to string) {
	t.Helper()
	if b, err := exec.Command("cp", "-a", from, to).CombinedOutput(); err != nil {
		t.Fatalf("%s", b)
	}
}

// editRecords changes, by fn, every record in the test config folder, as
// if written elsewhere.
func editRecords(t *testing.T, fn func(*config.IndexRecord)) {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(recordsDir(), "*.json"))
	if len(files) == 0 {
		t.Fatal("no record")
	}
	for _, p := range files {
		b, _ := os.ReadFile(p)
		var r config.IndexRecord
		json.Unmarshal(b, &r)
		fn(&r)
		b, _ = json.Marshal(r)
		os.WriteFile(p, b, 0o600)
	}
}

// recordCount is how many records the test config folder holds.
func recordCount() int {
	files, _ := filepath.Glob(filepath.Join(recordsDir(), "*.json"))
	return len(files)
}

// buildRefused is whether a whole build is refused now, as it is while the
// setting is not known.
func buildRefused(g *fixture) bool {
	j, err := g.ix.StartBuild()
	if err != nil {
		return true
	}
	g.finished(j.ID)
	return false
}

// V1. On, in a container whose host name is new at each start, and its
// INDEX_BASE comes back empty: the record's host name decides nothing, so
// the record is this Studio's own (the same INDEX_BASE path, the same
// volume, the same main folder), and the setting is lost, never off.
func TestV1ANewHostNameIsTheSameStudio(t *testing.T) {
	os.RemoveAll(recordsDir())
	f := stepsFixture(t, true)
	f.boot(f.kb).settled()
	editRecords(t, func(r *config.IndexRecord) { r.Host = "container-1" })
	os.RemoveAll(f.base)
	os.MkdirAll(f.base, 0o755)
	g := f.boot(f.kb).settled()
	if g.a.FolderState() != app.FoldersNotKnown || !g.ix.inUse.Lost {
		t.Fatalf("INDEX_BASE empty under a new host name: %v %q", g.a.FolderState(), g.ix.unknown)
	}
	if !buildRefused(g) {
		t.Error("a build ran while the setting is lost")
	}
	if o := openText(t, g.ix.P.GufiIndex, "qzjvsecret"); len(o) != 0 {
		t.Errorf("open to all: %v", o)
	}
	if e := g.accessView().Elsewhere; len(e) != 0 {
		t.Errorf("its own record named as another's: %v", e)
	}
}

// V2. Never on here: another cluster with the same home and the same paths
// on its own Lustre had it on. Its record is of another disk: off here,
// with the line, whether this one indexed before or not, and the record is
// left as it is.
func TestV2AnotherClustersDiskIsAnothers(t *testing.T) {
	for _, indexed := range []bool{false, true} {
		os.RemoveAll(recordsDir())
		f := stepsFixture(t, true)
		editRecords(t, func(r *config.IndexRecord) {
			r.Host, r.IndexBaseDisk, r.RootDisk = "cluster-a", config.DiskID{Source: "lustre:a@tcp:/scratch"}, config.DiskID{Source: "lustre:a@tcp:/scratch"}
		})
		for _, p := range []string{f.base, f.kb, f.place()} {
			os.Rename(p, p+"-cluster-a")
		}
		write(t, filepath.Join(f.kb, "b.md"), "b\n")
		os.MkdirAll(f.base, 0o755)
		if indexed {
			rec := recordsDir()
			os.Rename(rec, rec+"-x")
			if buildRefused(f.boot(f.kb)) {
				t.Fatal("never on, the build refused")
			}
			os.Rename(rec+"-x", rec)
		}
		g := f.boot(f.kb).settled()
		if g.a.FolderState() != app.FoldersOff || g.ix.inUse.Lost {
			t.Errorf("indexed %v: %v %q", indexed, g.a.FolderState(), g.ix.unknown)
		}
		if e := g.accessView().Elsewhere; len(e) != 1 || !strings.Contains(e[0], "on cluster-a") || !strings.HasSuffix(e[0], "If that was this Studio, turn it on again.") {
			t.Errorf("indexed %v: the card says %q", indexed, e)
		}
		if recordCount() != 1 {
			t.Errorf("indexed %v: cluster A's record removed", indexed)
		}
	}
}

// V3. INDEX_BASE put back from a copy made before it was turned on: a plain
// index of this library there proves nothing. Not known, nothing open, and
// the record kept.
func TestV3INDEX_BASEPutBackFromBefore(t *testing.T) {
	os.RemoveAll(recordsDir())
	f := stepsFixture(t, false)
	keep := f.base + "-before"
	cpTree(t, f.base, keep)
	f.switchAccess(true, "")
	f.boot(f.kb).settled()
	os.RemoveAll(f.base)
	cpTree(t, keep, f.base)
	g := f.boot(f.kb).settled()
	if g.a.FolderState() != app.FoldersNotKnown || !g.ix.inUse.Lost {
		t.Fatalf("put back from before: %v %q", g.a.FolderState(), g.ix.unknown)
	}
	if o := openText(t, g.ix.P.GufiIndex, "qzjvsecret"); len(o) != 0 {
		t.Errorf("open to all: %v", o)
	}
	if !f.hasRecord() {
		t.Error("the record was removed")
	}
}

// v4plan is a file the next case closes after the tree is copied.
func v4plan(f *fixture) string {
	p := filepath.Join(f.kb, "open", "plan.md")
	write(f.t, p, "qzjvplan\n")
	os.MkdirAll(filepath.Join(f.kb, "team"), 0o755)
	write(f.t, filepath.Join(f.kb, "team", "t.md"), "qzjvteam\n")
	return p
}

// V4. The tree put back from an older copy while the Studio runs: the next
// sync changes nothing in it and writes no state over it, the run is not
// known at once, and the tree is closed, as a start would; the next start builds it again whole, and
// nothing closed since the copy opens.
func TestV4ATreePutBackWhileRunning(t *testing.T) {
	os.RemoveAll(recordsDir())
	f := stepsFixture(t, false)
	p := v4plan(f)
	f.build()
	f.switchAccess(true, "")
	g := f.boot(f.kb).settled()
	g.sync()
	tree := g.ix.P.GufiIndex
	cpTree(t, tree, tree+"-copy")
	time.Sleep(1100 * time.Millisecond)
	os.Chmod(p, 0o600)
	g.sync()
	if o := openText(t, tree, "qzjvplan"); len(o) != 0 {
		t.Fatalf("closed, synced, still open: %v", o)
	}
	seal, _ := os.ReadFile(filepath.Join(f.base, config.IndexSealName))
	os.RemoveAll(tree)
	cpTree(t, tree+"-copy", tree)
	time.Sleep(1100 * time.Millisecond)
	write(t, filepath.Join(f.kb, "team", "x.md"), "qzjvafter\n")
	g.sync()
	// The sync changes nothing in the tree put back: it reads from a state
	// that tree does not have.
	if hasText(t, tree, "qzjvafter") {
		t.Error("the sync wrote into the tree put back")
	}
	if g.a.FolderState() != app.FoldersNotKnown {
		t.Errorf("put back, one sync: %v", g.a.FolderState())
	}
	if now, _ := os.ReadFile(filepath.Join(f.base, config.IndexSealName)); string(now) != string(seal) {
		t.Error("a state was written over the tree put back")
	}
	if modeOf(tree) != "drwx------" {
		t.Errorf("the tree put back is %s", modeOf(tree))
	}
	if o := openText(t, tree, "qzjvplan"); len(o) != 0 {
		t.Errorf("put back, one sync: open %v", o)
	}
	h := f.boot(f.kb).settled()
	if h.a.FolderState() == app.FoldersOn && !h.ix.inUse.Rebuild {
		t.Errorf("the next start took the tree put back")
	}
	h = f.boot(f.kb).settled()
	h.sync()
	if o := openText(t, h.ix.P.GufiIndex, "qzjvplan"); len(o) != 0 {
		t.Errorf("started, synced: open %v", o)
	}
}

// V5. An account leaves the group that let it read a file, which changes no
// file, so the next state is the same bytes as the one before; the tree is
// then put back from before. The state is the seal's newer one, which the
// tree put back does not have: it is not taken, and the text that account
// may no longer read does not stay in the index.
func TestV5TheSameBytesAreTheNewerState(t *testing.T) {
	os.RemoveAll(recordsDir())
	f, member, db := readByGroup(t)
	g := f.boot(f.kb).settled()
	g.sync()
	tree := g.ix.P.GufiIndex
	cpTree(t, tree, tree+"-copy")
	write(t, member, "54321\n")
	g.sync()
	if raw(t, db, "wombatfish") {
		t.Fatal("out of the group, synced, the text is still there")
	}
	os.RemoveAll(tree)
	cpTree(t, tree+"-copy", tree)
	h := f.boot(f.kb).settled()
	if h.a.FolderState() == app.FoldersOn && !h.ix.inUse.Rebuild {
		t.Fatalf("the state taken for the tree put back: %v %q", h.a.FolderState(), h.ix.unknown)
	}
	h = f.boot(f.kb).settled()
	h.sync()
	if raw(t, filepath.Join(h.ix.P.GufiIndex, "alpha", "db.db"), "wombatfish") && h.a.FolderState() == app.FoldersOn {
		t.Error("the text the account may no longer read is in the index in use")
	}
}

// V6. "The same library, moved", by a copy made without its permissions:
// the check is made from the tree the choice names, says that it kept
// folders from some accounts and the copy keeps none, with both counts, and
// building it again needs a second yes.
func TestV6TheMovedCheckFromTheChoicesTree(t *testing.T) {
	os.RemoveAll(recordsDir())
	f := stepsFixture(t, true)
	to := filepath.Join(filepath.Dir(f.kb), "new", "kb")
	os.MkdirAll(filepath.Dir(to), 0o755)
	if b, err := exec.Command("cp", "-r", "--no-preserve=mode", f.kb, to).CombinedOutput(); err != nil {
		t.Fatalf("%s", b)
	}
	os.RemoveAll(f.kb)
	h := *f
	h.kb = to
	g := h.boot(h.kb).settled()
	if g.ix.inUse.MovedFrom == "" {
		t.Fatalf("not moved: %v %q", g.a.FolderState(), g.ix.unknown)
	}
	code, body, raw := g.do("POST", "/api/index/access", map[string]any{"moved": true})
	if code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	c := body["check"].(map[string]any)
	if c["report"] == nil {
		t.Errorf("no report from the choice's tree: %s", raw)
	}
	if c["closedBefore"] != float64(1) || c["closedNow"] != float64(0) || !strings.Contains(c["opens"].(string), "kept 1 folders") {
		t.Errorf("the counts: %s", raw)
	}
	code, _, raw = g.do("POST", "/api/index/access", map[string]any{"moved": true, "confirm": true})
	if code != 409 || !strings.Contains(raw, "Confirm again") {
		t.Errorf("one yes: %d %s", code, raw)
	}
	if g.Running() {
		t.Error("a build began on one yes")
	}
	code, body, raw = g.do("POST", "/api/index/access", map[string]any{"moved": true, "confirm": true, "confirmOpens": true})
	if code != 200 {
		t.Fatalf("two: %d %s", code, raw)
	}
	g.finished(int(body["job"].(map[string]any)["id"].(float64)))
}

// Running is whether a job runs, for the tests.
func (f *fixture) Running() bool { return f.ix.Running() }

// V7. Turning it on fails: the Studio, off as before, makes its own files
// as main makes them again, and those it closed are as they were.
func TestV7ATurnOnThatFails(t *testing.T) {
	os.RemoveAll(recordsDir())
	defer posixaccess.SetOwnClosed(false)
	f := stepsFixture(t, false)
	g := f.boot(f.kb).settled()
	st, logs := filepath.Join(f.base, "sweep-state.json"), filepath.Join(f.base, "logs")
	before := []string{modeOf(st), modeOf(logs)}
	g.ix.accessStep = func(s string) error {
		if s == "built" {
			return errors.New("the disk is full")
		}
		return nil
	}
	code, body, raw := g.do("POST", "/api/index/access", map[string]any{"on": true, "place": f.place(), "confirm": true})
	if code != 200 {
		t.Fatal(raw)
	}
	j := g.finished(int(body["job"].(map[string]any)["id"].(float64)))
	if j.State != "error" {
		t.Fatalf("the job: %s", j.State)
	}
	if posixaccess.OwnClosed() || g.a.FolderState() != app.FoldersOff {
		t.Errorf("after: own closed %v, state %v", posixaccess.OwnClosed(), g.a.FolderState())
	}
	if now := []string{modeOf(st), modeOf(logs)}; now[0] != before[0] || now[1] != before[1] {
		t.Errorf("modes %v, before %v", now, before)
	}
	os.Remove(st)
	write(t, filepath.Join(f.kb, "open", "z.md"), "z\n")
	g.sync()
	if modeOf(st) != before[0] {
		t.Errorf("made after: %s, as main %s", modeOf(st), before[0])
	}
}

// V8. Turned off while the disk of its index is away, a start, the disk
// back: the tree is kept in mind while away, and removed, and no longer
// named, at the start that finds it. With the line that waits for the disk
// gone, the start while away would forget it and the tree would stay.
func TestV8TheLeftoverWhileItsDiskIsAway(t *testing.T) {
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	os.RemoveAll(recordsDir())
	f := stepsFixture(t, true)
	pl := f.place()
	tree := filepath.Join(pl, "kb")
	os.Rename(pl, pl+"-away")
	os.MkdirAll(pl, 0o755)
	g := f.boot(f.kb).settled()
	g.try(false)
	g = f.boot(f.kb).settled()
	if a := readAccess(t, f.base); a.Leftover != tree || g.accessView().Awaited != tree {
		t.Fatalf("off, the disk away: %+v, awaited %q", a, g.accessView().Awaited)
	}
	os.Remove(pl)
	os.Rename(pl+"-away", pl)
	f.boot(f.kb).settled()
	if exists(tree) {
		t.Errorf("the tree left: %s", modeOf(tree))
	}
	if a := readAccess(t, f.base); a.Leftover != "" {
		t.Errorf("still named: %+v", a)
	}
}

// V9. INDEX_BASE named by a link, turned on, then emptied: lost by the
// link and by its own path alike, since a record is of INDEX_BASE with its
// links followed. Never on, a link to another INDEX_BASE changes nothing.
func TestV9INDEX_BASEByALinkOrItsPath(t *testing.T) {
	os.RemoveAll(recordsDir())
	f := stepsFixture(t, false)
	ln := f.base + "-ln"
	os.Symlink(f.base, ln)
	h := *f
	h.base = ln
	h.boot(h.kb).settled().switchAccess(true, "")
	h.boot(h.kb).settled()
	os.RemoveAll(f.base)
	os.MkdirAll(f.base, 0o755)
	for _, x := range []*fixture{&h, f} {
		if g := x.boot(x.kb).settled(); g.a.FolderState() != app.FoldersNotKnown || !g.ix.inUse.Lost {
			t.Errorf("emptied, by %s: %v %q", x.base, g.a.FolderState(), g.ix.unknown)
		}
	}
	os.RemoveAll(recordsDir())
	f = stepsFixture(t, true)
	b := otherBase(f, "b")
	os.Symlink(b.base, f.base+"-ln2")
	b.base = f.base + "-ln2"
	if g := b.boot(b.kb).settled(); g.a.FolderState() != app.FoldersOff {
		t.Errorf("never on, by a link: %v %q", g.a.FolderState(), g.ix.unknown)
	}
}

// X1. Turned off the ordinary way, then another Studio keeps its index in
// the same place, under the same name, then the first starts again: it
// touches nothing of the other's, which is on at its next start.
func TestX1OffForgetsItsLeftover(t *testing.T) {
	os.RemoveAll(recordsDir())
	f := stepsFixture(t, true)
	g := f.boot(f.kb).settled()
	g.try(false)
	f.boot(f.kb).settled()
	g = f.boot(f.kb).settled()
	if a := readAccess(t, f.base); a.Leftover != "" || g.accessView().Awaited != "" {
		t.Fatalf("off, two starts: %+v", a)
	}
	o := otherBase(f, "b")
	h := o.boot(o.kb).settled()
	if buildRefused(h) {
		t.Fatal("B's build refused")
	}
	h = o.boot(o.kb).settled()
	h.switchAccess(true, f.place())
	h = o.boot(o.kb).settled()
	tree := filepath.Join(f.place(), "kb")
	if h.ix.P.GufiIndex != tree {
		t.Fatalf("B's tree is %s", h.ix.P.GufiIndex)
	}
	was := modeOf(tree)
	f.boot(f.kb).settled()
	if modeOf(tree) != was {
		t.Errorf("A's start changed B's tree: %s, was %s", modeOf(tree), was)
	}
	if k := o.boot(o.kb).settled(); k.a.FolderState() != app.FoldersOn {
		t.Errorf("B's next start: %v %q", k.a.FolderState(), k.ix.unknown)
	}
}

// Turning it on where INDEX_BASE is on a disk that goes with the container
// (an overlay, a tmpfs) is refused, with the reason and what to do, and
// writes nothing: no record, no choice. Never on, nothing changes there.
func TestOnADiskThatGoesWithTheContainer(t *testing.T) {
	os.RemoveAll(recordsDir())
	for _, kind := range []string{"overlay", "tmpfs"} {
		os.RemoveAll(recordsDir())
		s := stepsFixture(t, false)
		f := s.boot(s.kb).settled()
		was := mountOf
		mountOf = func(string) (posixaccess.Mount, bool) {
			return posixaccess.Mount{Kind: kind, Source: kind, Point: "/"}, true
		}
		code, _, raw := f.do("POST", "/api/index/access", map[string]any{"on": true, "place": filepath.Join(t.TempDir(), "ix"), "confirm": true})
		why := f.accessView().Why
		mountOf = was
		if code == 200 || !strings.Contains(raw, "goes with the container") || !strings.Contains(raw, "Put INDEX_BASE on a volume that outlives it") {
			t.Errorf("%s: %d %s", kind, code, raw)
		}
		if !strings.Contains(why, kind) {
			t.Errorf("%s: the card says %q", kind, why)
		}
		if recordCount() != 0 || exists(filepath.Join(f.base, "index-access.json")) {
			t.Errorf("%s: something was written", kind)
		}
		if f.a.FolderState() != app.FoldersOff {
			t.Errorf("%s: %v", kind, f.a.FolderState())
		}
	}
}
