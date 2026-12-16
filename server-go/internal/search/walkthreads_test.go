package search

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func tree(t *testing.T, folders int) string {
	t.Helper()
	root := t.TempDir()
	grow(t, root, folders)
	return root
}

// grow makes root a tree of folders folders: itself and one level below.
func grow(t *testing.T, root string, folders int) {
	t.Helper()
	for i := 1; i < folders; i++ {
		if err := os.MkdirAll(filepath.Join(root, fmt.Sprintf("d%d", i)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWalkThreadsFollowRootOfFolderCount(t *testing.T) {
	most := localThreads()
	if got := walkThreads([]string{tree(t, 1)}); got != 1 {
		t.Errorf("one folder: %d threads, want 1", got)
	}
	nested := t.TempDir()
	for _, d := range []string{"a/b/c", "a/d", "e"} {
		if err := os.MkdirAll(filepath.Join(nested, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(nested, "a", "db.db"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := treeFolders(nested, math.MaxInt); got != 6 {
		t.Fatalf("counted %d folders, want 6", got)
	}
	if got, want := walkThreads([]string{tree(t, 10)}), min(most, 4); got != want {
		t.Errorf("10 folders: %d threads, want %d", got, want)
	}
	if got, want := walkThreads([]string{tree(t, 5), tree(t, 5)}), min(most, 4); got != want {
		t.Errorf("two roots of 5 folders: %d threads, want %d", got, want)
	}
	if got := walkThreads([]string{tree(t, most*most)}); got != most {
		t.Errorf("%d folders: %d threads, want all %d", most*most, got, most)
	}
	if got := walkThreads([]string{filepath.Join(t.TempDir(), "gone")}); got != 1 {
		t.Errorf("missing root: %d threads, want 1", got)
	}
}

func TestSmallTreeIsCountedAgainAfterItGrows(t *testing.T) {
	most := localThreads()
	if most < 2 {
		t.Skip("one core: every walk gets one thread")
	}
	root := tree(t, 1)
	if got := walkThreads([]string{root}); got != 1 {
		t.Fatalf("one folder: %d threads, want 1", got)
	}
	grow(t, root, most*most)
	if got := walkThreads([]string{root}); got != most {
		t.Errorf("after growing to %d folders: %d threads, want %d", most*most, got, most)
	}
}
