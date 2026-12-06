package kb

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
)

// gatedIndexer re-indexes only once let through, as a large library's
// index does long after a proxy in front of the Studio has given up.
type gatedIndexer struct {
	gate chan struct{}
	done chan string
}

func (g *gatedIndexer) IndexDir(ctx context.Context, rel string) (int64, error) {
	<-g.gate
	g.done <- rel
	return 7, nil
}
func (g *gatedIndexer) IndexRootDB(ctx context.Context) (int64, error) {
	<-g.gate
	g.done <- ""
	return 7, nil
}
func (g *gatedIndexer) Changed(context.Context, ...string) {}

// A delete, a rename, a move and a copy answer once the files have changed,
// before the re-index, which runs after as a job the page watches; its
// result is the answer's with the time it took. A second delete of a file
// already gone is a 404, which the page takes as done.
func TestWritesAnswerBeforeTheReindex(t *testing.T) {
	kbRoot, ix := t.TempDir(), t.TempDir()
	env := map[string]string{"KB_ROOT": kbRoot, "INDEX_BASE": ix, "STUDIO_NODE": "off", "GUFI_BIN": filepath.Join(ix, "no-gufi")}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
	m := New(a)
	g := &gatedIndexer{gate: make(chan struct{}), done: make(chan string, 16)}
	m.Files.Indexer = g
	mux := http.NewServeMux()
	m.Routes(mux)
	for _, f := range []string{"notes/a.zip", "notes/b.zip", "notes/c.md", "notes/d.md", "notes/e.md", "top.md"} {
		os.MkdirAll(filepath.Dir(filepath.Join(kbRoot, f)), 0o755)
		os.WriteFile(filepath.Join(kbRoot, f), []byte("x"), 0o644)
	}
	os.MkdirAll(filepath.Join(kbRoot, "plans"), 0o755)

	call := func(method, url, body string) (int, map[string]any) {
		t.Helper()
		var rd io.Reader
		if body != "" {
			rd = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, url, rd)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		answered := make(chan struct{})
		go func() { mux.ServeHTTP(rec, req); close(answered) }()
		select {
		case <-answered:
		case <-time.After(3 * time.Second):
			t.Fatalf("%s %s waited for the re-index", method, url)
		}
		var out map[string]any
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	jobOf := func(what string, out map[string]any) int {
		t.Helper()
		j, _ := out["job"].(map[string]any)
		id, ok := j["id"].(float64)
		if !ok || out["reindexing"] != true || out["indexMs"] != float64(0) {
			t.Fatalf("%s: no re-index job in %v", what, out)
		}
		return int(id)
	}

	st, out := call("DELETE", "/api/kb/file?path=notes/a.zip", "")
	if st != 200 || out["deleted"] != "notes/a.zip" {
		t.Fatalf("delete: %d %v", st, out)
	}
	if _, err := os.Stat(filepath.Join(kbRoot, "notes/a.zip")); !os.IsNotExist(err) {
		t.Fatalf("the file is still there: %v", err)
	}
	ids := map[string]int{"delete": jobOf("delete", out)}
	if st, _ := call("DELETE", "/api/kb/file?path=notes/a.zip", ""); st != 404 {
		t.Fatalf("a second delete: %d", st)
	}
	st, out = call("POST", "/api/kb/delete", `{"paths":["notes/b.zip","notes/gone.zip"]}`)
	if st != 200 {
		t.Fatalf("bulk delete: %d %v", st, out)
	}
	ids["bulk"] = jobOf("bulk delete", out)
	st, out = call("POST", "/api/kb/rename", `{"path":"notes/c.md","name":"c2.md"}`)
	if st != 200 {
		t.Fatalf("rename: %d %v", st, out)
	}
	ids["rename"] = jobOf("rename", out)
	st, out = call("POST", "/api/kb/move", `{"paths":["notes/d.md"],"dest":"plans"}`)
	if st != 200 {
		t.Fatalf("move: %d %v", st, out)
	}
	ids["move"] = jobOf("move", out)
	st, out = call("POST", "/api/kb/copy", `{"paths":["top.md"],"dest":"plans"}`)
	if st != 200 {
		t.Fatalf("copy: %d %v", st, out)
	}
	ids["copy"] = jobOf("copy", out)

	running := func(id int) map[string]any {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/jobs/"+strconv.Itoa(id), nil))
		var j map[string]any
		json.Unmarshal(rec.Body.Bytes(), &j)
		return j
	}
	if j := running(ids["delete"]); j["state"] != "running" || j["phase"] != "indexing" {
		t.Fatalf("the delete's job before its re-index: %v", j)
	}
	close(g.gate)
	for what, id := range ids {
		var j map[string]any
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if j = running(id); j["state"] != "running" {
				break
			}
		}
		res, _ := j["result"].(map[string]any)
		if j["state"] != "done" || res["indexMs"] == float64(0) {
			t.Fatalf("%s's job: %v", what, j)
		}
		if what == "bulk" {
			if sk, _ := res["skipped"].([]any); len(sk) != 1 {
				t.Fatalf("bulk skipped: %v", res)
			}
		}
	}
}
