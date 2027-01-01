package chat

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// A file written or added to says how many bytes it took, not how many
// characters: text past ASCII takes more than one byte a character.
func TestWriteKBFileSaysBytes(t *testing.T) {
	dir := t.TempDir()
	kb := filepath.Join(dir, "kb")
	os.MkdirAll(kb, 0o755)
	t.Setenv("PW_CLI", filepath.Join(dir, "no-pw"))
	cfg, _ := config.Load(func(k string) string {
		return map[string]string{"INDEX_BASE": filepath.Join(dir, "ix"), "KB_ROOT": kb, "STUDIO_WEB_DIST": filepath.Join(dir, "web")}[k]
	})
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	mux := http.NewServeMux()
	kbpkg.Register(mux, a)
	Register(mux, a)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)

	first, more := "Öl für die Pumpe: 3 Ä\n", "Zweite Zeile, grün\n"
	out, ok := Default.executeInGo(r, "write_kb_file", `{"path":"notes/öl.md","content":"`+strings.TrimSuffix(first, "\n")+`\n"}`, ToolCtx{})
	b, _ := os.ReadFile(filepath.Join(kb, "notes/öl.md"))
	if !ok || out.Failed || string(b) != first {
		t.Fatalf("%+v %q", out, b)
	}
	if want := "(" + strconv.Itoa(len(first)) + " bytes"; !strings.Contains(out.Result, want) {
		t.Errorf("wrote: %q, want %q (characters: %d)", out.Result, want, len([]rune(first)))
	}
	out, ok = Default.executeInGo(r, "write_kb_file", `{"path":"notes/öl.md","append":true,"content":"`+strings.TrimSuffix(more, "\n")+`\n"}`, ToolCtx{})
	if !ok || out.Failed {
		t.Fatalf("%+v", out)
	}
	if want := "(" + strconv.Itoa(len(more)) + " bytes; " + strconv.Itoa(len(first)+len(more)) + " bytes in all)"; !strings.Contains(out.Result, want) {
		t.Errorf("added: %q, want %q", out.Result, want)
	}
}
