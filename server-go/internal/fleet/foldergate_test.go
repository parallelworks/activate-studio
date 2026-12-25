package fleet

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
)

// A standing agent set up before the shared library followed its folders'
// permissions runs as the Studio's account with no one signed in behind it:
// while the setting is on it is not woken, and says why. With the setting
// off it wakes as before (TestWakeFollowDecide).
func TestStandingAgentsStopWithFolderPermissions(t *testing.T) {
	f, d, _ := stand(t)
	a, err := f.Create(Input{Name: "Watcher", Goal: "Watch.", Every: "manual"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.A.SetFolderState(app.FoldersOn)
	f.Tick(a.ID, "now", true)
	waitFor(t, "the wake-up", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return !f.busy[a.ID] })
	d.mu.Lock()
	n := len(d.created)
	d.mu.Unlock()
	if got := f.Get(a.ID); n != 0 || got.Session != "" || !strings.Contains(got.Note, "folders' permissions") {
		t.Fatalf("woken with the setting on: %d sessions, %+v", n, got)
	}
}

// The fleet looks at the shared library's folder from a poll, with no
// request behind it: with the setting off it sees the newest change there
// and keeps an agent's folder in the library as before; with it on it
// reads nothing there.
func TestFleetReadsNoSharedFolderWithFolderPermissions(t *testing.T) {
	f, _, _ := stand(t)
	root := f.A.Cfg.KBRoot
	os.MkdirAll(filepath.Join(root, "watched"), 0o755)
	os.WriteFile(filepath.Join(root, "watched", "new.md"), []byte("x"), 0o644)
	a := &Agent{ID: "a1", Folder: "agents/fleet/a1"}
	if f.newestMtime("watched") == 0 {
		t.Fatal("setting off: no change seen in the watched folder")
	}
	if _, _, in := f.folder(a); !in {
		t.Fatal("setting off: the agent's folder is not in the library")
	}
	f.A.SetFolderState(app.FoldersOn)
	if got := f.newestMtime("watched"); got != 0 {
		t.Errorf("setting on: the watched folder was read: %v", got)
	}
	if _, abs, in := f.folder(a); in || strings.HasPrefix(abs, root) {
		t.Errorf("setting on: the agent's folder is in the shared library: %s", abs)
	}
	f.A.SetFolderState(app.FoldersNotKnown)
	if got := f.newestMtime("watched"); got != 0 {
		t.Errorf("not known: the watched folder was read: %v", got)
	}
}
