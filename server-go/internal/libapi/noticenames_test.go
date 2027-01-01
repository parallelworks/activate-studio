package libapi

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// A library's own files are named on the Notices page by the name people
// see the library by now: after a rename, the new one. A person's library
// on a system is named as that person sees it.
func TestNoticesNameALibraryByItsNameNow(t *testing.T) {
	b := newNameBed(t, true)
	b.addUserLibrary("e1", map[string]any{"id": "u-space-studio", "label": "My library", "space": map[string]any{"account": "eve", "uid": 1001}})
	os.WriteFile(filepath.Join(b.index, "users", libraries.OwnerHash("e1"), "owner"), []byte("e1"), 0o600)
	eves := "u-space-studio@" + libraries.OwnerHash("e1")
	for key, want := range map[string]string{"kb": "Shared library", "team": "Team docs", eves: "My library"} {
		if got := unread.LibraryName(key); got != want {
			t.Errorf("%s before: %q, want %q", key, got, want)
		}
	}
	for _, r := range [][3]string{{"ada", "kb", "Program library"}, {"ada", "team", "Handbooks"}, {"eve", "u-space-studio", "Eve's notes"}} {
		if code, out := b.rename(r[0], r[1], r[2]); code != 200 {
			t.Fatalf("rename %v: %d %v", r, code, out)
		}
	}
	// A person's own name for a library of the Studio's is theirs alone.
	b.rename("bob", "team", "Manuals")
	for key, want := range map[string]string{"kb": "Program library", "team": "Handbooks", eves: "Eve's notes", "gone-library": "gone-library"} {
		if got := unread.LibraryName(key); got != want {
			t.Errorf("%s: %q, want %q", key, got, want)
		}
	}
}

// On a Studio of one, the names given are the ones the notices use.
func TestNoticesNameALibraryByItsNameNowOnAStudioOfOne(t *testing.T) {
	b := newNameBed(t, false)
	b.addUserLibrary("single", map[string]any{"id": "u-notes", "label": "notes"})
	for id, name := range map[string]string{"kb": "Research", "team": "Handbooks", "u-notes": "Field notes"} {
		if code, out := b.rename("", id, name); code != 200 {
			t.Fatalf("rename %s: %d %v", id, code, out)
		}
		if got := unread.LibraryName(id); got != name {
			t.Errorf("%s: %q, want %q", id, got, name)
		}
	}
}
