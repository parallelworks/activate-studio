package index

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
)

// The choice lost with INDEX_BASE, while it was on: not known, never off,
// and the library is not opened.
func TestAChoiceLostWithINDEX_BASE(t *testing.T) {
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	for name, lose := range map[string]func(f *fixture){
		"the choice deleted": func(f *fixture) { os.Remove(filepath.Join(f.base, "index-access.json")) },
		"INDEX_BASE emptied": func(f *fixture) {
			entries, _ := os.ReadDir(f.base)
			for _, e := range entries {
				os.RemoveAll(filepath.Join(f.base, e.Name()))
			}
		},
		"INDEX_BASE made again": func(f *fixture) {
			os.RemoveAll(f.base)
			os.MkdirAll(f.base, 0o755)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := stepsFixture(t, true)
			lose(f)
			g := f.boot(f.kb).settled()
			safe(t, g, "lost, started")
			if g.a.FolderState() != app.FoldersNotKnown {
				t.Fatalf("lost: %v", g.a.FolderState())
			}
			if v := g.accessView(); v.State != "notKnown" || !strings.Contains(v.Unknown, "on") {
				t.Errorf("%+v", v)
			}
			g.sync()
			safe(t, g, "lost, synced")
			// Turned off from there: off from the next start, and the
			// record is gone with the choice.
			g.try(false)
			h := f.boot(f.kb).settled()
			safe(t, h, "off, started")
			h = f.boot(f.kb).settled()
			if h.a.FolderState() != app.FoldersOff {
				t.Errorf("off: %v %s", h.a.FolderState(), h.ix.unknown)
			}
			if left, _ := os.ReadDir(recordsDir()); len(left) != 0 && h.hasRecord() {
				t.Errorf("the record is left")
			}
		})
	}
}

// hasRecord is whether a record names this Studio's main folder.
func (f *fixture) hasRecord() bool {
	entries, _ := os.ReadDir(recordsDir())
	for _, e := range entries {
		b, _ := os.ReadFile(filepath.Join(recordsDir(), e.Name()))
		if strings.Contains(string(b), f.kb) {
			return true
		}
	}
	return false
}

// Never on: nothing is written outside INDEX_BASE, and it is off.
func TestNeverOnWritesNoRecord(t *testing.T) {
	f := stepsFixture(t, false)
	g := f.boot(f.kb)
	if g.a.FolderState() != app.FoldersOff || g.hasRecord() {
		t.Errorf("%v %v", g.a.FolderState(), g.hasRecord())
	}
}

// Another Studio's: a record whose INDEX_BASE still has its choice is
// another Studio on the same folder, and this one is off.
func TestAnotherStudiosRecord(t *testing.T) {
	f := stepsFixture(t, true)
	other := *f
	other.base = filepath.Join(t.TempDir(), "other-base")
	os.MkdirAll(other.base, 0o755)
	g := other.boot(f.kb)
	if g.a.FolderState() != app.FoldersOff {
		t.Errorf("another Studio: %v %s", g.a.FolderState(), g.ix.unknown)
	}
}

// A record that cannot be written: turning it on is refused, with why.
func TestARecordThatCannotBeWritten(t *testing.T) {
	f := stepsFixture(t, false)
	g := f.boot(f.kb)
	top := filepath.Dir(recordsDir())
	os.MkdirAll(top, 0o755)
	os.RemoveAll(recordsDir())
	os.Chmod(top, 0o500)
	defer os.Chmod(top, 0o755)
	code, _, raw := g.do("POST", "/api/index/access", map[string]any{"on": true, "place": g.place(), "confirm": true})
	if code == 200 || !strings.Contains(raw, "record") {
		t.Fatalf("%d %s", code, raw)
	}
	if _, err := os.Stat(filepath.Join(f.base, "index-access.json")); err == nil {
		t.Error("the choice is saved")
	}
}

