package userlibs

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// The files under a folder of a library on another computer, and whether
// there may be others: past the limit, or behind a hidden name or a link.
func TestFilesUnderAFolderOfALibraryElsewhere(t *testing.T) {
	h, homes := buildHarness(t)
	work := filepath.Join(homes["cluster-a"], "work")
	for _, f := range []string{"plain/a.txt", "plain/in/b.txt", "hidden/a.txt", "hidden/in/.c/d.txt", "linked/a.txt"} {
		os.MkdirAll(filepath.Dir(filepath.Join(work, f)), 0o755)
		os.WriteFile(filepath.Join(work, f), []byte("x"), 0o644)
	}
	if err := os.Symlink("../plain", filepath.Join(work, "linked/way")); err != nil {
		t.Fatal(err)
	}
	b := h.post("/api/user-libraries/pw/build", map[string]any{"cluster": "cluster-a", "sourceRoot": "~/work", "depth": "names"})
	if b.Status != 200 {
		t.Fatalf("%v", b.Body)
	}
	id := b.Body["id"].(string)
	if got := h.waitFor(id); got["state"] != "ready" {
		t.Fatalf("%v", got)
	}
	lib := kb.Library{ID: id, IndexRoot: libraries.RemoteRootOf("single", id), Mine: true, Site: "cluster-a"}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	w := h.m.SpaceFiles().(kb.SpaceWalker)
	for _, c := range []struct {
		rel, files string
		limit      int
		whole      bool
	}{
		{"plain", "plain/a.txt,plain/in/b.txt", 10, true},
		{"hidden", "hidden/a.txt", 10, false},
		{"linked", "linked/a.txt", 10, false},
	} {
		files, whole, err := w.FilesUnder(req, lib, c.rel, c.limit)
		if err != nil || whole != c.whole || strings.Join(files, ",") != c.files {
			t.Errorf("%s: %v %v %v", c.rel, files, whole, err)
		}
	}
	if _, whole, _ := w.FilesUnder(req, lib, "plain", 1); whole {
		t.Error("past the limit is not whole")
	}
	if _, whole, err := w.FilesUnder(req, lib, "none", 10); whole || err == nil {
		t.Error("a missing folder is not whole")
	}
	if os.Getuid() != 0 {
		os.Chmod(filepath.Join(work, "plain/in"), 0)
		defer os.Chmod(filepath.Join(work, "plain/in"), 0o755)
		if files, whole, err := w.FilesUnder(req, lib, "plain", 10); whole {
			t.Errorf("one that cannot be listed is not whole: %v %v", files, err)
		}
	}
}
