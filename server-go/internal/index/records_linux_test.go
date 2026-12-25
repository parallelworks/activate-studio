package index

import (
	"encoding/json"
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

// otherBase is a second Studio of the same account over f's library, with
// its own INDEX_BASE.
func otherBase(f *fixture, name string) *fixture {
	h := *f
	h.base = filepath.Join(filepath.Dir(f.kb), name)
	os.MkdirAll(h.base, 0o755)
	return &h
}

// recordsOf are the records in the shared test config folder made for the
// INDEX_BASE base, with their files.
func recordsOf(t *testing.T, base string) map[string]config.IndexRecord {
	t.Helper()
	out := map[string]config.IndexRecord{}
	entries, _ := os.ReadDir(recordsDir())
	for _, e := range entries {
		file := filepath.Join(recordsDir(), e.Name())
		b, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		var r config.IndexRecord
		if json.Unmarshal(b, &r) == nil && filepath.Clean(r.IndexBase) == filepath.Clean(base) {
			out[file] = r
		}
	}
	return out
}

// rewriteRecords changes the records of base by fn, as another host would
// have written them.
func rewriteRecords(t *testing.T, base string, fn func(*config.IndexRecord)) {
	t.Helper()
	recs := recordsOf(t, base)
	if len(recs) == 0 {
		t.Fatal("no record of " + base)
	}
	for file, r := range recs {
		fn(&r)
		b, _ := json.Marshal(r)
		if err := os.WriteFile(file, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// treeState is what nothing here may change of another Studio's tree.
func treeState(p string) string {
	st, err := os.Lstat(p)
	if err != nil {
		return "absent"
	}
	return st.Mode().String()
}

// A record speaks only for the INDEX_BASE it was made for. Another
// Studio's over the same library, on, lost from its INDEX_BASE, or with
// its disk away, never makes one that was never on anything but off, is
// said on its page, and nothing it names is closed, moved or removed.
func TestARecordSpeaksOnlyForItsINDEX_BASE(t *testing.T) {
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	a := stepsFixture(t, true)
	atree := a.ix.P.GufiIndex
	before := treeState(atree)
	b := otherBase(a, "b")
	g := b.boot(b.kb)
	j, err := g.ix.StartBuild()
	if err != nil {
		t.Fatal(err)
	}
	g.finished(j.ID)
	check := func(what string, wantLine bool) {
		t.Helper()
		g := b.boot(b.kb).settled()
		v := g.accessView()
		if g.a.FolderState() != app.FoldersOff || v.State != "off" {
			t.Errorf("%s: B is %v: %q", what, g.a.FolderState(), g.ix.unknown)
		}
		if wantLine && (len(v.Elsewhere) != 1 || !strings.Contains(v.Elsewhere[0], "The setting was on for this library in another index, at "+a.base)) {
			t.Errorf("%s: the page says %q", what, v.Elsewhere)
		}
		if got := treeState(atree); got != before && exists(filepath.Dir(atree)) {
			t.Errorf("%s: A's tree is %s, was %s", what, got, before)
		}
		g.sync()
		g.try(false)
	}
	check("A on", true)
	os.Rename(a.base, a.base+"-away")
	check("A's INDEX_BASE away", true)
	os.Rename(a.base+"-away", a.base)
	if h := a.boot(a.kb).settled(); h.a.FolderState() != app.FoldersOn || treeState(atree) != before {
		t.Fatalf("A, its disk back: %v %q, tree %s", h.a.FolderState(), h.ix.unknown, treeState(atree))
	}
	if len(recordsOf(t, b.base)) != 0 {
		t.Error("B, never on, has a record")
	}
	os.RemoveAll(a.base)
	check("A's INDEX_BASE removed", true)
}

// Both on over one library; B turned off; then A loses its INDEX_BASE:
// A's own record makes it lost, never off, and B's turning off left it.
func TestTwoStudiosOnOneLibrary(t *testing.T) {
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	a := stepsFixture(t, true)
	b := otherBase(a, "b")
	g := b.boot(b.kb)
	g.switchAccess(true, filepath.Join(filepath.Dir(a.kb), "place-b"))
	if h := b.boot(b.kb).settled(); h.a.FolderState() != app.FoldersOn {
		t.Fatalf("B on: %v %q", h.a.FolderState(), h.ix.unknown)
	}
	b.boot(b.kb).settled().try(false)
	b.boot(b.kb).settled()
	if len(recordsOf(t, a.base)) != 1 || len(recordsOf(t, b.base)) != 0 {
		t.Fatalf("records: A %v, B %v", recordsOf(t, a.base), recordsOf(t, b.base))
	}
	for _, how := range []string{"its choice removed", "INDEX_BASE made again empty"} {
		if how == "its choice removed" {
			os.Remove(filepath.Join(a.base, "index-access.json"))
		} else {
			os.RemoveAll(a.base)
			os.MkdirAll(a.base, 0o755)
		}
		h := a.boot(a.kb).settled()
		if h.a.FolderState() != app.FoldersNotKnown || !h.ix.inUse.Lost {
			t.Errorf("A, %s: %v lost %v %q", how, h.a.FolderState(), h.ix.inUse.Lost, h.ix.unknown)
		}
		// B's plain index is B's, turned off there as main has it; A's
		// folders open no private text.
		for _, d := range []string{a.base, a.place()} {
			if open := openText(t, d, "qzjvsecret"); len(open) > 0 {
				t.Errorf("A, %s: %v", how, open)
			}
		}
	}
}

// Turned off, and the config folder put back from a backup made while it
// was on: the choice that says off decides.
func TestAHomeRestoredAfterOff(t *testing.T) {
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	f := stepsFixture(t, true)
	keep := recordsOf(t, f.base)
	if len(keep) != 1 {
		t.Fatalf("%v", keep)
	}
	f.boot(f.kb).settled().try(false)
	f.boot(f.kb).settled()
	f.boot(f.kb).settled()
	if len(recordsOf(t, f.base)) != 0 {
		t.Fatal("the record is left after off")
	}
	for file, r := range keep {
		b, _ := json.Marshal(r)
		os.WriteFile(file, b, 0o600)
	}
	g := f.boot(f.kb).settled()
	if g.a.FolderState() != app.FoldersOff || g.ix.inUse.Lost {
		t.Fatalf("home restored: %v %q", g.a.FolderState(), g.ix.unknown)
	}
	// Without the plain index either (put aside while another main folder
	// was in use): the choice that says off still decides.
	os.RemoveAll(g.ix.P.GufiIndex)
	for file, r := range keep {
		b, _ := json.Marshal(r)
		os.WriteFile(file, b, 0o600)
	}
	if g := f.boot(f.kb).settled(); g.a.FolderState() != app.FoldersOff || g.ix.inUse.Lost {
		t.Fatalf("home restored, no plain index: %v %q", g.a.FolderState(), g.ix.unknown)
	}
}

// One home, two hosts, the same paths on each host's local disks: host A's
// record is of another disk and another main folder on host B, where it
// was never on, and is off there. The host's name in a record decides
// nothing: the same record with another host's name, all else agreeing,
// is this Studio's own (a container's new name on the same volume).
func TestTwoHostsOneHome(t *testing.T) {
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	f := stepsFixture(t, true)
	rewriteRecords(t, f.base, func(r *config.IndexRecord) { r.Host = "host-a.example" })
	if g := f.boot(f.kb).settled(); g.a.FolderState() != app.FoldersOn {
		t.Fatalf("another host's name, all else agreeing: %v %q", g.a.FolderState(), g.ix.unknown)
	}
	// Host B: its own library and INDEX_BASE at the same paths, on its own
	// disk, nothing built yet.
	rewriteRecords(t, f.base, func(r *config.IndexRecord) { r.IndexBaseDisk.TopIno++ })
	for _, p := range []string{f.base, f.kb, f.place()} {
		os.Rename(p, p+"-host-a")
	}
	write(t, filepath.Join(f.kb, "b.md"), "on host b\n")
	os.MkdirAll(f.base, 0o755)
	g := f.boot(f.kb).settled()
	if g.a.FolderState() != app.FoldersOff || len(g.accessView().Elsewhere) != 1 {
		t.Fatalf("host B, local disks: %v %q %v", g.a.FolderState(), g.ix.unknown, g.accessView().Elsewhere)
	}
	if !strings.Contains(g.accessView().Elsewhere[0], "on host-a.example") || !strings.HasSuffix(g.accessView().Elsewhere[0], "If that was this Studio, turn it on again.") {
		t.Errorf("%q", g.accessView().Elsewhere)
	}
	if len(recordsOf(t, f.base)) != 1 {
		t.Error("host A's record was removed")
	}
}

// A config folder on a file server that does not answer holds the start up
// by config.RecordWait at most, and no answer is no record: a Studio never
// on is off, one on stays on.
func TestARecordReadThatHangs(t *testing.T) {
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	// What is checked is that a read that hangs is given up on, not how
	// long the Studio waits first.
	was := config.RecordWait
	config.RecordWait = 300 * time.Millisecond
	t.Cleanup(func() { config.RecordWait = was })
	hang := func(t *testing.T, dir string) {
		os.MkdirAll(dir, 0o700)
		fifo := filepath.Join(dir, "0-hangs.json")
		if err := syscall.Mkfifo(fifo, 0o600); err != nil {
			t.Skip(err)
		}
		t.Cleanup(func() {
			// Lets the reader that was given up on go.
			if w, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
				w.Close()
			}
			os.Remove(fifo)
		})
	}
	t.Run("never on", func(t *testing.T) {
		f := newFixture(t)
		f.build()
		cfg := filepath.Join(t.TempDir(), "config")
		saved, had := testEnv["XDG_CONFIG_HOME"]
		testEnv["XDG_CONFIG_HOME"] = cfg
		t.Cleanup(func() {
			if had {
				testEnv["XDG_CONFIG_HOME"] = saved
			} else {
				delete(testEnv, "XDG_CONFIG_HOME")
			}
		})
		hang(t, filepath.Join(cfg, "activate-studio", "index-access"))
		at := time.Now()
		g := f.boot(f.kb)
		took := time.Since(at)
		if took > config.RecordWait+3*time.Second {
			t.Errorf("the start took %s", took)
		}
		if g.a.FolderState() != app.FoldersOff || !strings.Contains(g.ix.inUse.RecordWhy, "no answer") {
			t.Errorf("%v %q", g.a.FolderState(), g.ix.inUse.RecordWhy)
		}
	})
	t.Run("on", func(t *testing.T) {
		f := stepsFixture(t, true)
		hang(t, recordsDir())
		g := f.boot(f.kb).settled()
		if g.a.FolderState() != app.FoldersOn {
			t.Errorf("%v %q", g.a.FolderState(), g.ix.unknown)
		}
	})
}

// Its own record and no choice in INDEX_BASE is not known, always: beside
// a plain index of this library too (INDEX_BASE put back from a copy made
// before it was turned on), which proves nothing. The record stays.
func TestItsOwnRecordWithNoChoiceIsNotKnown(t *testing.T) {
	f := newFixture(t)
	f.build()
	g := f.boot(f.kb)
	rec := config.IndexRecord{Root: f.kb, KBRoot: f.kb, IndexBase: f.base, Tree: filepath.Join(f.place(), "kb")}
	if err := config.WriteIndexRecord(g.a.Cfg.IndexRecords, rec); err != nil {
		t.Fatal(err)
	}
	h := f.boot(f.kb).settled()
	if h.a.FolderState() != app.FoldersNotKnown || !h.ix.inUse.Lost {
		t.Fatalf("beside a plain index: %v %q", h.a.FolderState(), h.ix.unknown)
	}
	if _, ok, _ := config.ReadIndexRecord(h.a.Cfg.IndexRecords, f.kb, f.base); !ok {
		t.Error("the record was removed")
	}
}
