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
)

// A copy or move whose files are none of them there changes nothing: the
// folder it names is made only once there is a file to put in it.
func TestACopyOrMoveOfNothingMakesNoFolder(t *testing.T) {
	dir := t.TempDir()
	kb := filepath.Join(dir, "kb")
	os.MkdirAll(filepath.Join(kb, "set000"), 0o755)
	os.WriteFile(filepath.Join(kb, "set000", "note00002.txt"), []byte("two"), 0o644)
	t.Setenv("PW_CLI", filepath.Join(dir, "no-pw"))
	cfg, _ := config.Load(func(k string) string {
		return map[string]string{"INDEX_BASE": filepath.Join(dir, "ix"), "KB_ROOT": kb, "STUDIO_WEB_DIST": filepath.Join(dir, "web")}[k]
	})
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	mux := http.NewServeMux()
	kbpkg.Register(mux, a)
	Register(mux, a)
	m := Default
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	exists := func(p string) bool { _, err := os.Stat(filepath.Join(kb, p)); return err == nil }

	for _, c := range []struct{ tool, args, nothing string }{
		{"copy_kb_files", `{"paths":["set000/note00001.txt"],"dest":"notes/set001"}`, "Nothing was copied."},
		{"move_kb_files", `{"paths":["set000/note00001.txt"],"dest":"notes/set001"}`, "Nothing was moved."},
		{"move_kb_files", `{"paths":["set000/note00001.txt"],"dest":"notes/set001","name":"one.txt"}`, "Nothing was moved."},
	} {
		out, _ := m.executeInGo(r, c.tool, c.args, ToolCtx{})
		if out == nil || !out.Failed || !strings.Contains(out.Result, "Skipped set000/note00001.txt: note00001.txt is not there") || !strings.Contains(out.Result, c.nothing) {
			t.Errorf("%s %s: %+v", c.tool, c.args, out)
		}
		if exists("notes") {
			t.Fatalf("%s %s made the folder it names with nothing to put in it", c.tool, c.args)
		}
	}

	// One file there of two: the folder is made and the file goes in it.
	out, _ := m.executeInGo(r, "copy_kb_files", `{"paths":["set000/note00001.txt","set000/note00002.txt"],"dest":"notes/set001"}`, ToolCtx{})
	if out.Failed || !exists("notes/set001/note00002.txt") || !strings.Contains(out.Result, "Skipped set000/note00001.txt") {
		t.Errorf("copy of one there: %+v", out)
	}
	out, _ = m.executeInGo(r, "move_kb_files", `{"paths":["set000/note00002.txt"],"dest":"done/set001"}`, ToolCtx{})
	if out.Failed || !exists("done/set001/note00002.txt") || exists("set000/note00002.txt") {
		t.Errorf("move of one there: %+v", out)
	}
}

// The same in a person's space.
func TestACopyOrMoveOfNothingMakesNoFolderInASpace(t *testing.T) {
	b := newWhereBed(t)
	r := b.req(false)
	for _, c := range []struct{ tool, args, nothing string }{
		{"copy_kb_files", `{"paths":["My library/set000/note00001.txt"],"dest":"My library/notes/set001"}`, "Nothing was copied."},
		{"move_kb_files", `{"paths":["My library/set000/note00001.txt"],"dest":"My library/notes/set001"}`, "Nothing was moved."},
	} {
		out := b.call(r, "c-none", c.tool, c.args)
		if !out.Failed || !strings.Contains(out.Result, "Skipped ") || !strings.Contains(out.Result, "set000/note00001.txt") || !strings.Contains(out.Result, c.nothing) {
			t.Errorf("%s: %+v", c.tool, out)
		}
		if b.space.dirs["space-ada:notes/set001"] {
			t.Fatalf("%s made the folder it names with nothing to put in it", c.tool)
		}
	}
	out := b.call(r, "c-none", "move_kb_files", `{"paths":["My library/notes/idea.md"],"dest":"My library/notes/set001"}`)
	if out.Failed || !b.space.dirs["space-ada:notes/set001"] || b.space.files["space-ada:notes/set001/idea.md"] == "" {
		t.Errorf("move of one there: %+v", out)
	}
}
