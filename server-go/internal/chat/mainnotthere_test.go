package chat

import (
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
	for _, c := range []struct {
		name, mark string
		index      bool
		made       bool
	}{
		{name: "never indexed", made: true},
		{name: "an index of another folder of the same name", mark: "/elsewhere/kb", index: true, made: true},
		{name: "indexed", mark: "kb", index: true, made: false},
		{name: "indexed before the mark was kept", index: true, made: false},
	} {
		t.Run(c.name, func(t *testing.T) {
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
			if c.index {
				os.MkdirAll(cfg.GufiIndex, 0o755)
				os.WriteFile(filepath.Join(cfg.GufiIndex, "db.db"), nil, 0o644)
			}
			if c.mark != "" {
				mark := c.mark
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
			r := httptest.NewRequest("POST", "/api/chat/stream", nil)
			out, _ := Default.executeInGo(r, "write_kb_file", `{"path":"notes/first.md","content":"# First\n"}`, ToolCtx{ConversationID: sp("c-first")})
			_, statErr := os.Stat(filepath.Join(kb, "notes", "first.md"))
			if c.made {
				if out == nil || out.Failed || strings.HasPrefix(out.Result, "Tool error") || statErr != nil {
					t.Fatalf("the first write: %+v, %v", out, statErr)
				}
				return
			}
			if out == nil || !strings.Contains(out.Result, libraries.FolderGone) {
				t.Fatalf("the write where the folder was indexed: %+v", out)
			}
			if _, err := os.Stat(kb); err == nil {
				t.Fatal("the main folder made again")
			}
		})
	}
}
