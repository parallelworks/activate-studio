package chat

import (
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/workflows"
)

// TestEveryToolIsInTheTable: each tool the Studio's code runs has its line
// in foldergate.Tools, and the table names no tool the Studio no longer has.
// A new tool fails here until it says what it does with the shared library.
func TestEveryToolIsInTheTable(t *testing.T) {
	for name := range goExecutors {
		if _, ok := foldergate.Tools[name]; !ok {
			t.Errorf("tool %s is not in foldergate.Tools", name)
		}
	}
	for name := range foldergate.Tools {
		if _, ok := goExecutors[name]; !ok {
			t.Errorf("foldergate.Tools names %s, which is no tool", name)
		}
	}
}

// TestToolsWithFolderPermissionsOff: with the setting off no tool call is
// stopped, whatever library it names.
func TestToolsWithFolderPermissionsOff(t *testing.T) {
	m, _, _, _ := newTestModule(t, nil)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	for _, on := range []bool{false, false} {
		m.A.SetFolderState(foldersState(on))
		for name := range goExecutors {
			for _, lib := range []any{nil, "kb", "all", []any{"kb"}} {
				if o := m.folderRefusal(r, name, map[string]any{"library": lib}, ToolCtx{}, false, false); o != nil {
					t.Errorf("%s (library %v) stopped with the setting off: %s", name, lib, o.Result)
				}
			}
		}
		if o := m.folderRefusal(r, "a_custom_tool", nil, ToolCtx{}, true, false); o != nil {
			t.Errorf("custom tool stopped with the setting off")
		}
	}
}

// TestToolsWithFolderPermissionsOn: with the setting on, a tool that reads
// or changes the shared library and is not built for it refuses with a plain
// reason, before it runs; the same call naming another library, and the
// tools that do not touch the library, run as before.
func TestToolsWithFolderPermissionsOn(t *testing.T) {
	m := twoLibraries(t)
	m.A.SetFolderState(app.FoldersOn)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	names := make([]string, 0, len(foldergate.Tools))
	for name := range foldergate.Tools {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		e := foldergate.Tools[name]
		stops := e.Reach != foldergate.None && e.Piece > foldergate.Built
		cases := []struct {
			args  map[string]any
			ctx   ToolCtx
			about bool // the call is about the shared library
		}{
			{map[string]any{"library": "kb"}, ToolCtx{}, true},
			{map[string]any{}, ToolCtx{}, true},                               // none named: the shared library
			{map[string]any{"library": "all"}, ToolCtx{}, true},               // every library
			{map[string]any{}, ToolCtx{Library: []string{"all"}}, true},       // a chat over every library
			{map[string]any{"library": "no-such-library"}, ToolCtx{}, true},   // not known: counted in
			{map[string]any{"library": "desktop"}, ToolCtx{}, false},          // another library
			{map[string]any{"library": "Desktop"}, ToolCtx{}, false},          // by its name
			{map[string]any{}, ToolCtx{Library: []string{"projects"}}, false}, // a chat over another library
		}
		if e.Target == foldergate.Location {
			// The person's own libraries' locations, as transfers knows them.
			t.Cleanup(foldergate.SetLookup(foldergate.Location, func(_ *http.Request, loc string) (string, bool) {
				if strings.HasPrefix(loc, "library:desktop") {
					return "desktop", true
				}
				return "", false
			}))
			cases = []struct {
				args  map[string]any
				ctx   ToolCtx
				about bool
			}{
				{map[string]any{"location": "library:kb"}, ToolCtx{}, true},
				{map[string]any{"source": "library:kb/Projects", "destination": "bucket:b"}, ToolCtx{}, true},
				{map[string]any{"source": map[string]any{"location": "library:kb", "path": "a"}}, ToolCtx{}, true},
				{map[string]any{"location": "library:someone-elses"}, ToolCtx{}, true}, // not the person's: counted in
				{map[string]any{"location": "library:desktop"}, ToolCtx{}, false},
			}
		}
		// A tool that works in one place works in the shared library where
		// the call names no library, whatever the chat's scope (toolPlace);
		// a move, copy or rename with no paths (as here) is in it too
		// (opPlace), and a delete always is, but in a bucket.
		inMain := map[string]bool{"write_kb_file": true, "edit_kb_file": true}
		always := map[string]bool{"copy_kb_files": true, "move_kb_files": true, "rename_kb_file": true, "delete_kb_files": true}
		for _, c := range cases {
			about := c.about || inMain[name] && c.args["library"] == nil || always[name]
			want := stops && (about || e.Target == foldergate.Shared || e.Target == foldergate.Unknown)
			args := map[string]any{}
			for k, v := range c.args {
				args[k] = v
			}
			o := m.folderRefusal(r, name, args, c.ctx, false, false)
			switch {
			case want && o == nil:
				t.Errorf("%s %v %v: ran on the shared library with the setting on", name, c.args, c.ctx.Library)
			case want && (!o.Failed || !strings.Contains(o.Result, "folders' permissions")):
				t.Errorf("%s: refusal %+v gives no plain reason", name, o)
			case !want && o != nil:
				t.Errorf("%s %v %v: stopped though it is not about the shared library: %s", name, c.args, c.ctx.Library, o.Result)
			}
		}
	}
	// Stopped through the tool runner too, before the tool runs.
	if o, ok := m.executeInGo(r, "list_kb_dir", `{"path":"","library":"kb"}`, ToolCtx{}); !ok || !o.Failed || o.Summary != "folder permissions" {
		t.Errorf("executeInGo list_kb_dir: %+v", o)
	}
	// A tool the table does not know, and a command from Settings, stop;
	// an attached MCP server's tool does not reach the library.
	if o := m.folderRefusal(r, "no_such_tool", nil, ToolCtx{}, false, false); o == nil {
		t.Error("an unlisted tool ran with the setting on")
	}
	if o := m.folderRefusal(r, "a_custom_tool", nil, ToolCtx{}, true, false); o == nil {
		t.Error("a custom tool ran with the setting on")
	}
	if o := m.folderRefusal(r, "remote_tool", nil, ToolCtx{}, false, true); o != nil {
		t.Errorf("an MCP server's tool stopped: %s", o.Result)
	}
}

