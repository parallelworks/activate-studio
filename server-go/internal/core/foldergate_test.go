package core

import (
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
)

// While the shared library follows its folders' permissions, the personas
// kept in it are left out of the lists and reads, and its persona files
// are not changed; with the setting off they are there as before.
func TestSharedPersonasWithFolderPermissions(t *testing.T) {
	e := newEnv(t, nil)
	dir := filepath.Join(e.kb, ".agents")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "reviewer.md"), []byte("---\nname: reviewer\ndescription: SHARED-PERSONA-3307\n---\nbody"), 0o644)
	e.a.SetFolderState(app.FoldersOff)

	list := e.do("GET", "/api/extensions", nil)
	read := e.do("GET", "/api/extensions/persona?name=reviewer", nil)
	if !strings.Contains(string(list.raw), "SHARED-PERSONA-3307") || read.status != 200 {
		t.Fatalf("setting off: the shared persona is not listed or read as before: %d %s", read.status, list.raw)
	}

	e.a.SetFolderState(app.FoldersOn)
	list = e.do("GET", "/api/extensions", nil)
	read = e.do("GET", "/api/extensions/persona?name=reviewer", nil)
	if strings.Contains(string(list.raw), "SHARED-PERSONA-3307") || read.status != 404 {
		t.Errorf("setting on: the shared persona was listed or read: %d %s", read.status, list.raw)
	}
	// The route's request, marked as the server marks it (foldergate).
	r := httptest.NewRequest("DELETE", "/api/extensions/persona?name=reviewer", nil)
	entry := foldergate.Routes["DELETE /api/extensions/persona"]
	r = r.WithContext(foldergate.Close(r.Context(), foldergate.ClosedFor(entry, true)))
	w := httptest.NewRecorder()
	e.mux.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "folders' permissions") {
		t.Errorf("setting on: deleting a persona answered %d %s", w.Code, w.Body)
	}
	if _, err := os.Stat(filepath.Join(dir, "reviewer.md")); err != nil {
		t.Errorf("setting on: the shared persona's file was removed")
	}
}
