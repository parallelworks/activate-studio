package index

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
)

// The GUFI people run: the Studio's where all may run it; else, while it
// is on, the copy beside the index once it is made and in step, found by
// the start (gufiAtStart, bringGufi); else none, with why.
func TestPeopleGufi(t *testing.T) {
	f := newSignedIn(t)
	sys := f.ix.P.GufiBin
	if posixaccess.RunnableByAll(sys) != "" {
		t.Skip("this host's GUFI is not runnable by all")
	}
	if dir, why := f.ix.PeopleGufi(); dir != sys || why != "" {
		t.Errorf("open: %q %q", dir, why)
	}
	// On, in a process that does not keep the index, so whose start never
	// looked: the Studio's own, which every account may run.
	f.ix.protected = true
	if dir, why := f.ix.PeopleGufi(); dir != sys || why != "" {
		t.Errorf("on, in a process that does not keep the index: %q %q", dir, why)
	}
	f.ix.protected = false
	f.ix.people.Store(nil)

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
	f.ix.protected, f.ix.P.GufiIndex = true, filepath.Join(place, "kb")
	if dir, why := f.ix.PeopleGufi(); dir != "" || why != gufiMaking {
		t.Errorf("on, before the start looked, no copy: %q %q", dir, why)
	}
	f.ix.gufiAtStart()
	if dir, why := f.ix.PeopleGufi(); dir != "" || why != gufiMaking {
		t.Errorf("on, no copy: %q %q", dir, why)
	}
	to := filepath.Join(place, posixaccess.GufiCopyName)
	f.ix.bringGufi(context.Background())
	if dir, why := f.ix.PeopleGufi(); dir != filepath.Join(to, "bin") || why != "" {
		t.Errorf("on, copied: %q %q", dir, why)
	}
	// Made by another process meanwhile: found when asked, whether this
	// one's start looked before or never did.
	for _, st := range []*gufiState{{why: gufiMaking}, nil} {
		f.ix.people.Store(st)
		if dir, _ := f.ix.PeopleGufi(); dir != filepath.Join(to, "bin") {
			t.Errorf("made meanwhile (%v): %q", st, dir)
		}
	}
	f.ix.P.GufiBin = ""
	if _, why := f.ix.PeopleGufi(); why != "this Studio has no GUFI" {
		t.Errorf("none: %q", why)
	}
}
