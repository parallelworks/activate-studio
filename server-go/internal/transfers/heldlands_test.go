package transfers

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A folder in a library that a sync keeps, found another than the one
// indexed (Lands): nothing lands in it, sent there or as a folder of its
// name, and the rest of the library takes what is sent as before.
func TestNothingLandsInAFolderHeld(t *testing.T) {
	dir := t.TempDir()
	lib, from := filepath.Join(dir, "lib"), filepath.Join(dir, "from")
	os.MkdirAll(filepath.Join(lib, "nas"), 0o755)
	os.MkdirAll(filepath.Join(lib, "plain"), 0o755)
	write(t, filepath.Join(from, "x.txt"), "x")
	write(t, filepath.Join(from, "nas", "y.txt"), "y")
	const why = "/lib/nas is empty and is not the folder that was indexed"
	lands := func(rel string) string {
		if rel == "nas" || len(rel) > 4 && rel[:4] == "nas/" {
			return why
		}
		return ""
	}
	s := New(Deps{IndexBase: filepath.Join(dir, "ix"), Getenv: func(string) string { return "" },
		Libraries: func(context.Context, Viewer) []LibraryLoc {
			return []LibraryLoc{
				{ID: "lib", Label: "Lib", Writable: true, FS: &LocalFS{Dir: lib}, Lands: lands},
				{ID: "from", Label: "From", Writable: true, FS: &LocalFS{Dir: from}},
			}
		},
		Settings: &MemorySettings{S: DefaultSettings()}})
	ctx := context.Background()
	if _, err := s.Plan(ctx, single, req(ActionCopy, "library:from", []string{"x.txt"}, "library:lib", "nas")); statusOf(err) != 409 || messageOf(err) != why {
		t.Fatalf("a copy into the folder held: %v", err)
	}
	if _, err := s.Plan(ctx, single, req(ActionCopy, "library:from", []string{"nas"}, "library:lib", "")); statusOf(err) != 409 || messageOf(err) != why {
		t.Fatalf("a folder of its name copied beside it: %v", err)
	}
	if _, err := s.Plan(ctx, single, req(ActionCopy, "library:from", []string{"x.txt"}, "library:lib", "plain")); err != nil {
		t.Fatalf("a copy elsewhere in the library: %v", err)
	}
}
