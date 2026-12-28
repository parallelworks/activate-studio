package libapi

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/transfers"
)

// A copy library whose location's folder has no files, most likely a
// drive not connected there, keeps its copy and its index: a look, timed
// or asked for, sends and deletes nothing, and the copy's state says so
// with the files kept. Update now asked to empty it ({"empty": true}, once
// the card asked) does. Back with files, the next look follows them.
func TestACopyWhoseLocationIsEmptyIsKept(t *testing.T) {
	f := newBuildFixture(t)
	saved := copyKinds
	copyKinds = append(slices.Clone(copyKinds), transfers.KindComputer)
	t.Cleanup(func() { copyKinds = saved })
	share := filepath.Join(f.dir, "Downloads", "share")
	put(t, filepath.Join(share, "intro.md"), "# Introduction\nThe zanzibar turbine study.\n")
	put(t, filepath.Join(share, "data", "runs.csv"), "a,b\n2,3\n")
	code, b := f.call("POST", "/api/libraries/copy", map[string]any{"location": "computer:Downloads", "path": "share", "every": 0, "depth": "text"})
	if code != 200 {
		t.Fatalf("add: %d %v", code, b)
	}
	id := b["library"].(map[string]any)["id"].(string)
	f.waitReady(id)
	copyDir := filepath.Join(f.base, "libraries", id, "files")

	// The drive at the location goes: its folder is there and empty.
	if err := os.Rename(share, share+"-away"); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(share, ".DS_Store"), "finder")
	f.s.builds.update(context.Background(), id, false)
	co := f.library(id)["copyOf"].(map[string]any)
	if co["sourceEmpty"] != true || co["kept"] != float64(2) || co["error"] != nil {
		t.Fatalf("after a look: %v", co)
	}
	if _, err := os.Stat(filepath.Join(copyDir, "intro.md")); err != nil {
		t.Fatal("the copy lost intro.md")
	}
	want(t, "the index kept", f.hits("zanzibar", id), []string{"intro.md"})

	// Update now without the question's yes: the same.
	look := func(body map[string]any) {
		t.Helper()
		if code, b := f.call("POST", "/api/libraries/"+id+"/update", body); code != 200 || b["started"] != true {
			t.Fatalf("update now: %d %v", code, b)
		}
		for end := time.Now().Add(20 * time.Second); f.library(id)["copyOf"].(map[string]any)["looking"] == true; time.Sleep(50 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("the look never ended")
			}
		}
		f.waitReady(id)
	}
	look(nil)
	if _, err := os.Stat(filepath.Join(copyDir, "intro.md")); err != nil || f.library(id)["copyOf"].(map[string]any)["sourceEmpty"] != true {
		t.Fatal("Update now emptied the copy without being asked to")
	}
	// Asked to empty it.
	look(map[string]any{"empty": true})
	if _, err := os.Stat(filepath.Join(copyDir, "intro.md")); err == nil {
		t.Fatal("Update now asked to empty the copy kept intro.md")
	}
	if co := f.library(id)["copyOf"].(map[string]any); co["sourceEmpty"] != nil || co["deleted"] != float64(2) {
		t.Fatalf("after emptying: %v", co)
	}
	want(t, "the index emptied", f.hits("zanzibar", id), nil)

	// Back with files: copied again.
	os.RemoveAll(share)
	os.Rename(share+"-away", share)
	f.s.builds.update(context.Background(), id, false)
	want(t, "back", f.hits("zanzibar", id), []string{"intro.md"})
}