// STUDIO_FOLDER_PERMISSIONS=required: off is never the answer until an
// administrator turns it off on the page, and the page says the launch
// asks for it.
func TestRequiredAtLaunch(t *testing.T) {
	testEnv["STUDIO_FOLDER_PERMISSIONS"] = "required"
	defer delete(testEnv, "STUDIO_FOLDER_PERMISSIONS")
	// Launched so: nothing is built before an administrator chooses.
	f := newSignedIn(t)
	passed(filepath.Dir(f.kb))
	os.Chmod(f.kb, 0o755)
	write(t, filepath.Join(f.kb, "open", "secret.md"), "qzjvsecret\n")
	os.Chmod(filepath.Join(f.kb, "open", "secret.md"), 0o600)
	g := f.boot(f.kb).settled()
	if g.a.FolderState() != app.FoldersNotKnown {
		t.Fatalf("required, never chosen: %v", g.a.FolderState())
	}
	if v := g.accessView(); !v.Required {
		t.Errorf("the page does not say the launch asks for it: %+v", v)
	}
	safe(t, g, "required, started")
	// On straight from there.
	g.try(true)
	h := f.boot(f.kb).settled()
	if h.a.FolderState() != app.FoldersOn {
		t.Fatalf("turned on: %v %s", h.a.FolderState(), h.ix.unknown)
	}
	h.try(false)
	h = f.boot(f.kb).settled()
	h = f.boot(f.kb).settled()
	if h.a.FolderState() != app.FoldersOff {
		t.Errorf("turned off on the page: %v %s", h.a.FolderState(), h.ix.unknown)
	}
	// Another main folder is never chosen: not known.
	other := filepath.Join(filepath.Dir(f.kb), "other")
	write(t, filepath.Join(other, "o.md"), "o\n")
	if o := f.boot(other); o.a.FolderState() != app.FoldersNotKnown {
		t.Errorf("another folder, required: %v", o.a.FolderState())
	}
}

