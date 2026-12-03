package extract

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A staged pass reads each document from a copy in a temporary folder and
// writes the same entries as a pass that reads in place, leaving no copy.
func TestStagedPassWritesTheSameEntries(t *testing.T) {
	kb := t.TempDir()
	put(t, filepath.Join(kb, "a.docx"), docx(t, "Alpha", "Beta"))
	put(t, filepath.Join(kb, "deep", "b.ods"), zipOf(t, map[string]string{"content.xml": `<office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"><office:body><office:text><text:p>cell gamma</text:p></office:text></office:body></office:document-content>`}))
	put(t, filepath.Join(kb, "c.docx"), []byte("PK\x03\x04\x00\x00garbage\x00\x01\x02"))
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	plain, staged := t.TempDir(), t.TempDir()
	if _, err := newX(t, Options{Jobs: 2}).Run(context.Background(), PassOptions{KBRoot: kb, CacheRoot: plain}); err != nil {
		t.Fatal(err)
	}
	x := newX(t, Options{Jobs: 2})
	x.SetStage(true)
	s, err := x.Run(context.Background(), PassOptions{KBRoot: kb, CacheRoot: staged})
	if err != nil {
		t.Fatal(err)
	}
	if s.Written != 2 || s.Failed != 1 {
		t.Fatalf("%+v", s)
	}
	for _, rel := range []string{"a.docx", "deep/b.ods"} {
		if a, b := read(t, CacheFile(plain, rel)), read(t, CacheFile(staged, rel)); a != b || !strings.Contains(b, map[string]string{"a.docx": "Alpha", "deep/b.ods": "gamma"}[rel]) {
			t.Fatalf("%s: in place %q, staged %q", rel, a, b)
		}
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Fatalf("staged copies left behind: %v", left)
	}
	// A current entry is not read again, so nothing is copied.
	if r := x.Update(context.Background(), filepath.Join(kb, "a.docx"), "a.docx", staged); r.Action != Reused {
		t.Fatalf("%+v", r)
	}
}
