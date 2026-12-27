package chat

import (
	"encoding/json"
	"io/fs"
	"log/slog"
	"maps"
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

// roBed is a Studio one person uses, with My library and three libraries
// of folders on this computer the Studio builds: ext-ro and old-ro left
// Read only, and ext-rw that the person chose Read and write for.
type roBed struct {
	m               *Module
	srv             *httptest.Server
	kb, ro, rw, ro2 string
	mainTop, roTop  map[string]string
}

func newROBed(t *testing.T) *roBed {
	dir := t.TempDir()
	b := &roBed{kb: filepath.Join(dir, "kb"), ro: filepath.Join(dir, "ro"), rw: filepath.Join(dir, "rw"), ro2: filepath.Join(dir, "ro2")}
	files := map[string]string{
		"kb/main.md":         "# Main\n",
		"kb/probe-both.md":   "in My library\n",
		"ro/a.md":            "alpha in the Read only library\n",
		"ro/probe-both.md":   "in the Read only library\n",
		"ro/sub/b.md":        "beta\n",
		"rw/c.md":            "gamma\n",
		"ro2/d.md":           "delta\n",
		"ix/ro2-index/db.db": "",
		"ix/ro-index/db.db":  "",
		"ix/rw-index/db.db":  "",
		"web/index.html":     "",
	}
	for rel, text := range files {
		p := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(text), 0o644)
	}
	defs, _ := json.Marshal([]map[string]any{
		{"id": "ext-ro", "label": "ext-ro", "indexRoot": filepath.Join(dir, "ix", "ro-index"), "sourceRoot": b.ro, "build": map[string]any{"state": "ready"}},
		{"id": "old-ro", "label": "old-ro", "indexRoot": filepath.Join(dir, "ix", "ro2-index"), "sourceRoot": b.ro2, "build": map[string]any{"state": "ready"}},
		{"id": "ext-rw", "label": "ext-rw", "indexRoot": filepath.Join(dir, "ix", "rw-index"), "sourceRoot": b.rw, "build": map[string]any{"state": "ready"}, "write": true},
	})
	os.WriteFile(filepath.Join(dir, "ix", "libraries.json"), defs, 0o644)
	env := map[string]string{"INDEX_BASE": filepath.Join(dir, "ix"), "KB_ROOT": b.kb, "STUDIO_NODE": "off", "HOME": dir,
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
	b.m = Default
	b.srv = httptest.NewServer(mux)
	t.Cleanup(b.srv.Close)

	// The libraries as the chat finds them: Read only, and Read and write.
	r := b.req()
	ro, ok := b.m.placeNamed(r, "ext-ro")
	if !ok || ro.lib.Writable || ro.lib.Local || ro.space {
		t.Fatalf("ext-ro: %v %+v", ok, ro.lib)
	}
	rw, ok := b.m.placeNamed(r, "ext-rw")
	if !ok || !rw.lib.Writable || !rw.lib.Local || !rw.space {
		t.Fatalf("ext-rw: %v %+v", ok, rw.lib)
	}
	b.mainTop, b.roTop = tree(t, b.kb), tree(t, b.ro)
	return b
}

func (b *roBed) req() *http.Request {
	return httptest.NewRequest("POST", "/api/chat/stream", nil)
}

func (b *roBed) call(t *testing.T, tool, args string) *Outcome {
	t.Helper()
	out, ok := b.m.executeInGo(b.req(), tool, args, ToolCtx{ConversationID: sp("c-ro")})
	if !ok || out == nil {
		t.Fatalf("%s: no outcome", tool)
	}
	return out
}

// unchanged fails when My library or the Read only library holds a file
// that is new, changed or gone, or a new folder.
func (b *roBed) unchanged(t *testing.T, what string) {
	t.Helper()
	if got := tree(t, b.kb); !maps.Equal(got, b.mainTop) {
		t.Errorf("%s: My library changed: %v", what, got)
	}
	if got := tree(t, b.ro); !maps.Equal(got, b.roTop) {
		t.Errorf("%s: the Read only library changed: %v", what, got)
	}
}

// tree is every file and folder under root, by path, with each file's
// text ("/" for a folder); the Studio's own hidden folders are left out.
func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == root {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			out[rel] = "/"
			return nil
		}
		data, _ := os.ReadFile(p)
		out[rel] = string(data)
		return nil
	})
	return out
}

func refusedReadOnly(out *Outcome) bool {
	return strings.Contains(out.Result, "ext-ro is read only here.")
}