// TestToolSecondLine: where the tool table is wrong about a tool, the
// place where the call's library becomes the shared one refuses it all the
// same while the setting is on.
func TestToolSecondLine(t *testing.T) {
	m := twoLibraries(t)
	m.A.SetFolderState(app.FoldersOn)
	os.WriteFile(filepath.Join(m.A.Cfg.KBRoot, "a.txt"), []byte("SHARED-TEXT-1187"), 0o644)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	for _, c := range []struct{ tool, args string }{
		{"list_kb_dir", `{"path":"","library":"kb"}`},
		{"read_original", `{"path":"a.txt","library":"kb"}`},
		{"read_kb_file", `{"path":"a.txt"}`},
		{"search_kb", `{"query":"x","library":"kb"}`},
		{"write_kb_file", `{"path":"b.txt","content":"x","library":"kb"}`},
		{"show_in_viewer", `{"target":"a.txt"}`},
	} {
		was := foldergate.Tools[c.tool]
		foldergate.Tools[c.tool] = foldergate.Entry{}
		o, ok := m.executeInGo(r, c.tool, c.args, ToolCtx{})
		foldergate.Tools[c.tool] = was
		if !ok || o == nil || !(o.Failed || o.Summary == "error") || !strings.Contains(o.Result, "folders' permissions") || strings.Contains(o.Result, "SHARED-TEXT-1187") {
			t.Errorf("%s with the tool marked as reading nothing: %+v", c.tool, o)
		}
	}
}

