//go:build !windows

package transfers

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A path through a folder whose name ends in a line break, or starts with
// or holds one, can be listed, statted, walked, hashed, read and written,
// here and on another system, and written into new folders named so: the
// remote script keeps the folder's name whole where it takes the folder of
// a path.
func TestFoldersWhoseNamesHoldALineBreak(t *testing.T) {
	for _, dir := range []string{"open/x\n", "\n12", "a\nb"} {
		for _, name := range []string{"local", "remote", "helper", "private", "own"} {
			root := t.TempDir()
			write(t, filepath.Join(root, dir, "f.md"), "words")
			all := bothFS(t, root)
			// A person's space and a folder of their own also look at the
			// folders above a write that are not there yet.
			all["private"] = &RemoteFS{R: &localRunner{}, SiteID: "ssh://host-a", Dir: root, Name: "host-a", Private: true}
			all["own"] = &RemoteFS{R: &localRunner{}, SiteID: "ssh://host-a", Dir: root, Name: "host-a", Own: true}
			fs := all[name]
			if fs == nil {
				continue
			}
			t.Run(name+" "+strings.ReplaceAll(dir, "\n", `\n`), func(t *testing.T) {
				ctx := context.Background()
				p := dir + "/f.md"
				if es, _, err := fs.List(ctx, dir, 10); err != nil || len(es) != 1 || es[0].Name != "f.md" {
					t.Errorf("list: %v %v", es, err)
				}
				if st, err := fs.Stat(ctx, []string{p}); err != nil || st[p].Size != 5 {
					t.Errorf("stat: %+v %v", st, err)
				}
				if w, err := fs.Walk(ctx, []string{dir}, 100); err != nil || len(w.Files) != 1 {
					t.Errorf("walk: %+v %v", w, err)
				}
				if sums, err := fs.Sha256(ctx, []string{p}); err != nil || len(sums[p]) != 64 {
					t.Errorf("sha: %v %v", sums, err)
				}
				r, err := fs.Read(ctx, p)
				if err != nil {
					t.Fatalf("read: %v", err)
				}
				b, _ := io.ReadAll(r)
				if err := r.Close(); err != nil || string(b) != "words" {
					t.Errorf("read: %q %v", b, err)
				}
				n := dir + "/new-" + name + ".md"
				if c, err := fs.Write(ctx, n, strings.NewReader("hello"), 0, 0o644); err != nil || c != 5 {
					t.Errorf("write: %d %v", c, err)
				}
				if got, _ := os.ReadFile(filepath.Join(root, n)); string(got) != "hello" {
					t.Errorf("written: %q", got)
				}
				// Folders made by the write, their names ending in a line break.
				n = "new\n/" + dir + "/two\n/f.md"
				if c, err := fs.Write(ctx, n, strings.NewReader("again"), 0, 0o644); err != nil || c != 5 {
					t.Errorf("write in new folders: %d %v", c, err)
				}
				if got, _ := os.ReadFile(filepath.Join(root, n)); string(got) != "again" {
					t.Errorf("written in new folders: %q", got)
				}
			})
		}
	}
}
