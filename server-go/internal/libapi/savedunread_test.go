package libapi

import (
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
)

// Saved queries are never written over a file the Studio could not read,
// nor seeded over it; one that is not JSON is set aside, and the query
// saved.
func TestSavedQueriesNotReadAreNotWrittenOver(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("modes")
	}
	dir := t.TempDir()
	env := map[string]string{"INDEX_BASE": dir, "STUDIO_NODE": "off", "KB_ROOT": filepath.Join(dir, "kb")}
	cfg, _ := config.Load(func(k string) string { return env[k] })
	s := &Service{a: app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)}
	file := s.savedFile()
	held := `[{"id":"mine","name":"Mine","payload":{"sql":"select 1"}}]`
	os.WriteFile(file, []byte(held), 0)
	add := func() error {
		r := httptest.NewRequest("POST", "/api/query/saved", strings.NewReader(`{"name":"New","payload":{"sql":"select 2"}}`))
		return s.savedAdd(httptest.NewRecorder(), r)
	}
	del := func() error {
		r := httptest.NewRequest("DELETE", "/api/query/saved/mine", nil)
		r.SetPathValue("id", "mine")
		return s.savedDelete(httptest.NewRecorder(), r)
	}
	for _, err := range []error{add(), del()} {
		if ae, ok := err.(*apierr.Error); !ok || ae.Status != 409 || !strings.Contains(ae.Message, "saved-queries.json") {
			t.Errorf("not refused: %v", err)
		}
	}
	s.loadSaved()
	os.Chmod(file, 0o600)
	if b, _ := os.ReadFile(file); string(b) != held {
		t.Errorf("written over: %s", b)
	}
	if err := add(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(file); !strings.Contains(string(b), "Mine") || !strings.Contains(string(b), "New") {
		t.Errorf("after the save: %s", b)
	}
	os.WriteFile(file, []byte(`[{"id":`), 0o600)
	// A deletion finds no query in it to delete: nothing is written, and it
	// is left where it is.
	if err := del(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(file); string(b) != `[{"id":` {
		t.Errorf("moved with nothing deleted: %q", b)
	}
	if err := add(); err != nil {
		t.Fatal(err)
	}
	if got, _ := filepath.Glob(filepath.Join(dir, "unread", "saved-queries.json.*")); len(got) != 1 {
		t.Errorf("not set aside: %v", got)
	}
}
