package index

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
)

// A place whose disk comes late: not known, the page says to restart once
// its disk is there and can check again; turned off meanwhile, the tree
// there is closed and removed when the disk is back, not left open.
func TestAPlaceWhoseDiskComesLate(t *testing.T) {
	if _, err := exec.LookPath("getfacl"); err != nil {
		t.Skip(err)
	}
	f := stepsFixture(t, true)
	pl := f.place()
	away := func() { os.Rename(pl, pl+"-away"); os.Mkdir(pl, 0o755) }
	back := func() { os.Remove(pl); os.Rename(pl+"-away", pl) }
	away()
	g := f.boot(f.kb).settled()
	if g.a.FolderState() != app.FoldersNotKnown {
		t.Fatalf("away: %v", g.a.FolderState())
	}
	if v := g.accessView(); !v.PlaceMissing {
		t.Errorf("the page does not say its disk may not be there: %+v", v)
	}
	code, body, raw := g.do("POST", "/api/index/access", map[string]any{"recheck": true})
	if code != 200 || body["recheck"].(map[string]any)["state"] != "notKnown" {
		t.Errorf("checked again, away: %d %s", code, raw)
	}
	back()
	code, body, raw = g.do("POST", "/api/index/access", map[string]any{"recheck": true})
	if code != 200 || body["recheck"].(map[string]any)["state"] != "on" {
		t.Errorf("checked again, back: %d %s", code, raw)
	}
	h := f.boot(f.kb).settled()
	if h.a.FolderState() != app.FoldersOn {
		t.Fatalf("back: %v %s", h.a.FolderState(), h.ix.unknown)
	}

	// Turned off while its disk is away.
	away()
	g = f.boot(f.kb).settled()
	g.try(false)
	g = f.boot(f.kb).settled()
	g = f.boot(f.kb).settled()
	back()
	h = f.boot(f.kb).settled()
	tree := filepath.Join(pl, "kb")
	if exists(tree) {
		if got := access(t, tree); got != closed {
			t.Errorf("the tree left at the place is open: %s", got)
		}
	}
	h = f.boot(f.kb).settled()
	if exists(tree) {
		t.Errorf("the tree left at the place is not removed once its disk is back")
	}
	if a := readAccess(t, f.base); a.Leftover != "" {
		t.Errorf("the choice still names the tree removed: %+v", a)
	}
	if h.a.FolderState() != app.FoldersOff {
		t.Errorf("off: %v %s", h.a.FolderState(), h.ix.unknown)
	}
}

// A place whose parent is not there is refused; the check says which file
// system a place is on.
func TestAPlaceNotThere(t *testing.T) {
	f := stepsFixture(t, false)
	code, _, raw := f.do("POST", "/api/index/access", map[string]any{"on": true, "place": filepath.Join(f.place(), "not", "mounted")})
	if code != 400 || !strings.Contains(raw, "not there") {
		t.Errorf("%d %s", code, raw)
	}
	os.MkdirAll(f.place(), 0o755)
	code, body, raw := f.do("POST", "/api/index/access", map[string]any{"on": true, "place": filepath.Join(f.place(), "ix")})
	if code != 200 || body["check"].(map[string]any)["fileSystem"] == nil {
		t.Errorf("%d %s", code, raw)
	}
}
