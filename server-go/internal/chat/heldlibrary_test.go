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
)

// A folder library the person set Read and write whose folder a sync found
// empty and another than the one indexed: the assistant's write there is
// refused with the hold's sentence, as one in My library is, not as if the
// library were Read only.
func TestTheAssistantsWriteInAHeldFolderLibrarySaysWhy(t *testing.T) {
	dir := t.TempDir()
	kb, drive := filepath.Join(dir, "kb"), filepath.Join(dir, "drive")
	for _, d := range []string{kb, drive, filepath.Join(dir, "ix", "drive-index"), filepath.Join(dir, "web")} {
		os.MkdirAll(d, 0o755)
	}
	os.WriteFile(filepath.Join(dir, "ix", "drive-index", "db.db"), nil, 0o644)
	defs, _ := json.Marshal([]map[string]any{
		{"id": "drive", "label": "Drive", "indexRoot": filepath.Join(dir, "ix", "drive-index"), "sourceRoot": drive,
			"build": map[string]any{"state": "ready", "folderEmpty": true, "folderOther": true}, "write": true},
	})
	os.WriteFile(filepath.Join(dir, "ix", "libraries.json"), defs, 0o644)
	env := map[string]string{"INDEX_BASE": filepath.Join(dir, "ix"), "KB_ROOT": kb, "STUDIO_NODE": "off", "HOME": dir,
		"GUFI_BIN": filepath.Join(dir, "no-gufi"), "STUDIO_WEB_DIST": filepath.Join(dir, "web"), "SWEEP_INTERVAL_SEC": "0"}
	for k, v := range env {
		t.Setenv(k, v)
	}
	t.Setenv("PW_CLI", filepath.Join(dir, "no-pw"))
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	prevR, prevW, prevA := kbpkg.LibraryResolver, kbpkg.MainWriter, kbpkg.MainAdder
	t.Cleanup(func() { kbpkg.LibraryResolver, kbpkg.MainWriter, kbpkg.MainAdder = prevR, prevW, prevA })
	mux := http.NewServeMux()
	kbpkg.Register(mux, a)
	libapi.Register(mux, a)
	Register(mux, a)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	why := drive + " is empty and is not the folder that was indexed, so its drive is probably not connected. Connect it, or press Rebuild to use the folder as it is."
	for _, args := range []string{`{"path":"Drive/assist.md","content":"x"}`, `{"path":"assist.md","library":"Drive","content":"x"}`} {
		out, _ := Default.executeInGo(r, "write_kb_file", args, ToolCtx{ConversationID: sp("c-held-lib")})
		if out == nil || out.Result != why {
			t.Errorf("%s: %+v", args, out)
		}
		if strings.Contains(out.Result, "read only") {
			t.Errorf("%s: called read only: %q", args, out.Result)
		}
	}
	if entries, _ := os.ReadDir(drive); len(entries) != 0 {
		t.Fatalf("written in the folder held: %v", entries)
	}
	// list_libraries says the same of it, not that it is read only.
	out, _ := Default.executeInGo(r, "list_libraries", `{}`, ToolCtx{ConversationID: sp("c-held-lib")})
	if out == nil || !strings.Contains(out.Result, "Drive, id drive (a folder on this computer; nothing is written in it now: "+strings.TrimSuffix(why, ".")+")") {
		t.Fatalf("list_libraries: %+v", out)
	}
	if line := out.Result[strings.Index(out.Result, "Drive, id drive"):]; strings.Contains(strings.SplitN(line, "\n", 2)[0], "read only") {
		t.Errorf("list_libraries calls it read only: %q", line)
	}
}
