package kb_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// A folder's structure has to survive the upload: a multipart filename is
// cut to its base name, so the paths travel in their own field.
func TestUploadKeepsTheFoldersInItsPathsField(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "kb")
	os.MkdirAll(root, 0o755)
	cfg, _ := config.Load(func(k string) string {
		return map[string]string{"INDEX_BASE": filepath.Join(dir, "ix"), "KB_ROOT": root}[k]
	})
	mux := http.NewServeMux()
	kb.Register(mux, app.New(cfg, slog.New(slog.DiscardHandler), nil))

	const boundary = "studio-test"
	part := func(head, body string) string { return "--" + boundary + "\r\n" + head + "\r\n\r\n" + body + "\r\n" }
	file := func(name, body string) string {
		return part(`Content-Disposition: form-data; name="file"; filename="`+name+`"`+"\r\nContent-Type: text/plain", body)
	}
	paths := func(p ...string) string {
		b, _ := json.Marshal(p)
		return part(`Content-Disposition: form-data; name="paths"`, string(b))
	}
	post := func(to, payload string) (int, []string, string) {
		r := httptest.NewRequest("POST", "/api/kb/upload?dir="+to+"&index=0", strings.NewReader(payload+"--"+boundary+"--\r\n"))
		r.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		var body struct{ Saved []string }
		json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body.Saved, w.Body.String()
	}

	code, saved, raw := post("nested", paths("top/one/a.md", "top/one/two/b.md")+file("a.md", "a")+file("b.md", "b"))
	if code != 200 || !slices.Equal(saved, []string{"nested/top/one/a.md", "nested/top/one/two/b.md"}) {
		t.Errorf("with paths: %d %s", code, raw)
	}
	if b, err := os.ReadFile(filepath.Join(root, "nested", "top", "one", "two", "b.md")); err != nil || string(b) != "b" {
		t.Errorf("b.md: %q %v", b, err)
	}

	if code, _, raw := post("nested", paths("../../escape.md")+file("escape.md", "x")); code != 400 {
		t.Errorf("a path that climbs out: %d %s", code, raw)
	}
	for _, p := range []string{filepath.Join(root, "..", "escape.md"), filepath.Join(dir, "escape.md")} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s was written", p)
		}
	}

	if code, saved, raw := post("plain", file("c.md", "c")); code != 200 || !slices.Equal(saved, []string{"plain/c.md"}) {
		t.Errorf("without paths: %d %s", code, raw)
	}
}
