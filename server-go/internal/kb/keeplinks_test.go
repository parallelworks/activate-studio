package kb

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"github.com/parallelworks/activate-studio/server-go/internal/links"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
)

// With folder permissions on, links are kept in the library (reach, Hold)
// and the gate lets the request through: a link in it that leads out, to
// a folder or a file, is still deleted as the link it is by each way that
// deletes one (linkOr), and what it leads to stays. Keep looks at the link
// by its path, and does not stop where the library does not follow it.
func TestKeepLetsALinkOutBeDeletedAsALink(t *testing.T) {
	reach.Set(reach.Policy{Hold: true})
	t.Cleanup(reach.Reset)
	asked := 0
	SetLocalHooks(&LocalHooks{Holds: func(Library, *auth.User) func(string, bool) string {
		return func(string, bool) string { asked++; return "" }
	}})
	t.Cleanup(func() { SetLocalHooks(nil) })
	asLink := func(f *Files, rel string) (string, error) {
		abs, link, err := f.linkOr(rel)
		if err == nil && !link {
			err = fmt.Errorf("%s was not taken as a link", rel)
		}
		return abs, err
	}
	ways := []struct {
		name string
		run  func(f *Files, ctx context.Context, rel string) error
	}{
		{"DeletePaths", func(f *Files, ctx context.Context, rel string) error {
			d, err := f.DeletePaths(ctx, []string{rel}, nil)
			if err == nil && len(d.Deleted) != 1 {
				err = fmt.Errorf("deleted %v, skipped %v", d.Deleted, d.Skipped)
			}
			return err
		}},
		{"DeleteFile", func(f *Files, ctx context.Context, rel string) error {
			abs, err := asLink(f, rel)
			if err != nil {
				return err
			}
			return f.DeleteFile(ctx, rel, abs)
		}},
		{"DeleteDir", func(f *Files, ctx context.Context, rel string) error {
			abs, err := asLink(f, rel)
			if err != nil {
				return err
			}
			return f.DeleteDir(ctx, rel, abs)
		}},
	}
	for _, w := range ways {
		for _, to := range []string{"folder", "file.md"} {
			kbRoot, base, out := t.TempDir(), t.TempDir(), t.TempDir()
			os.MkdirAll(filepath.Join(out, "folder"), 0o755)
			os.WriteFile(filepath.Join(out, "folder", "in.md"), []byte("x"), 0o644)
			os.WriteFile(filepath.Join(out, "file.md"), []byte("x"), 0o644)
			os.MkdirAll(filepath.Join(kbRoot, "a"), 0o755)
			if err := os.Symlink(filepath.Join(out, to), filepath.Join(kbRoot, "a", "door")); err != nil {
				t.Fatal(err)
			}
			r := Roots{KBRoot: kbRoot, IndexBase: base, IndexDir: base}
			f := &Files{Roots: r, Previews: &Previews{Roots: r}, Indexer: noIndexer{}, Links: links.New(base), FoldersOn: func() bool { return true }}
			if _, err := f.abs("a/door"); !reach.Refused(err) {
				t.Fatalf("the library follows the link: %v", err)
			}
			outBefore := treeOf(out)
			if err := w.run(f, foldergate.Open(context.Background()), "a/door"); err != nil {
				t.Fatalf("%s of a link to a %s: %v", w.name, to, err)
			}
			if _, err := os.Lstat(filepath.Join(kbRoot, "a", "door")); !os.IsNotExist(err) {
				t.Fatalf("%s of a link to a %s: the link is there (%v)", w.name, to, err)
			}
			if treeOf(out) != outBefore {
				t.Fatalf("%s of a link to a %s changed what it leads to", w.name, to)
			}
		}
	}
	if asked != len(ways)*2 {
		t.Fatalf("the libraries were asked of %d links, want %d", asked, len(ways)*2)
	}
}

// One call reads the libraries' folders once, and asks them of a folder or
// a link alone: a file holds no library.
func TestKeepReadsTheLibrariesOncePerCall(t *testing.T) {
	built, asked := 0, map[string]bool{}
	SetLocalHooks(&LocalHooks{Holds: func(Library, *auth.User) func(string, bool) string {
		built++
		return func(abs string, link bool) string { asked[filepath.Base(abs)] = link; return "" }
	}})
	t.Cleanup(func() { SetLocalHooks(nil) })
	kbRoot, base := t.TempDir(), t.TempDir()
	for _, d := range []string{"a", "b", "dest"} {
		os.MkdirAll(filepath.Join(kbRoot, d), 0o755)
	}
	for _, p := range []string{"one.md", "two.md", "a/three.md"} {
		os.WriteFile(filepath.Join(kbRoot, p), []byte("x"), 0o644)
	}
	os.Symlink(filepath.Join(kbRoot, "b"), filepath.Join(kbRoot, "link"))
	r := Roots{KBRoot: kbRoot, IndexBase: base, IndexDir: base}
	f := &Files{Roots: r, Previews: &Previews{Roots: r}, Indexer: noIndexer{}, Links: links.New(base)}
	ctx := context.Background()
	if _, err := f.DeletePaths(ctx, []string{"one.md", "two.md", "a/three.md"}, nil); err != nil {
		t.Fatal(err)
	}
	if built != 0 || len(asked) != 0 {
		t.Fatalf("a delete of files read the libraries %d times, of %v", built, asked)
	}
	if _, err := f.Move(ctx, []string{"a", "link", "b"}, "dest", nil); err != nil {
		t.Fatal(err)
	}
	if built != 1 {
		t.Fatalf("one move read the libraries %d times", built)
	}
	if len(asked) != 3 || asked["a"] || !asked["link"] || asked["b"] {
		t.Fatalf("asked of %v", asked)
	}
}
