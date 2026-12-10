package libapi

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// A full export made for download is sent by its link to the person who
// made it, only to them, and is gone once sent whole.
func TestMadeExportIsSentOnceToWhoMadeIt(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "query.tsv")
	if err := os.WriteFile(file, []byte("a\t1\nb\t2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	removed := false
	res := &search.ExportDownloadResult{ExportResult: &search.ExportResult{Format: "tsv"}, File: file, Cleanup: func() { removed = true; os.Remove(file) }}
	tok, err := keepForFetch(res, libraries.ViewerOf("alice"))
	if err != nil {
		t.Fatal(err)
	}
	get := func(tok, who string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		if err := serveMade(w, httptest.NewRequest("GET", "/api/query/export-downloads/"+tok, nil), tok, who); err != nil {
			w.Code = 404
		}
		return w
	}
	if w := get(tok, viewerKey(libraries.ViewerOf("bob"))); w.Code == 200 {
		t.Fatalf("another person fetched it: %d", w.Code)
	}
	if w := get("no-such-token", viewerKey(libraries.ViewerOf("alice"))); w.Code == 200 {
		t.Fatalf("an unknown token was served")
	}
	if removed {
		t.Fatal("removed before its owner fetched it")
	}
	w := get(tok, viewerKey(libraries.ViewerOf("alice")))
	if w.Code != 200 || w.Body.String() != "a\t1\nb\t2\n" || w.Header().Get("Content-Type") != "text/tab-separated-values; charset=utf-8" {
		t.Fatalf("owner's fetch: %d %q %v", w.Code, w.Body.String(), w.Header())
	}
	if !removed {
		t.Fatal("kept after it was sent whole")
	}
	if w := get(tok, viewerKey(libraries.ViewerOf("alice"))); w.Code == 200 {
		t.Fatal("sent a second time")
	}
}