// A library that moved is not another library: the same KB_ROOT leading
// elsewhere, or a chosen folder that no longer exists, is not known; the
// page builds it again for the folder it is in now.
func TestAMovedLibrary(t *testing.T) {
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	// The library behind a link, protected.
	setup := func(t *testing.T) (*fixture, string, string) {
		f := stepsFixture(t, false)
		top := filepath.Dir(f.kb)
		os.Mkdir(filepath.Join(top, "vol1"), 0o755)
		os.Rename(f.kb, filepath.Join(top, "vol1", "kb"))
		os.Symlink(filepath.Join(top, "vol1"), filepath.Join(top, "by"))
		h := *f
		h.kb = filepath.Join(top, "by", "kb")
		g := h.boot(h.kb)
		if j, err := g.ix.StartBuild(); err == nil {
			g.finished(j.ID)
		}
		g.switchAccess(true, filepath.Join(top, "index-place"))
		g = g.boot(h.kb)
		if g.a.FolderState() != app.FoldersOn {
			t.Fatalf("not on: %s", g.ix.unknown)
		}
		return g, top, filepath.Join(top, "index-place")
	}
	t.Run("the link pointed at where it moved", func(t *testing.T) {
		g, top, place := setup(t)
		inUse := g.a.FolderInUse()
		os.Rename(filepath.Join(top, "vol1"), filepath.Join(top, "vol2"))
		os.Remove(filepath.Join(top, "by"))
		os.Symlink(filepath.Join(top, "vol2"), filepath.Join(top, "by"))
		h := g.boot(g.kb).settled()
		if h.a.FolderState() != app.FoldersNotKnown {
			t.Fatalf("moved: %v", h.a.FolderState())
		}
		safe(t, h, "moved")
		if v := h.accessView(); v.MovedFrom == "" {
			t.Errorf("the page does not offer the same library, moved: %+v", v)
		}
		// The same library, moved: first the check turning it on shows,
		// and nothing changes; then built again for where it is.
		code, body, raw := h.do("POST", "/api/index/access", map[string]any{"moved": true})
		check, _ := body["check"].(map[string]any)
		if code != 200 || check == nil || check["tree"] == "" || !strings.HasPrefix(check["place"].(string), place) || check["reached"] == "" {
			t.Fatalf("asked first, no check: %d %s", code, raw)
		}
		if h.ix.Running() || exists(check["tree"].(string)) {
			t.Fatal("asked first, and something began")
		}
		code, body, raw = h.do("POST", "/api/index/access", map[string]any{"moved": true, "confirm": true})
		if code != 200 {
			t.Fatalf("%d %s", code, raw)
		}
		if j := h.finished(int(body["job"].(map[string]any)["id"].(float64))); j.State != "done" {
			t.Fatal(*j.Error)
		}
		k := h.boot(h.kb).settled()
		if k.a.FolderState() != app.FoldersOn || !strings.HasPrefix(k.ix.P.GufiIndex, place) {
			t.Fatalf("built again: %v %s %s", k.a.FolderState(), k.ix.P.GufiIndex, k.ix.unknown)
		}
		safe(t, k, "built again")
		// In use since the start that first put it in use, before the move.
		if inUse == "" || k.a.FolderInUse() != inUse || readAccess(t, k.base).InUse != inUse {
			t.Errorf("in use since: %q, then %q", inUse, k.a.FolderInUse())
		}
	})
	t.Run("the same KB_ROOT leading to another folder", func(t *testing.T) {
		g, top, _ := setup(t)
		os.MkdirAll(filepath.Join(top, "vol3", "kb"), 0o755)
		write(t, filepath.Join(top, "vol3", "kb", "x.md"), "x\n")
		os.Remove(filepath.Join(top, "by"))
		os.Symlink(filepath.Join(top, "vol3"), filepath.Join(top, "by"))
		h := g.boot(g.kb).settled()
		if h.a.FolderState() != app.FoldersNotKnown {
			t.Fatalf("elsewhere: %v", h.a.FolderState())
		}
		safe(t, h, "elsewhere")
	})
	t.Run("renamed, and KB_ROOT with it", func(t *testing.T) {
		g, top, _ := setup(t)
		os.Rename(filepath.Join(top, "vol1"), filepath.Join(top, "vol9"))
		h := g.boot(filepath.Join(top, "vol9", "kb")).settled()
		if h.a.FolderState() != app.FoldersNotKnown {
			t.Fatalf("renamed: %v", h.a.FolderState())
		}
		safe(t, h, "renamed")
	})
	t.Run("another KB_ROOT, the chosen folder still there", func(t *testing.T) {
		g, top, _ := setup(t)
		other := filepath.Join(top, "other")
		write(t, filepath.Join(other, "o.md"), "o\n")
		h := g.boot(other).settled()
		if h.a.FolderState() != app.FoldersOff || h.accessView().Other == nil {
			t.Fatalf("another library: %v %+v", h.a.FolderState(), h.accessView())
		}
	})
	// Started with another KB_ROOT, the library open to everyone: the
	// folders' permissions, back with their folder, are in use from the
	// start that puts them in use again, never from before the time it
	// was open. Back at the same place, and moved with the move confirmed.
	openMeanwhile := func(t *testing.T, g *fixture, top string) string {
		t.Helper()
		first := g.a.FolderInUse()
		other := filepath.Join(top, "other")
		write(t, filepath.Join(other, "o.md"), "o\n")
		h := g.boot(other).settled()
		if h.a.FolderState() != app.FoldersOff || readAccess(t, h.base).InUse != "" || h.a.FolderInUse() != "" {
			t.Fatalf("another KB_ROOT, open: %v %q %q", h.a.FolderState(), readAccess(t, h.base).InUse, h.a.FolderInUse())
		}
		return first
	}
	inUseAgain := func(t *testing.T, k *fixture, first string) {
		t.Helper()
		got := readAccess(t, k.base).InUse
		if k.a.FolderState() != app.FoldersOn || got == "" || got <= first || k.a.FolderInUse() != got || got != k.ix.processStart() {
			t.Errorf("in use again: %v %q (first %q, this start %q)", k.a.FolderState(), got, first, k.ix.processStart())
		}
	}
	t.Run("another KB_ROOT, then back", func(t *testing.T) {
		g, top, _ := setup(t)
		first := openMeanwhile(t, g, top)
		inUseAgain(t, g.boot(g.kb).settled(), first)
	})
	t.Run("another KB_ROOT, then the library moved", func(t *testing.T) {
		g, top, _ := setup(t)
		first := openMeanwhile(t, g, top)
		os.Rename(filepath.Join(top, "vol1"), filepath.Join(top, "vol2"))
		os.Remove(filepath.Join(top, "by"))
		os.Symlink(filepath.Join(top, "vol2"), filepath.Join(top, "by"))
		h := g.boot(g.kb).settled()
		if h.a.FolderState() != app.FoldersNotKnown {
			t.Fatalf("moved: %v", h.a.FolderState())
		}
		code, body, raw := h.do("POST", "/api/index/access", map[string]any{"moved": true, "confirm": true})
		if code != 200 {
			t.Fatalf("%d %s", code, raw)
		}
		if j := h.finished(int(body["job"].(map[string]any)["id"].(float64))); j.State != "done" {
			t.Fatal(*j.Error)
		}
		inUseAgain(t, h.boot(h.kb).settled(), first)
	})
}

