package index

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
)

// The GUFI people run: the Studio's where all may run it; else the copy in
// the place, only once it is made and only while the setting is on; else
// none, with why.
func TestPeopleGufi(t *testing.T) {
	f := newSignedIn(t)
	sys := f.ix.P.GufiBin
	if posixaccess.RunnableByAll(sys) != "" {
		t.Skip("this host's GUFI is not runnable by all")
	}
	if dir, why := f.ix.PeopleGufi(); dir != sys || why != "" {
		t.Errorf("open: %q %q", dir, why)
	}

	shut := t.TempDir()
	passed(shut)
	os.Chmod(shut, 0o700)
	if out, err := exec.Command("cp", "-a", filepath.Dir(sys), filepath.Join(shut, "gufi")).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	f.ix.P.GufiBin = filepath.Join(shut, "gufi", "bin")
	if dir, why := f.ix.PeopleGufi(); dir != "" || !strings.Contains(why, "made beside the index when it is built") {
		t.Errorf("off: %q %q", dir, why)
	}
	place := f.place()
	os.MkdirAll(place, 0o755)
	f.ix.inUse = config.IndexInUse{State: config.IndexOn, Tree: filepath.Join(place, "kb")}
	if dir, why := f.ix.PeopleGufi(); dir != "" || !strings.Contains(why, "no copy") {
		t.Errorf("on, no copy: %q %q", dir, why)
	}
	to := filepath.Join(place, posixaccess.GufiCopyName)
	if _, err := posixaccess.CopyGufi(context.Background(), f.ix.P.GufiBin, to); err != nil {
		t.Fatal(err)
	}
	if dir, why := f.ix.PeopleGufi(); dir != filepath.Join(to, "bin") || why != "" {
		t.Errorf("on, copied: %q %q", dir, why)
	}
	f.ix.inUse.State = config.IndexNotKnown
	if dir, _ := f.ix.PeopleGufi(); dir != "" {
		t.Errorf("not known: %q", dir)
	}
	f.ix.P.GufiBin = ""
	if _, why := f.ix.PeopleGufi(); why != "this Studio has no GUFI" {
		t.Errorf("none: %q", why)
	}
}
