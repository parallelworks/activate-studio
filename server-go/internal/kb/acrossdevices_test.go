package kb

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/staging"
)

// A library built here that holds more than one device (the home folder,
// a synced drive that refuses a rename across devices): a move or rename
// the device refuses is a whole copy, then the delete, with nothing left
// under the copy's own name. The main library answers as it did.
func TestAMoveAcrossDevices(t *testing.T) {
	was := renameFile
	// Every rename but a copy's to its name, which is beside it.
	renameFile = func(a, b string) error {
		if strings.HasPrefix(filepath.Base(a), staging.Copy) {
			return os.Rename(a, b)
		}
		return &os.LinkError{Op: "rename", Old: a, New: b, Err: syscall.EXDEV}
	}
	defer func() { renameFile = was }()

	root, base := t.TempDir(), t.TempDir()
	r := Roots{KBRoot: root, IndexBase: base, IndexDir: base}
	put := func(rel, body string) {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("drive/plan.md", "plan")
	put("drive/deep/a.md", "a")
	os.MkdirAll(filepath.Join(root, "notes"), 0o755)
	names := func(dir string) []string {
		es, _ := os.ReadDir(filepath.Join(root, dir))
		var out []string
		for _, e := range es {
			out = append(out, e.Name())
		}
		return out
	}

	main := &Files{Roots: r, Previews: &Previews{Roots: r}}
	o, err := main.Move(context.Background(), []string{"drive/plan.md"}, "notes", nil)
	if err != nil || len(o.Moved) != 0 || len(o.Skipped) != 1 {
		t.Fatalf("the main library: %v %+v", err, o)
	}

	f := &Files{Roots: r, Previews: &Previews{Roots: r}, Lib: "here", Cache: filepath.Join(base, "cache")}
	o, err = f.Move(context.Background(), []string{"drive/plan.md", "drive/deep"}, "notes", nil)
	if err != nil || len(o.Moved) != 2 || len(o.Skipped) != 0 {
		t.Fatalf("move: %v %+v", err, o)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "notes/deep/a.md")); string(b) != "a" {
		t.Fatalf("the folder moved: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "notes/plan.md")); string(b) != "plan" {
		t.Fatalf("the file moved: %q", b)
	}
	if got := names("drive"); len(got) != 0 {
		t.Fatalf("left behind: %v", got)
	}
	if got := names("notes"); len(got) != 2 {
		t.Fatalf("notes: %v", got)
	}
	if _, err := f.Rename(context.Background(), "notes/plan.md", "plans.md"); err != nil {
		t.Fatal(err)
	}
	if got := names("notes"); len(got) != 2 || got[1] != "plans.md" {
		t.Fatalf("renamed: %v", got)
	}
	if es, _ := os.ReadDir(filepath.Join(base, "copies")); len(es) != 0 {
		t.Fatalf("a copy's record left: %v", es)
	}
}
