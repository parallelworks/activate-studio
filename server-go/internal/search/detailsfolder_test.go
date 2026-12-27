package search

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// The main folder's Details give its own folder, which the card shows in
// place of its index, as Settings does; no other library's do, nor the
// main folder's on a Studio that signs people in.
func TestDetailsFolderIsTheMainFolder(t *testing.T) {
	main := libraries.Library{ID: "kb", Primary: true, SourceRoot: "/srv/notes", IndexRoot: "/srv/data/index/gufi/notes"}
	if f := folderOf(main, false); f == nil || *f != "/srv/notes" {
		t.Fatalf("main folder: got %v, want /srv/notes", f)
	}
	if f := folderOf(main, true); f != nil {
		t.Fatalf("main folder where people sign in: got %q, want none", *f)
	}
	built := libraries.Library{ID: "b1", SourceRoot: "/srv/other", IndexRoot: "/srv/data/index/built/b1"}
	if f := folderOf(built, false); f != nil {
		t.Fatalf("another library: got %q, want none", *f)
	}
	b, _ := json.Marshal(Details{Folder: folderOf(built, false)})
	if strings.Contains(string(b), `"folder"`) {
		t.Fatalf("another library's details name a folder: %s", b)
	}
}
