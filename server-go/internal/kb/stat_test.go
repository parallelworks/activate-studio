package kb_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// A file's size and time, without its contents, for the page that shows it
// to follow: a rewrite within the same second at the same size still reads
// as a change, a folder says it is one, and a file that went is a 404.
func TestStatSaysWhenAFileChanged(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "kb")
	cfg, _ := config.Load(func(k string) string {
		return map[string]string{"INDEX_BASE": filepath.Join(dir, "ix"), "KB_ROOT": root, "STUDIO_WEB_DIST": filepath.Join(dir, "web")}[k]
	})
	p := filepath.Join(root, "notes", "a.md")
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte("one"), 0o644)
	at := time.Now().Truncate(time.Second)
	os.Chtimes(p, at, at)
	mux := http.NewServeMux()
	kb.Register(mux, app.New(cfg, slog.New(slog.DiscardHandler), nil, nil))
	stat := func(rel string) (int, map[string]any) {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/kb/stat?path="+rel, nil))
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	code, first := stat("notes/a.md")
	if code != 200 || first["type"] != "file" || first["size"] != 3.0 || first["mtime"] != float64(at.Unix()) || first["content"] != nil {
		t.Fatalf("stat: %d %v", code, first)
	}
	os.WriteFile(p, []byte("two"), 0o644)
	later := at.Add(300 * time.Millisecond)
	os.Chtimes(p, later, later)
	if _, now := stat("notes/a.md"); now["mtime"] != first["mtime"] || now["size"] != first["size"] || now["ns"] == first["ns"] {
		t.Fatalf("a rewrite in the same second: %v then %v", first, now)
	}
	if code, d := stat("notes"); code != 200 || d["type"] != "dir" {
		t.Fatalf("folder: %d %v", code, d)
	}
	os.Remove(p)
	if code, _ := stat("notes/a.md"); code != 404 {
		t.Fatalf("gone: %d", code)
	}
	if code, _ := stat("../outside"); code == 200 {
		t.Fatal("a path outside the library was answered")
	}
}
