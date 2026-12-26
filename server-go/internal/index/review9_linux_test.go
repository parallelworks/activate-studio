package index

import (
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

// standInDisk has config.DiskOf name the disk of each folder by fn, given
// what it would name; undone at the end of the test.
func standInDisk(t *testing.T, fn func(dir string, d config.DiskID) config.DiskID) {
	was := config.DiskOf
	t.Cleanup(func() { config.DiskOf = was })
	config.DiskOf = func(dir string) config.DiskID { return fn(dir, was(dir)) }
}

// standInMount has mountOf say INDEX_BASE is mounted at point.
func standInMount(t *testing.T, point string) {
	was := mountOf
	t.Cleanup(func() { mountOf = was })
	mountOf = func(dir string) (posixaccess.Mount, bool) {
		return posixaccess.Mount{Kind: "ext4", Source: "/dev/sdb1", Point: point}, true
	}
}

const openToAll = "Everyone who signs in can open the library now."

// D1. On, with INDEX_BASE on a disk of its own; a start before that disk is
// mounted, the path an empty folder on the disk below. It cannot be told
// from a second Studio at the path, so it is off by the rule, but not in
// silence: the warning first on the card, the record kept.
func TestD1INDEX_BASEsDiskLate(t *testing.T) {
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
	if g := f.boot(f.kb).settled(); g.a.FolderState() != app.FoldersOn {
		t.Fatalf("on: %v %q", g.a.FolderState(), g.ix.unknown)
	}
	mounted = false
	os.Rename(f.base, f.base+"-disk")
	os.MkdirAll(f.base, 0o755)
	g := f.boot(f.kb).settled()
	if g.a.FolderState() != app.FoldersOff || g.ix.inUse.Lost {
		t.Fatalf("before the disk is mounted: %v %q", g.a.FolderState(), g.ix.unknown)
	}
	v := g.accessView()
	if len(v.DiskGone) != 1 || !strings.Contains(v.DiskGone[0], openToAll) || !strings.Contains(v.DiskGone[0], "stop the Studio until the disk is there, then mount it and start the Studio") || len(v.Elsewhere) != 0 {
		t.Errorf("the card: warning %q, lines %q", v.DiskGone, v.Elsewhere)
	}
	if !f.hasRecord() {
		t.Error("the record was removed")
	}
	// The disk back over the folder below, which the start without it
	// wrote in: its own record again, and on.
	os.RemoveAll(f.base)
	os.Rename(f.base+"-disk", f.base)
	mounted = true
	if g := f.boot(f.kb).settled(); g.a.FolderState() != app.FoldersOn {
		t.Errorf("the disk back: %v %q", g.a.FolderState(), g.ix.unknown)
	}
}

// B. Turning it on where INDEX_BASE is on a disk of its own asks a second
// yes that says what a start without that disk does; launched with
// required, it does not.
func TestTurningItOnWhereINDEX_BASEHasItsOwnDisk(t *testing.T) {
	for _, required := range []bool{false, true} {
		os.RemoveAll(recordsDir())
		var g *fixture
		if required {
			testEnv["STUDIO_FOLDER_PERMISSIONS"] = "required"
			g = newSignedIn(t)
			passed(filepath.Dir(g.kb))
			os.Chmod(g.kb, 0o755)
			write(t, filepath.Join(g.kb, "open", "note.md"), "qzjvopen\n")
			g = g.boot(g.kb).settled()
		} else {
			s := stepsFixture(t, false)
			g = s.boot(s.kb).settled()
		}
		standInMount(t, "/data")
		code, body, raw := g.do("POST", "/api/index/access", map[string]any{"on": true, "place": g.place()})
		check, _ := body["check"].(map[string]any)
		mount, _ := check["mount"].(string)
		if code != 200 || required != (mount == "") {
			t.Errorf("required %v, the check: %d %s", required, code, raw)
		}
		code, body, raw = g.do("POST", "/api/index/access", map[string]any{"on": true, "place": g.place(), "confirm": true})
		switch {
		case required && code != 200:
			t.Errorf("required, one yes: %d %s", code, raw)
		case !required && (code != 409 || !strings.Contains(raw, "A start without that disk cannot tell the setting was on, so everyone who signs in opens the whole library") || !strings.Contains(raw, "Confirm again")):
			t.Errorf("one yes: %d %s", code, raw)
		case !required:
			if exists(filepath.Join(g.base, "index-access.json")) {
				t.Error("one yes saved the choice")
			}
			code, body, raw = g.do("POST", "/api/index/access", map[string]any{"on": true, "place": g.place(), "confirm": true, "confirmMount": true})
			if code != 200 {
				t.Errorf("two: %d %s", code, raw)
			}
		}
		if j, ok := body["job"].(map[string]any); ok {
			g.finished(int(j["id"].(float64)))
		}
		delete(testEnv, "STUDIO_FOLDER_PERMISSIONS")
		mountOf = posixaccess.MountOf
	}
}

// D2. Never on: host B made from the same disk image as host A, with one
// home and one library over NFS, INDEX_BASE on each one's root disk at one
// path. The top folders of the two root disks are the same (an image's);
// /etc/machine-id tells them apart, and B is off, with the warning. Where
// the image was cloned with its machine id, nothing tells them apart: B
// is not known (the limit, in ACCESS-CONTROL.md).
func TestTwoHostsFromOneImage(t *testing.T) {
	for _, bID := range []string{"machine-b", "machine-a"} {
		os.RemoveAll(recordsDir())
		machine := "machine-a"
		// INDEX_BASE on each one's root disk; the library over NFS, which
		// the machine id is not looked at for.
		standInDisk(t, func(dir string, d config.DiskID) config.DiskID {
			if filepath.Base(dir) == "ix" {
				d.Machine = machine
			}
			return d
		})
		f := stepsFixture(t, true)
		editRecords(t, func(r *config.IndexRecord) { r.Host = "host-a" })
		os.Rename(f.base, f.base+"-A")
		os.MkdirAll(f.base, 0o755)
		machine = bID
		g := f.boot(f.kb).settled()
		v := g.accessView()
		if bID == "machine-b" {
			if g.a.FolderState() != app.FoldersOff || len(v.DiskGone) != 1 || !strings.Contains(v.DiskGone[0], "on host-a") {
				t.Errorf("host B: %v, warning %q, lines %q", g.a.FolderState(), v.DiskGone, v.Elsewhere)
			}
			if recordCount() != 1 {
				t.Error("host A's record was removed")
			}
		} else if g.a.FolderState() != app.FoldersNotKnown || !g.ix.inUse.Lost {
			t.Errorf("one machine id: %v %q", g.a.FolderState(), g.ix.unknown)
		}
	}
}

// D4. The tree in use replaced while the Studio runs by a copy without its
// mark (one that leaves dot files out): not known at the next sync, the
// tree closed, nothing written over it, and the next start builds it
// whole.
func TestD4ACopyWithoutItsMarkWhileRunning(t *testing.T) {
	os.RemoveAll(recordsDir())
	f := stepsFixture(t, false)
	p := v4plan(f)
	f.build()
	f.switchAccess(true, "")
	g := f.boot(f.kb).settled()
	g.sync()
	tree := g.ix.P.GufiIndex
	cpTree(t, tree, tree+"-copy")
	os.Remove(filepath.Join(tree+"-copy", config.IndexMarkName))
	time.Sleep(1100 * time.Millisecond)
	os.Chmod(p, 0o600)
	g.sync()
	seal, _ := os.ReadFile(filepath.Join(f.base, config.IndexSealName))
	os.RemoveAll(tree)
	cpTree(t, tree+"-copy", tree)
	g.sync()
	if g.a.FolderState() != app.FoldersNotKnown || modeOf(tree) != "drwx------" {
		t.Errorf("put back without its mark, one sync: %v, the tree %s", g.a.FolderState(), modeOf(tree))
	}
	if o := openText(t, tree, "qzjvplan"); len(o) != 0 {
		t.Errorf("open: %v", o)
	}
	if now, _ := os.ReadFile(filepath.Join(f.base, config.IndexSealName)); string(now) != string(seal) {
		t.Error("a state was written over it")
	}
	h := f.boot(f.kb).settled()
	if h.a.FolderState() == app.FoldersOn && !h.ix.inUse.Rebuild {
		t.Errorf("the next start took it: %v", h.a.FolderState())
	}
	h = f.boot(f.kb).settled()
	h.sync()
	if o := openText(t, h.ix.P.GufiIndex, "qzjvplan"); len(o) != 0 {
		t.Errorf("built whole: open %v", o)
	}
}

// D4, a mark that cannot be read for a moment (a rename half seen): read
// again, and on.
func TestAMarkUnreadableForAMoment(t *testing.T) {
	os.RemoveAll(recordsDir())
	f := stepsFixture(t, true)
	g := f.boot(f.kb).settled()
	mark := filepath.Join(g.ix.P.GufiIndex, config.IndexMarkName)
	b, _ := os.ReadFile(mark)
	os.WriteFile(mark, []byte("{"), 0o600)
	go func() {
		time.Sleep(50 * time.Millisecond)
		os.WriteFile(mark, b, 0o600)
	}()
	write(t, filepath.Join(f.kb, "open", "y.md"), "y\n")
	g.sync()
	if g.a.FolderState() != app.FoldersOn {
		t.Errorf("a mark unreadable for a moment: %v %q", g.a.FolderState(), g.ix.unknown)
	}
	os.WriteFile(mark, []byte("{"), 0o600)
	write(t, filepath.Join(f.kb, "open", "z.md"), "z\n")
	g.sync()
	if g.a.FolderState() != app.FoldersNotKnown {
		t.Errorf("a mark that stays unreadable: %v", g.a.FolderState())
	}
}

// D6. On, with INDEX_BASE and the library on one file server, renamed
// twice: the choice decides, on; the records under the old names are
// another's, a line each, without "turn it on again" as there is a choice
// here. Off: the same, and they are kept. Renamed with the choice lost at
// once: off, with the line that offers to turn it on again; not the
// warning, as the main folder's disk is renamed too.
func TestD6TheFileServerRenamed(t *testing.T) {
	os.RemoveAll(recordsDir())
	src := "nfs:one:/x"
	standInDisk(t, func(string, config.DiskID) config.DiskID { return config.DiskID{Source: src} })
	f := stepsFixture(t, true)
	f.boot(f.kb).settled()
	src = "nfs:two:/x"
	f.boot(f.kb).settled()
	src = "nfs:three:/x"
	g := f.boot(f.kb).settled()
	v := g.accessView()
	if g.a.FolderState() != app.FoldersOn || len(v.Elsewhere) != 2 || len(v.DiskGone) != 0 {
		t.Fatalf("renamed twice: %v, lines %q, warning %q", g.a.FolderState(), v.Elsewhere, v.DiskGone)
	}
	for _, l := range v.Elsewhere {
		if strings.Contains(l, "turn it on again") {
			t.Errorf("with a choice here: %q", l)
		}
	}
	g.try(false)
	f.boot(f.kb).settled()
	g = f.boot(f.kb).settled()
	if v := g.accessView(); g.a.FolderState() != app.FoldersOff || len(v.Elsewhere) != 2 || len(v.DiskGone) != 0 {
		t.Errorf("off: %v, lines %q, warning %q", g.a.FolderState(), v.Elsewhere, v.DiskGone)
	}
	if recordCount() != 2 {
		t.Errorf("records left: %d", recordCount())
	}
	os.RemoveAll(recordsDir())
	src = "nfs:one:/x"
	f = stepsFixture(t, true)
	f.boot(f.kb).settled()
	src = "nfs:two:/x"
	os.Remove(filepath.Join(f.base, "index-access.json"))
	g = f.boot(f.kb).settled()
	if v := g.accessView(); g.a.FolderState() != app.FoldersOff || len(v.DiskGone) != 0 || len(v.Elsewhere) != 1 || !strings.HasSuffix(v.Elsewhere[0], "If that was this Studio, turn it on again.") {
		t.Errorf("renamed and the choice lost: %v, warning %q, lines %q", g.a.FolderState(), v.DiskGone, v.Elsewhere)
	}
}

// D7. Moved by a copy without its permissions, where only files were
// narrower than their folders: the check counts them, says so first, and
// building it again needs the second yes.
func TestD7MovedWhereOnlyFilesWereNarrower(t *testing.T) {
	os.RemoveAll(recordsDir())
	f := stepsFixture(t, false)
	filepath.WalkDir(f.kb, func(p string, d os.DirEntry, _ error) error {
		if d.IsDir() {
			os.Chmod(p, 0o755)
		}
		return nil
	})
	f.build()
	f.switchAccess(true, "")
	f.boot(f.kb).settled()
	to := filepath.Join(filepath.Dir(f.kb), "new", "kb")
	os.MkdirAll(filepath.Dir(to), 0o755)
	if b, err := exec.Command("cp", "-r", "--no-preserve=mode", f.kb, to).CombinedOutput(); err != nil {
		t.Fatalf("%s", b)
	}
	os.RemoveAll(f.kb)
	h := *f
	h.kb = to
	g := h.boot(h.kb).settled()
	code, body, raw := g.do("POST", "/api/index/access", map[string]any{"moved": true})
	c, _ := body["check"].(map[string]any)
	if code != 200 || c["closedBefore"] != float64(0) || c["narrowBefore"] != float64(1) || c["narrowNow"] != float64(0) || !strings.Contains(raw, "kept 0 folders and 1 files") {
		t.Errorf("the check: %d %s", code, raw)
	}
	code, _, raw = g.do("POST", "/api/index/access", map[string]any{"moved": true, "confirm": true})
	if code != 409 || g.Running() {
		t.Errorf("one yes: %d %s", code, raw)
	}
}