// The choice lost, and the library renamed with KB_ROOT: its record is
// still found, by the folder itself, and it is not known, not off.
func TestAChoiceLostAndTheLibraryRenamed(t *testing.T) {
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	f := stepsFixture(t, true)
	os.Remove(filepath.Join(f.base, "index-access.json"))
	renamed := f.kb + "-renamed"
	if err := os.Rename(f.kb, renamed); err != nil {
		t.Fatal(err)
	}
	g := f.boot(renamed).settled()
	safe(t, g, "lost and renamed, started")
	if g.a.FolderState() != app.FoldersNotKnown || !g.ix.inUse.Lost {
		t.Fatalf("lost and renamed: %v %+v", g.a.FolderState(), g.ix.inUse)
	}
	// Another folder made where it was, with the same KB_ROOT, is another
	// main folder: the record, of the folder as it was, is another's, and
	// it is off, with the line.
	write(t, filepath.Join(f.kb, "new.md"), "x\n")
	if h := f.boot(f.kb).settled(); h.a.FolderState() != app.FoldersOff || len(h.accessView().Elsewhere) != 1 {
		t.Errorf("the same KB_ROOT leading to a new folder: %v %v", h.a.FolderState(), h.accessView().Elsewhere)
	}
}

// The setting lost, and turned on again in the place it had: built beside
// the tree the record names, closed until it is in use, which removes the
// old one.
func TestTheLostSettingTurnedOnAgain(t *testing.T) {
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	f := stepsFixture(t, true)
	old := filepath.Join(f.place(), "kb")
	os.Remove(filepath.Join(f.base, "index-access.json"))
	g := f.boot(f.kb).settled()
	if v := g.accessView(); !v.Lost || !v.CanTurnOn {
		t.Fatalf("%+v", v)
	}
	g.try(true)
	if v := g.accessView(); !v.On {
		t.Fatalf("not turned on: %+v", v)
	}
	safe(t, g, "turned on again")
	h := f.boot(f.kb).settled()
	if h.a.FolderState() != app.FoldersOn || h.ix.P.GufiIndex == old {
		t.Fatalf("next start: %v %s", h.a.FolderState(), h.ix.P.GufiIndex)
	}
	safe(t, h, "next start")
	if exists(old) {
		t.Errorf("the tree of the setting that was lost is left")
	}
	if !h.hasRecord() {
		t.Error("no record of the setting turned on again")
	}
}
