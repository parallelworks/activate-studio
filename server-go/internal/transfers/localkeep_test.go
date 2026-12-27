package transfers

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A library built here that is written here (Keep, Refuse): a move never
// takes out what holds another library's folder or the library's own,
// a sync never deletes in it, and nothing is written in an app's store.
func TestALocalLibraryKeepsItsFolders(t *testing.T) {
	dir := t.TempDir()
	wide, other := filepath.Join(dir, "wide"), filepath.Join(dir, "other")
	write(t, filepath.Join(wide, "inner", "a.txt"), "a")
	write(t, filepath.Join(wide, "store", "s.txt"), "s")
	write(t, filepath.Join(wide, "plain", "p.txt"), "p")
	write(t, filepath.Join(other, "o.txt"), "o")
	os.MkdirAll(filepath.Join(other, "store"), 0o755)
	keep := func(rel string, own bool) string {
		switch {
		case own && rel == "":
			return "own folder"
		case rel == "" || rel == "inner":
			return "holds a library"
		}
		return ""
	}
	refuse := func(abs string) string {
		if strings.Contains(abs, string(filepath.Separator)+"store") {
			return "an app's store"
		}
		return ""
	}
	s := New(Deps{IndexBase: filepath.Join(dir, "ix"), Getenv: func(string) string { return "" },
		Libraries: func(context.Context, Viewer) []LibraryLoc {
			return []LibraryLoc{
				{ID: "wide", Label: "Wide", Writable: true, Reindexed: true, FS: &LocalFS{Dir: wide, Refuse: refuse}, Keep: keep},
				{ID: "other", Label: "Other", Writable: true, FS: &LocalFS{Dir: other}},
			}
		},
		Settings: &MemorySettings{S: DefaultSettings()}})
	ctx := context.Background()
	if _, err := s.Plan(ctx, single, req(ActionMove, "library:wide", []string{"inner"}, "library:other", "")); statusOf(err) != 409 || !strings.Contains(messageOf(err), "holds a library") {
		t.Fatalf("move of a folder holding a library: %v", err)
	}
	if _, err := s.Plan(ctx, single, req(ActionCopy, "library:wide", []string{"inner"}, "library:other", "")); err != nil {
		t.Fatalf("a copy takes nothing away: %v", err)
	}
	if _, err := s.Plan(ctx, single, req(ActionMove, "library:wide", []string{"plain"}, "library:other", "")); err != nil {
		t.Fatalf("move of a plain folder: %v", err)
	}
	q := req(ActionSync, "library:other", []string{""}, "library:wide", "")
	q.Options.DeleteExtra = true
	if _, err := s.Plan(ctx, single, q); statusOf(err) != 409 {
		t.Fatalf("a sync deleting in a folder that holds a library: %v", err)
	}
	// Nothing written in a store, whichever way it comes.
	fs := &LocalFS{Dir: wide, Refuse: refuse}
	if _, err := fs.Write(ctx, "store/new.txt", strings.NewReader("x"), 0, 0o644); statusOf(err) != 403 {
		t.Fatalf("write in a store: %v", err)
	}
	if err := fs.Mkdir(ctx, "store/deeper"); statusOf(err) != 403 {
		t.Fatalf("mkdir in a store: %v", err)
	}
	if _, err := fs.Remove(ctx, []string{"store/s.txt"}, nil); statusOf(err) != 403 {
		t.Fatalf("remove in a store: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wide, "store", "s.txt")); err != nil {
		t.Fatal(err)
	}
}
