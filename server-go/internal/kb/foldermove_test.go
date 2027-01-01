package kb

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A folder renamed, then moved, carries the cached text (with the source
// stamps in the entries), the renderings and the model caches of the files
// in it, as a file carries its own, so indexing it at its new path reads
// none of them again.
func TestAFolderRenamedOrMovedCarriesTheCachesOfItsFiles(t *testing.T) {
	kbRoot, base := t.TempDir(), t.TempDir()
	r := Roots{KBRoot: kbRoot, IndexBase: base, IndexDir: base}
	f := &Files{Roots: r, Previews: &Previews{Roots: r}}
	files := []string{"scan.pdf", "deep/memo.docx", "deep/part.glb"}
	for _, rel := range files {
		p := filepath.Join(kbRoot, "papers", rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	os.MkdirAll(filepath.Join(kbRoot, "archive"), 0o755)
	caches := func(folder string) []string {
		pdf, pages := f.Previews.PreviewPaths(folder + "/deep/memo.docx")
		return []string{
			r.ExtractPath(folder + "/scan.pdf"),
			r.ExtractPath(folder + "/deep/memo.docx"),
			pdf,
			filepath.Join(pages, "1.png"),
			r.ModelCachePath("", folder+"/deep/part.glb"),
		}
	}
	for _, p := range caches("papers") {
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("cached"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	short := func(p string) string {
		s, _ := filepath.Rel(base, p)
		return s
	}
	check := func(from, to string) {
		t.Helper()
		gone, there := caches(from), caches(to)
		for i := range there {
			if _, err := os.Stat(there[i]); err != nil {
				t.Errorf("%s is not carried to %s", short(gone[i]), short(there[i]))
			}
			if _, err := os.Stat(gone[i]); err == nil {
				t.Errorf("%s is left", short(gone[i]))
			}
		}
	}

	if _, err := f.Rename(context.Background(), "papers", "articles"); err != nil {
		t.Fatal(err)
	}
	check("papers", "articles")
	out, err := f.Move(context.Background(), []string{"articles"}, "archive", nil)
	if err != nil || len(out.Moved) != 1 {
		t.Fatalf("move: %v %+v", err, out)
	}
	check("articles", "archive/articles")
}
