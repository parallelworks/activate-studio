package libapi

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
)

// lockedBuffer is a log the server's goroutines write while a test reads.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// On a Studio with sign-in, a person who signs in and administers nothing
// edits and deletes files in the main library through its routes, each
// change one app log line with their account, the action and the path.
// Where Settings leaves it to adding only, the same delete is refused and
// the file stays; a visitor never changes it.
func TestSignedInPeopleChangeTheMainLibraryAndEachChangeIsLogged(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "kb")
	os.MkdirAll(filepath.Join(root, "notes"), 0o755)
	for _, f := range []string{"a.zip", "b.zip", "notes/list.md"} {
		os.WriteFile(filepath.Join(root, filepath.FromSlash(f)), []byte("- one\n"), 0o644)
	}
	env := map[string]string{"KB_ROOT": root, "INDEX_BASE": filepath.Join(dir, "ix"), "STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0",
		"PW_USER": "owner", "AUTH_JWKS_URL": "http://127.0.0.1:1/jwks"}
	defer func(g func(string) string) { mainlib.Getenv = g }(mainlib.Getenv)
	mainlib.Getenv = func(k string) string { return env[k] }
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	var logged lockedBuffer
	a := app.New(cfg, slog.New(slog.NewTextHandler(&logged, nil)), nil, nil)
	mux := http.NewServeMux()
	kb.Register(mux, a)
	Register(mux, a)
	eve := &auth.User{ID: "e1", Username: "eve"}
	do := func(u *auth.User, method, url, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, url, strings.NewReader(body))
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		if u != nil {
			r = auth.WithUser(r, u)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	gone := func(rel string) bool {
		_, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel)))
		return os.IsNotExist(err)
	}

	// The default: everyone signed in changes it.
	if w := do(eve, "DELETE", "/api/kb/file?path=a.zip", ""); w.Code != 200 || !gone("a.zip") {
		t.Fatalf("eve's delete: %d %s", w.Code, w.Body.String())
	}
	if w := do(eve, "POST", "/api/kb/delete", `{"paths":["b.zip"]}`); w.Code != 200 || !gone("b.zip") {
		t.Fatalf("eve's bulk delete: %d %s", w.Code, w.Body.String())
	}
	if w := do(eve, "POST", "/api/kb/rename", `{"path":"notes/list.md","name":"todo.md"}`); w.Code != 200 || !gone("notes/list.md") {
		t.Fatalf("eve's rename: %d %s", w.Code, w.Body.String())
	}
	for _, want := range []string{
		"account=eve action=delete path=a.zip",
		"account=eve action=delete path=b.zip",
		"account=eve action=rename path=notes/list.md to=notes/todo.md",
	} {
		if !strings.Contains(logged.String(), want) {
			t.Errorf("no %q in the log:\n%s", want, logged.String())
		}
	}
	// A visitor changes nothing.
	if w := do(nil, "DELETE", "/api/kb/file?path=notes/todo.md", ""); w.Code != 403 && w.Code != 401 || gone("notes/todo.md") {
		t.Fatalf("a visitor's delete: %d %s", w.Code, w.Body.String())
	}

	// Adding only: eve's delete is refused with why, and the file stays;
	// the owner's goes through.
	if err := a.Settings.Update(map[string]any{"mainLibraryEditors": "admins"}); err != nil {
		t.Fatal(err)
	}
	if w := do(eve, "DELETE", "/api/kb/file?path=notes/todo.md", ""); w.Code != 403 || !strings.Contains(w.Body.String(), "only its administrators") || gone("notes/todo.md") {
		t.Fatalf("eve's delete, adding only: %d %s", w.Code, w.Body.String())
	}
	if w := do(eve, "POST", "/api/kb/mkdir", `{"path":"eve-new"}`); w.Code != 200 {
		t.Fatalf("eve's new folder, adding only: %d %s", w.Code, w.Body.String())
	}
	// A new text file is an addition too; a save over one there is not,
	// and a name that is taken is not made again.
	put := func(path, base, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("PUT", "/api/kb/text?path="+path+"&base="+base, strings.NewReader(body))
		r.Header.Set("Content-Type", "text/plain; charset=utf-8")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, auth.WithUser(r, eve))
		return w
	}
	if w := put("notes/eve.md", kb.NoBase, "# Eve\n"); w.Code != 200 {
		t.Fatalf("eve's new text file, adding only: %d %s", w.Code, w.Body.String())
	}
	if w := put("notes/eve.md", kb.NoBase, "# Again\n"); w.Code != 409 {
		t.Fatalf("a taken name made again, adding only: %d %s", w.Code, w.Body.String())
	}
	if w := put("notes/eve.md", kb.TextVersion([]byte("# Eve\n")), "# Edited\n"); w.Code != 403 || !strings.Contains(w.Body.String(), "only its administrators") {
		t.Fatalf("eve's edit, adding only: %d %s", w.Code, w.Body.String())
	}
	if b, _ := os.ReadFile(filepath.Join(root, "notes", "eve.md")); string(b) != "# Eve\n" {
		t.Fatalf("eve.md: %q", b)
	}
	owner := &auth.User{ID: "o1", Username: "owner"}
	if w := do(owner, "DELETE", "/api/kb/file?path=notes/todo.md", ""); w.Code != 200 || !gone("notes/todo.md") {
		t.Fatalf("the owner's delete: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(logged.String(), "account=owner action=delete path=notes/todo.md") || !strings.Contains(logged.String(), `account=eve action="new folder" path=eve-new`) {
		t.Errorf("the log:\n%s", logged.String())
	}
}