// The chat's attachments in the shared library: listed, downloaded and
// deleted as before with the setting off; left out of the list and refused
// with it on, as the server marks a request whose route does not read the
// shared library as the person yet.
func TestSharedAttachmentsWithFolderPermissions(t *testing.T) {
	m, srv, _, _ := newTestModule(t, nil)
	dir := filepath.Join(m.A.Cfg.KBRoot, "uploads", "chat")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "note.txt"), []byte("SHARED-ATTACHMENT-6610"), 0o644)
	id := encodeAttachID("uploads/chat/note.txt")
	h := srv.Config.Handler
	do := func(closed bool, method, path string) (int, string) {
		r := httptest.NewRequest(method, path, nil)
		if closed {
			pattern := map[string]string{"GET": "GET /api/chat/attachments/{id}/download", "DELETE": "DELETE /api/chat/attachments/{id}"}[method]
			if path == "/api/chat/attachments" {
				pattern = "GET /api/chat/attachments"
			}
			r = r.WithContext(foldergate.Close(r.Context(), foldergate.ClosedFor(foldergate.Routes[pattern], true)))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	if code, body := do(false, "GET", "/api/chat/attachments"); code != 200 || !strings.Contains(body, "note.txt") {
		t.Fatalf("setting off: list %d %s", code, body)
	}
	if code, body := do(false, "GET", "/api/chat/attachments/"+id+"/download"); code != 200 || body != "SHARED-ATTACHMENT-6610" {
		t.Fatalf("setting off: download %d %s", code, body)
	}
	if code, body := do(true, "GET", "/api/chat/attachments"); code != 200 || strings.Contains(body, "note.txt") {
		t.Errorf("setting on: list %d %s", code, body)
	}
	if code, body := do(true, "GET", "/api/chat/attachments/"+id+"/download"); code != 403 || strings.Contains(body, "SHARED-ATTACHMENT-6610") {
		t.Errorf("setting on: download %d %s", code, body)
	}
	if code, body := do(true, "DELETE", "/api/chat/attachments/"+id); code != 403 {
		t.Errorf("setting on: delete %d %s", code, body)
	}
	if _, err := os.Stat(filepath.Join(dir, "note.txt")); err != nil {
		t.Errorf("setting on: the attachment was removed")
	}
	// Work no request the route table let through is behind (a request
	// with neither mark) is refused while the setting is on.
	m.A.SetFolderState(app.FoldersOn)
	if code, body := do(false, "GET", "/api/chat/attachments/"+id+"/download"); code != 403 || strings.Contains(body, "SHARED-ATTACHMENT-6610") {
		t.Errorf("setting on, unmarked: download %d %s", code, body)
	}
}

// foldersState is the folder state of the setting on or off.
func foldersState(on bool) app.FolderState {
	if on {
		return app.FoldersOn
	}
	return app.FoldersOff
}

// The files an agent left in its workspace in the shared library are
// listed with its status: with the setting off as before, and not for a
// request the gate did not let through to the shared library.
func TestAgentLibraryFilesSecondLine(t *testing.T) {
	m := twoLibraries(t)
	ws := filepath.Join(m.A.Cfg.KBRoot, "agents", "w1")
	os.MkdirAll(ws, 0o755)
	os.WriteFile(filepath.Join(ws, "SHARED-NAME-4471.md"), []byte("x"), 0o644)
	st := jsonv.NewObject("status", "finished", "workspace", ws)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	if got := m.agentLibraryFiles(r, st); !strings.Contains(got, "SHARED-NAME-4471") {
		t.Fatalf("setting off: %q", got)
	}
	for _, s := range []app.FolderState{app.FoldersOn, app.FoldersNotKnown} {
		m.A.SetFolderState(s)
		if got := m.agentLibraryFiles(r, st); got != "" {
			t.Errorf("%v: %q", s, got)
		}
	}
}

// validate_workflow reads a workflow from the shared library by its path:
// with the setting off as before, and not for a request the gate did not
// let through.
func TestValidateWorkflowSecondLine(t *testing.T) {
	m := twoLibraries(t)
	workflows.Register(http.NewServeMux(), m.A, platform.Of(m.A))
	os.WriteFile(filepath.Join(m.A.Cfg.KBRoot, "wf.yaml"), []byte("SHARED-TEXT-5520: [\n"), 0o644)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	o, _ := m.executeInGo(r, "validate_workflow", `{"path":"wf.yaml"}`, ToolCtx{})
	if o == nil || !strings.Contains(o.Result, "Not parseable") {
		t.Fatalf("setting off: %+v", o)
	}
	for _, s := range []app.FolderState{app.FoldersOn, app.FoldersNotKnown} {
		m.A.SetFolderState(s)
		was := foldergate.Tools["validate_workflow"]
		foldergate.Tools["validate_workflow"] = foldergate.Entry{}
		o, _ := m.executeInGo(r, "validate_workflow", `{"path":"wf.yaml"}`, ToolCtx{})
		foldergate.Tools["validate_workflow"] = was
		if o == nil || !strings.Contains(o.Result, "folders' permissions") || strings.Contains(o.Result, "Not parseable") {
			t.Errorf("%v, the tool marked as reading nothing: %+v", s, o)
		}
	}
}

// A Studio with no sign-in runs piko in the shared library's folder as the
// Studio. Should the setting be on there (turned on while it had sign-in),
// no session is given that folder; with the setting off, as before.
func TestPWCodeWithoutSignInSecondLine(t *testing.T) {
	m, _ := pwModule(t, &fakePW{}, nil)
	if m.A.Cfg.AuthEnabled() {
		t.Fatal("the bed has sign-in")
	}
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	if tg, err := m.pwcodeTarget(r.Context(), r, nil); err != nil || tg.workspace != m.A.Cfg.KBRoot {
		t.Fatalf("setting off: %+v %v", tg, err)
	}
	for _, st := range []app.FolderState{app.FoldersOn, app.FoldersNotKnown} {
		m.A.SetFolderState(st)
		if tg, err := m.pwcodeTarget(r.Context(), r, nil); err == nil {
			t.Errorf("%v: a session in %s", st, tg.workspace)
		}
	}
}

// The /v1 endpoint's retrieval reads the shared library's text as the
// Studio: not for a request the gate did not let through.
func TestRetrievalSecondLine(t *testing.T) {
	m := twoLibraries(t)
	if _, err := os.Stat("/opt/gufi/bin/gufi_query"); err != nil {
		t.Skip("no GUFI here")
	}
	m.A.Cfg.GufiBin = "/opt/gufi/bin"
	os.MkdirAll(m.A.Cfg.GufiIndex, 0o755)
	if m.Corpus == nil || !m.A.Cfg.GufiAvailable() {
		t.Fatal("no corpus")
	}
	r := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	// The bed's engine has no GUFI of its own, so the reading itself fails:
	// what matters is whether the gate refused it first.
	if _, _, err := m.retrieve(r, "x", 3, nil); err != nil && strings.Contains(err.Error(), "folders' permissions") {
		t.Fatalf("setting off: %v", err)
	}
	m.A.SetFolderState(app.FoldersOn)
	if _, c, err := m.retrieve(r, "x", 3, nil); err == nil || c != nil || !strings.Contains(err.Error(), "folders' permissions") {
		t.Errorf("setting on: %v %v", c, err)
	}
}

// Every place that asks whether it may write or add to the shared library
// (mainLibraryWritable, mainLibraryAddable: where a file goes, the harness's and an agent's
// folder) is told no for a request the gate did not let through, and yes
// as before with the setting off.
func TestMainLibraryWritableSecondLine(t *testing.T) {
	m := twoLibraries(t)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	if err := mainLibraryWritable(r); err != nil {
		t.Fatalf("setting off: %v", err)
	}
	if err := mainLibraryWritable(nil); err != nil {
		t.Fatalf("setting off, no request: %v", err)
	}
	if err := mainLibraryAddable(r); err != nil {
		t.Fatalf("setting off, adding: %v", err)
	}
	for _, st := range []app.FolderState{app.FoldersOn, app.FoldersNotKnown} {
		m.A.SetFolderState(st)
		if err := mainLibraryWritable(r); err == nil || !strings.Contains(err.Error(), "folders' permissions") {
			t.Errorf("%v: %v", st, err)
		}
		if err := mainLibraryWritable(nil); err == nil {
			t.Errorf("%v, no request: writable", st)
		}
		if err := mainLibraryAddable(r); err == nil || !strings.Contains(err.Error(), "folders' permissions") {
			t.Errorf("%v, adding: %v", st, err)
		}
		if err := mainLibraryAddable(nil); err == nil {
			t.Errorf("%v, adding with no request: addable", st)
		}
	}
}

// list_libraries says of the shared library what is true for the person
// asking: read and write to whoever may change it, read only with the
// reason to an administrator who may not, and the gate's sentence where
// this chat may not open it, administrator or not.
func TestListLibrariesSaysWhatIsTrueOfTheSharedLibrary(t *testing.T) {
	m, _, _, _ := newTestModule(t, map[string]string{"AUTH_JWKS_URL": "http://127.0.0.1:9/jwks", "STUDIO_ADMINS": "boss"})
	kbpkg.Register(http.NewServeMux(), m.A)
	os.MkdirAll(m.A.Cfg.KBRoot, 0o755)
	// boss may change the shared library; no one else.
	prevW := kbpkg.MainWriter
	kbpkg.MainWriter = func(r *http.Request) (bool, string) {
		if u := auth.UserOf(r); u != nil && u.ID == "boss" {
			return true, ""
		}
		return false, "On a Studio with sign-in, the main library is read only: only its administrators change it."
	}
	t.Cleanup(func() { kbpkg.MainWriter = prevW })
	as := func(who string, open bool) *http.Request {
		r := auth.WithUser(httptest.NewRequest("POST", "/api/chat/stream", nil), &auth.User{ID: who, Username: who})
		if open {
			r = r.WithContext(foldergate.Open(r.Context()))
		}
		return r
	}
	const others = "only its administrators change it"
	for _, c := range []struct {
		st         app.FolderState
		who        string
		open       bool
		want, nope string
	}{
		{app.FoldersOff, "boss", false, "read and write", "read only"},
		{app.FoldersOff, "ada", false, others, "read and write"},
		{app.FoldersOn, "boss", true, "read and write", "read only"},
		{app.FoldersOn, "boss", false, "not open to this chat", others},
		{app.FoldersOn, "ada", false, "not open to this chat", others},
		{app.FoldersNotKnown, "boss", false, "not open to this chat", others},
	} {
		m.A.SetFolderState(c.st)
		got := m.sharedKind(as(c.who, c.open))
		if !strings.Contains(got, c.want) || strings.Contains(got, c.nope) {
			t.Errorf("%v %s open=%v: %q", c.st, c.who, c.open, got)
		}
	}
}
