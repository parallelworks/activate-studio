package chat

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// What a document was made from is kept by library and owner, and the main
// library's by path.
func TestMadeDocumentsAreKeptByLibraryAndOwner(t *testing.T) {
	dir := t.TempDir()
	space := func(owner string) place {
		return place{space: true, lib: kbpkg.Library{ID: "u-space-studio", IndexRoot: "remote:" + owner + ":u-space-studio"}}
	}
	ada, bob, main := space("aaaaaaaaaaaaaaaa"), space("bbbbbbbbbbbbbbbb"), place{}
	s := newRenderStore(dir)
	s.set(ada.key("report.docx"), ada.key("plan.md"), []byte("x"))
	for again := range 2 {
		if again == 1 {
			s = newRenderStore(dir)
		}
		if r, ok := s.get(ada.key("report.docx")); !ok || ada.unkey(r.Source) != "plan.md" {
			t.Errorf("their own: %v %v", r, ok)
		}
		if got := s.from(ada.key("plan.md")); !slices.Equal(got, []string{ada.key("report.docx")}) || ada.unkey(got[0]) != "report.docx" {
			t.Errorf("made from theirs: %q", got)
		}
		for who, key := range map[string]func(string) string{
			"another person": bob.key, "the main library": main.key,
			"a main file by that name": func(rel string) string { return main.key("space:u-space-studio:" + rel) },
		} {
			if r, ok := s.get(key("report.docx")); ok {
				t.Errorf("%s: %v", who, r)
			}
			if got := s.from(key("plan.md")); len(got) > 0 {
				t.Errorf("%s: %q", who, got)
			}
		}
	}
}

// Records earlier versions kept by the library's id alone are dropped, and
// the main library's stay.
func TestEarlierSpaceRecordsAreDropped(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "made-documents.json"), []byte(`{"space:u-space-studio:a.docx": {"source": "space:u-space-studio:a.md", "sum": "1"}, "b.docx": {"source": "b.md", "sum": "2"}}`), 0o600)
	s := newRenderStore(dir)
	if _, ok := s.get("space:u-space-studio:a.docx"); ok {
		t.Error("kept")
	}
	if r, ok := s.get("b.docx"); !ok || r.Source != "b.md" {
		t.Errorf("the main library's: %v %v", r, ok)
	}
}