// The assistant's own changes asked for a Read only library, by its library
// argument or at the front of the path, on a Studio one person uses: each
// is refused as Read only, and neither My library nor the library changes.
// Before, a write or a copy went to My library, and a path starting with
// the library's name made a folder of that name there.
func TestAChangeInAReadOnlyLibraryIsRefused(t *testing.T) {
	b := newROBed(t)
	calls := []struct{ name, tool, args string }{
		{"write, by library", "write_kb_file", `{"path":"assist-ro.md","content":"# New\n","library":"ext-ro"}`},
		{"write over, by library", "write_kb_file", `{"path":"a.md","content":"# Over\n","overwrite":true,"library":"ext-ro"}`},
		{"write over a file only My library has, by library", "write_kb_file", `{"path":"main.md","content":"# Over\n","overwrite":true,"library":"ext-ro"}`},
		{"append, by library", "write_kb_file", `{"path":"a.md","content":"more\n","append":true,"library":"ext-ro"}`},
		{"copy, by library", "copy_kb_files", `{"paths":["a.md"],"dest":"copies","library":"ext-ro"}`},
		{"copy of a file in both, by library", "copy_kb_files", `{"paths":["probe-both.md"],"dest":"/","library":"ext-ro"}`},
		{"edit, by library", "edit_kb_file", `{"path":"a.md","edits":[{"find":"alpha","replace":"omega"}],"library":"ext-ro"}`},
		{"move, by library", "move_kb_files", `{"paths":["a.md"],"dest":"sub","library":"ext-ro"}`},
		{"rename, by library", "rename_kb_file", `{"path":"a.md","name":"z.md","library":"ext-ro"}`},

		{"write, at the front", "write_kb_file", `{"path":"ext-ro/new.md","content":"# New\n"}`},
		{"write over, at the front", "write_kb_file", `{"path":"ext-ro/a.md","content":"# Over\n","overwrite":true}`},
		{"append, at the front", "write_kb_file", `{"path":"ext-ro/a.md","content":"more\n","append":true}`},
		{"copy, at the front", "copy_kb_files", `{"paths":["ext-ro/a.md"],"dest":"ext-ro/sub"}`},
		{"copy from My library into it", "copy_kb_files", `{"paths":["main.md"],"dest":"ext-ro"}`},
		{"copy from My library into a folder of it", "copy_kb_files", `{"paths":["main.md"],"dest":"ext-ro/sub"}`},
		{"edit, at the front", "edit_kb_file", `{"path":"ext-ro/a.md","edits":[{"find":"alpha","replace":"omega"}]}`},
		{"move, at the front", "move_kb_files", `{"paths":["ext-ro/a.md"],"dest":"ext-ro/sub"}`},
		{"rename, at the front", "rename_kb_file", `{"path":"ext-ro/a.md","name":"z.md"}`},
		{"delete, at the front", "delete_kb_files", `{"paths":["ext-ro/probe-both.md"]}`},
	}
	for _, c := range calls {
		out := b.call(t, c.tool, c.args)
		if !refusedReadOnly(out) {
			t.Errorf("%s: %+v", c.name, out)
		}
		b.unchanged(t, c.name)
	}

	// A delete is asked first: its card is not offered, and Read only is
	// the reason, by the front of the path and by a library argument.
	tools := goTools{m: b.m}
	for _, args := range []string{`{"paths":["ext-ro/probe-both.md"]}`, `{"paths":["probe-both.md"],"library":"ext-ro"}`, `{"paths":["a.md"],"library":"ext-ro"}`} {
		p, err := tools.Prepare(b.req(), "delete_kb_files", args, "")
		if err != nil || p.Problem == "" || !strings.Contains(p.Problem, "ext-ro is read only here.") {
			t.Errorf("delete %s: %+v %v", args, p, err)
		}
	}
	b.unchanged(t, "delete cards")

	// A folder of that name at My library's top is that folder, as before.
	os.MkdirAll(filepath.Join(b.kb, "ext-ro"), 0o755)
	out := b.call(t, "write_kb_file", `{"path":"ext-ro/kept.md","content":"# Kept\n"}`)
	if out.Failed || refusedReadOnly(out) || tree(t, b.kb)["ext-ro/kept.md"] != "# Kept\n" {
		t.Errorf("a folder of My library: %+v", out)
	}
	if !maps.Equal(tree(t, b.ro), b.roTop) {
		t.Errorf("the Read only library changed: %v", tree(t, b.ro))
	}
	out = b.call(t, "copy_kb_files", `{"paths":["main.md"],"dest":"ext-ro"}`)
	if out.Failed || tree(t, b.kb)["ext-ro/main.md"] != "# Main\n" {
		t.Errorf("a copy into a folder of My library: %+v", out)
	}
}

// A library the person chose Read and write for still takes the
// assistant's changes, by its library argument and at the front of the
// path, and My library is left as it was.
func TestAChangeInAReadAndWriteLibraryIsWritten(t *testing.T) {
	b := newROBed(t)
	out := b.call(t, "write_kb_file", `{"path":"new.md","content":"# New\n","library":"ext-rw"}`)
	if out.Failed || strings.HasPrefix(out.Result, "Tool error") || fileText(filepath.Join(b.rw, "new.md")) != "# New\n" {
		t.Fatalf("by library: %+v", out)
	}
	out = b.call(t, "write_kb_file", `{"path":"ext-rw/front.md","content":"# Front\n"}`)
	if out.Failed || strings.HasPrefix(out.Result, "Tool error") || fileText(filepath.Join(b.rw, "front.md")) != "# Front\n" {
		t.Fatalf("at the front: %+v", out)
	}
	out = b.call(t, "copy_kb_files", `{"paths":["c.md"],"dest":"/","library":"ext-rw"}`)
	if out.Failed || strings.HasPrefix(out.Result, "Tool error") || fileText(filepath.Join(b.rw, "c copy.md")) != "gamma\n" {
		t.Fatalf("copy: %+v", out)
	}
	b.unchanged(t, "Read and write")
}

