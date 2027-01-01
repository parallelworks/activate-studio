package chat

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
)

const notKnownSays = "until its access setting is checked"

// While it is not known whether the shared library follows its folders'
// permissions, the assistant's tools on it are its administrators' alone:
// anyone else is refused every tool that reads or changes it, before it
// runs and again where its library becomes the shared one, and an
// administrator's call is decided as with the setting on.
func TestToolsWhileNotKnown(t *testing.T) {
	m, _, _, _ := newTestModule(t, map[string]string{"AUTH_JWKS_URL": "http://127.0.0.1:9/jwks", "PW_USER": "boss"})
	os.MkdirAll(m.A.Cfg.KBRoot, 0o755)
	os.WriteFile(filepath.Join(m.A.Cfg.KBRoot, "a.txt"), []byte("SHARED-TEXT-1187"), 0o644)
	req := func(who string) struct{ r *http.Request } {
		return struct{ r *http.Request }{auth.WithUser(httptest.NewRequest("POST", "/api/chat/stream", nil), &auth.User{ID: who, Username: who})}
	}
	names := make([]string, 0, len(foldergate.Tools))
	for name := range foldergate.Tools {
		names = append(names, name)
	}
	slices.Sort(names)
	asked := 0
	for _, name := range names {
		e := foldergate.Tools[name]
		args := func() map[string]any { return map[string]any{"library": "kb", "location": "library:kb"} }
		m.A.SetFolderState(app.FoldersNotKnown)
		o := m.folderRefusal(req("ada").r, name, args(), ToolCtx{}, false, false)
		if e.Reach != foldergate.None {
			asked++
			if o == nil || !o.Failed || !strings.Contains(o.Result, notKnownSays) {
				t.Errorf("%s on the shared library by a person who administers nothing, not known: %+v", name, o)
			}
		} else if o != nil {
			t.Errorf("%s reads nothing of the shared library, not known: %s", name, o.Result)
		}
		// The second line: every call of such a person is closed.
		if _, ctx := m.folderMark(req("ada").r, name, ToolCtx{}, false, false); ctx.closed == nil || !strings.Contains(ctx.closed.Reason, notKnownSays) {
			t.Errorf("%s by a person who administers nothing, not known: not closed (%+v)", name, ctx.closed)
		}
		// The administrator, as with the setting on.
		got := m.folderRefusal(req("boss").r, name, args(), ToolCtx{}, false, false)
		m.A.SetFolderState(app.FoldersOn)
		on := m.folderRefusal(req("boss").r, name, args(), ToolCtx{}, false, false)
		if (got == nil) != (on == nil) || got != nil && got.Result != on.Result {
			t.Errorf("%s by the administrator, not known: %+v; on: %+v", name, got, on)
		}
	}
	if asked < 20 {
		t.Fatalf("only %d tools asked", asked)
	}
	m.A.SetFolderState(app.FoldersNotKnown)
	// A tool the table does not know, and a command from Settings, stop;
	// an attached MCP server's tool does not reach the library.
	if o := m.folderRefusal(req("ada").r, "no_such_tool", nil, ToolCtx{}, false, false); o == nil || !strings.Contains(o.Result, notKnownSays) {
		t.Errorf("an unlisted tool, not known: %+v", o)
	}
	if o := m.folderRefusal(req("ada").r, "a_custom_tool", nil, ToolCtx{}, true, false); o == nil || !strings.Contains(o.Result, notKnownSays) {
		t.Errorf("a custom tool, not known: %+v", o)
	}
	if o := m.folderRefusal(req("ada").r, "remote_tool", nil, ToolCtx{}, false, true); o != nil {
		t.Errorf("an MCP server's tool, not known: %s", o.Result)
	}
	// Where the tool table is wrong about a tool, the place where the
	// call's library becomes the shared one refuses it all the same.
	for _, c := range []struct{ tool, args string }{
		{"list_kb_dir", `{"path":"","library":"kb"}`},
		{"read_original", `{"path":"a.txt","library":"kb"}`},
		{"read_kb_file", `{"path":"a.txt"}`},
		{"search_kb", `{"query":"x","library":"kb"}`},
	} {
		was := foldergate.Tools[c.tool]
		foldergate.Tools[c.tool] = foldergate.Entry{}
		o, ok := m.executeInGo(req("ada").r, c.tool, c.args, ToolCtx{})
		foldergate.Tools[c.tool] = was
		if !ok || o == nil || !strings.Contains(o.Result, notKnownSays) || strings.Contains(o.Result, "SHARED-TEXT-1187") {
			t.Errorf("%s with the tool marked as reading nothing, not known: %+v", c.tool, o)
		}
	}
	if _, err := os.Stat(filepath.Join(m.A.Cfg.KBRoot, "b.txt")); err == nil {
		t.Error("a file was written to the shared library")
	}
}
