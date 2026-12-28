package chat

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libapi"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// A main folder not there: a first write makes it where it was never
// indexed, as before, also where the index under its base name is another
// folder's (a mark naming that folder, as after Change folder before the
// old index is put aside). Where it was indexed, the write is refused and
// the folder is not made again (config.MainIndexedBefore).
func TestAFirstWriteMakesAMainFolderNeverIndexed(t *testing.T) {
	for _, way := range []string{"write_kb_file", "New file"} {
		for _, c := range mainNotThereCases {
			t.Run(way+"/"+c.name, func(t *testing.T) {
				mux, kb := mainNotThere(t, c.mark, c.index)
				var failed bool
				var said string
				if way == "write_kb_file" {
					r := httptest.NewRequest("POST", "/api/chat/stream", nil)
					out, _ := Default.executeInGo(r, "write_kb_file", `{"path":"notes/first.md","content":"# First\n"}`, ToolCtx{ConversationID: sp("c-first")})
					failed = out == nil || out.Failed || strings.HasPrefix(out.Result, "Tool error")
					if out != nil {
						said = out.Result
					}
				} else {
					// Library, + Add, New file.
					rec := httptest.NewRecorder()
					req := httptest.NewRequest("PUT", "/api/kb/text?path=notes/first.md&base=none", strings.NewReader("# First\n"))
					req.Header.Set("Content-Type", "application/octet-stream")
					mux.ServeHTTP(rec, req)
					failed, said = rec.Code != 200, rec.Body.String()
				}
				_, statErr := os.Stat(filepath.Join(kb, "notes", "first.md"))
				if c.made {
					if failed || statErr != nil {
						t.Fatalf("the first write: %s, %v", said, statErr)
					}
					return
				}
				if !strings.Contains(said, libraries.FolderGone) {
					t.Fatalf("the write where the folder was indexed: %s", said)
				}
				if _, err := os.Stat(kb); err == nil {
					t.Fatal("the main folder made again")
				}
			})
		}
	}
}

// Opening or saving a file of a main folder not there says the file is
// not there, as for any file gone, and makes nothing.
func TestAFileOfAMainFolderNotThereIsNotThere(t *testing.T) {
	mux, kb := mainNotThere(t, "", false)
	for _, c := range []struct{ method, url string }{
		{"GET", "/api/kb/text?path=notes/first.md"},
		{"PUT", "/api/kb/text?path=notes/first.md&base=" + kbpkg.TextVersion([]byte("x"))},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(c.method, c.url, strings.NewReader("# First\n"))
		req.Header.Set("Content-Type", "application/octet-stream")
		mux.ServeHTTP(rec, req)
		if rec.Code != 404 && rec.Code != 409 || strings.Contains(rec.Body.String(), "internal") {
			t.Errorf("%s: %d %s", c.method, rec.Code, rec.Body.String())
		}
	}
	if _, err := os.Stat(kb); err == nil {
		t.Fatal("the main folder made")
	}
}

// The listing says a main folder not there and never indexed is not made
// yet, writable, and says it no more once it is there: the page follows
// it (the card reads the folder again), as it follows one gone and back.
// One indexed and gone is missing instead.
func TestTheListingSaysAMainFolderNotMadeYet(t *testing.T) {
	for _, c := range mainNotThereCases {
		t.Run(c.name, func(t *testing.T) {
			mux, kb := mainNotThere(t, c.mark, c.index)
			main := func() map[string]any {
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/libraries", nil))
				var out struct{ Libraries []map[string]any }
				json.Unmarshal(rec.Body.Bytes(), &out)
				for _, l := range out.Libraries {
					if l["primary"] == true {
						return l
					}
				}
				t.Fatalf("no main library: %d %s", rec.Code, rec.Body.String())
				return nil
			}
			l := main()
			if c.made {
				if l["notMade"] != kb || l["missing"] != nil || l["writable"] != true {
					t.Fatalf("not there, never indexed: %v", l)
				}
			} else if l["notMade"] != nil || l["missing"] != kb || l["writable"] != false {
				t.Fatalf("indexed and gone: %v", l)
			}
			if err := os.MkdirAll(kb, 0o755); err != nil {
				t.Fatal(err)
			}
			if l = main(); l["notMade"] != nil || l["missing"] != nil {
				t.Fatalf("there: %v", l)
			}
		})
	}
}

var mainNotThereCases = []struct {
	name, mark string
	index      bool
	made       bool
}{
	{name: "never indexed", made: true},
	{name: "an index of another folder of the same name", mark: "/elsewhere/kb", index: true, made: true},
	{name: "indexed", mark: "kb", index: true, made: false},
	{name: "indexed before the mark was kept", index: true, made: false},
}

// mainNotThere is a Studio whose main folder is not there, with an index
// and a mark as asked ("kb" names the main folder), and its main folder.
func mainNotThere(t *testing.T, mark string, index bool) (*http.ServeMux, string) {
	t.Helper()
	dir := t.TempDir()
	kb := filepath.Join(dir, "kb")
	ix := filepath.Join(dir, "ix")
	os.MkdirAll(filepath.Join(dir, "web"), 0o755)
	env := map[string]string{"INDEX_BASE": ix, "KB_ROOT": kb, "STUDIO_NODE": "off", "HOME": dir,
		"GUFI_BIN": filepath.Join(dir, "no-gufi"), "STUDIO_WEB_DIST": filepath.Join(dir, "web"), "SWEEP_INTERVAL_SEC": "0"}
	for k, v := range env {
		t.Setenv(k, v)
	}
	t.Setenv("PW_CLI", filepath.Join(dir, "no-pw"))
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if index {
		os.MkdirAll(cfg.GufiIndex, 0o755)
		os.WriteFile(filepath.Join(cfg.GufiIndex, "db.db"), nil, 0o644)
	}
	if mark != "" {
		if mark == "kb" {
			mark = kb
		}
		os.MkdirAll(cfg.IndexDir, 0o755)
		os.WriteFile(filepath.Join(cfg.IndexDir, config.RootMarkName), []byte(mark+"\n"), 0o644)
	}
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	prevR, prevW, prevA := kbpkg.LibraryResolver, kbpkg.MainWriter, kbpkg.MainAdder
	t.Cleanup(func() { kbpkg.LibraryResolver, kbpkg.MainWriter, kbpkg.MainAdder = prevR, prevW, prevA })
	mux := http.NewServeMux()
	kbpkg.Register(mux, a)
	libapi.Register(mux, a)
	Register(mux, a)
	return mux, kb
}