// piko's library tools (the Studio's MCP server, with a chat's session
// token) take the same place as the assistant's: a write or a copy asked
// for the Read only library is refused as Read only, and nothing changes.
func TestPikoChangeInAReadOnlyLibraryIsRefused(t *testing.T) {
	b := newROBed(t)
	c := b.m.Conv.Create(nil, "")
	tok, err := b.m.issueChatToken(nil, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	call := func(tool, args string) string {
		t.Helper()
		body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + tool + `","arguments":` + args + `}}`
		req, _ := http.NewRequest("POST", b.srv.URL+"/api/mcp", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out struct {
			Result struct {
				Content []struct{ Text string } `json:"content"`
			} `json:"result"`
			Error any `json:"error"`
		}
		json.NewDecoder(res.Body).Decode(&out)
		if out.Error != nil || len(out.Result.Content) == 0 {
			t.Fatalf("%s: %d %+v", tool, res.StatusCode, out)
		}
		return out.Result.Content[0].Text
	}
	for _, c := range []struct{ tool, args string }{
		{"write_kb_file", `{"path":"assist-ro.md","content":"# New\n","library":"ext-ro"}`},
		{"write_kb_file", `{"path":"ext-ro/new.md","content":"# New\n"}`},
		{"copy_kb_files", `{"paths":["a.md"],"dest":"copies","library":"ext-ro"}`},
		{"copy_kb_files", `{"paths":["main.md"],"dest":"ext-ro"}`},
		{"edit_kb_file", `{"path":"a.md","edits":[{"find":"alpha","replace":"omega"}],"library":"ext-ro"}`},
		{"move_kb_files", `{"paths":["a.md"],"dest":"sub","library":"ext-ro"}`},
	} {
		if got := call(c.tool, c.args); !strings.Contains(got, "ext-ro is read only here.") {
			t.Errorf("%s %s: %s", c.tool, c.args, got)
		}
		b.unchanged(t, c.tool+" "+c.args)
	}
}

// Where people sign in: a folder shared with the person that they may only
// read, and a bucket library they may only read, are refused for a write and
// for a copy, and the shared library is left as it was. A copy was let
// through to the shared library for a person who may add to it.
func TestAChangeInALibraryReadOnlyToThePersonIsRefused(t *testing.T) {
	b := newWhereBed(t)
	b.space.libs = append(b.space.libs,
		kbpkg.Library{ID: "from-bob", Label: "Bob notes", SharedFrom: "bob"},
		kbpkg.Library{ID: "refused", Label: "Refused", Bucket: true, ReadOnlyWhy: "Read only: the bucket refused a change (AccessDenied)."})
	b.space.files["from-bob:a.md"], b.space.files["refused:a.md"] = "# A\n", "# A\n"
	kbpkg.MainAdder = func(*http.Request) (bool, string) { return true, "" }
	r := b.req(false)
	before := tree(t, b.kb)
	spaceBefore := maps.Clone(b.space.files)
	for _, lib := range []string{"Bob notes", "Refused"} {
		for _, c := range []struct{ tool, args string }{
			{"write_kb_file", `{"library":"` + lib + `","path":"x.md","content":"x"}`},
			{"write_kb_file", `{"path":"` + lib + `/y.md","content":"y"}`},
			{"copy_kb_files", `{"library":"` + lib + `","paths":["a.md"],"dest":"copies"}`},
			{"copy_kb_files", `{"paths":["` + lib + `/a.md"],"dest":"` + lib + `/copies"}`},
			{"edit_kb_file", `{"library":"` + lib + `","path":"a.md","edits":[{"find":"A","replace":"B"}]}`},
			{"move_kb_files", `{"library":"` + lib + `","paths":["a.md"],"dest":"sub"}`},
		} {
			out := b.call(r, "c-ro", c.tool, c.args)
			if !strings.Contains(out.Result, lib+" is read only here.") {
				t.Errorf("%s %s: %+v", c.tool, c.args, out)
			}
			if got := tree(t, b.kb); !maps.Equal(got, before) {
				t.Fatalf("%s %s: the shared library changed: %v", c.tool, c.args, got)
			}
			if !maps.Equal(b.space.files, spaceBefore) {
				t.Fatalf("%s %s: a library changed: %v", c.tool, c.args, b.space.files)
			}
		}
	}
}

func fileText(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(b)
}
