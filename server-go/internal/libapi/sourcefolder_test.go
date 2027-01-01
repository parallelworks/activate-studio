package libapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// A library on another system connected without its source directory
// opens no file. What the person is told points to Originals via on the
// library's card, which names the folder without removing anything, says
// search still works, and names the library so the page links its card.
func TestNoSourceFolderPointsToOriginalsVia(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	dir := t.TempDir()
	kbRoot, ix := filepath.Join(dir, "kb"), filepath.Join(dir, "ix")
	os.MkdirAll(kbRoot, 0o755)
	put(t, filepath.Join(ix, "libraries.json"), "[]")
	h := sha256.Sum256([]byte("single"))
	userDir := filepath.Join(ix, "users", hex.EncodeToString(h[:])[:16])
	ub, _ := json.Marshal([]map[string]any{{"id": "u-nosrc", "label": "Proj", "transport": "ssh", "site": "me@gufi-host", "destination": "me@gufi-host",
		"port": nil, "resource": "x", "sourceDir": "", "sourceRoot": nil, "indexRoot": filepath.Join(dir, "gufihost", "idx"), "gufiBin": "",
		"shell": true, "fullText": true, "state": "ready", "run": nil, "error": nil, "builtAt": time.Now().UTC().Format(time.RFC3339), "directories": 2, "files": 3, "scheduler": nil}})
	put(t, filepath.Join(userDir, "libraries.json"), string(ub))
	put(t, filepath.Join(userDir, "owner"), "single")
	t.Setenv("HOME", dir)
	env := map[string]string{"KB_ROOT": kbRoot, "INDEX_BASE": ix, "GUFI_BIN": filepath.Join(dir, "no-gufi"), "STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0", "HOST": "127.0.0.1"}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
	pool, _ := remote.Shared(a, func() remote.Options {
		return remote.Options{IndexBase: ix, Getenv: func(string) string { return "" },
			SSHLocal: func([]string, time.Duration) remote.LocalResult { return remote.LocalResult{Code: 255} },
		}
	})
	t.Cleanup(pool.Close)
	mux := http.NewServeMux()
	kb.Register(mux, a)
	Register(mux, a)

	said := func(what, u string) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", u, nil))
		var body struct {
			Error        string `json:"error"`
			SourceFolder *struct {
				Library string `json:"library"`
				Set     bool   `json:"set"`
			} `json:"sourceFolder"`
		}
		json.Unmarshal(w.Body.Bytes(), &body)
		if w.Code != 409 {
			t.Fatalf("%s: %d %s", what, w.Code, w.Body.String())
		}
		for _, want := range []string{"Search still finds them", "Originals via, Set"} {
			if !strings.Contains(body.Error, want) {
				t.Fatalf("%s: %q does not say %q", what, body.Error, want)
			}
		}
		if strings.Contains(body.Error, "remove") {
			t.Fatalf("%s: %q still says to remove the library", what, body.Error)
		}
		if body.SourceFolder == nil || body.SourceFolder.Library != "u-nosrc" || !body.SourceFolder.Set {
			t.Fatalf("%s: no link to the library's card: %s", what, w.Body.String())
		}
	}
	said("file", "/api/kb/file?library=u-nosrc&path=a/b.md")
	said("file in all", "/api/kb/file?library=all&path=u-nosrc/a/b.md")
	said("download", "/api/kb/download?library=u-nosrc&path=a/b.md")

	// The assistant's read_original reads the same words.
	s := New(a)
	viewer := "single"
	l, err := s.Reg.Get(context.Background(), "u-nosrc", "", &viewer)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.OpenOriginal(context.Background(), l, "a/b.md", &viewer)
	if err == nil || !strings.Contains(err.Error(), "Originals via, Set") || strings.Contains(err.Error(), "remove") {
		t.Fatalf("read_original: %v", err)
	}
}

// Where the person may not set Originals via, their own library is added
// again with its folder (nobody may set it on a Studio with sign-in), and
// any other is named by whoever runs the Studio.
func TestNoSourceFolderForWhoMayNotSetIt(t *testing.T) {
	base := apierr.New(409, "%s", "the library's folder on that host is not known, so its files cannot be opened here. Search still finds them, from its index.")
	for _, c := range []struct {
		own  bool
		want string
	}{
		{true, "remove the library and add it again with its source directory"},
		{false, "ask whoever runs this Studio to name the folder"},
	} {
		err := folderUnknownFor(base, "lib", false, c.own)
		var ae *apierr.Error
		if !errors.As(err, &ae) || ae.Status != 409 || !strings.Contains(ae.Message, c.want) || !strings.HasPrefix(ae.Message, base.Message) {
			t.Fatalf("own %v: %v", c.own, err)
		}
		if f, _ := ae.Fields["sourceFolder"].(map[string]any); f["library"] != "lib" || f["set"] != false {
			t.Fatalf("own %v: %v", c.own, ae.Fields)
		}
	}
}
