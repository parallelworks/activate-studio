package chat

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// eightIDs are the libraries of eightLibraries: the main one and seven
// more, as a person with local folders, a OneDrive folder, a share and
// others has them.
var eightIDs = []string{"kb", "desktop", "projects", "onedrive", "share", "archive", "papers", "notes"}

// eightFolders makes the folders of eight libraries, each with one file
// that says which library it is in. With gufiBin, each has a GUFI index
// built from its folder; without, a placeholder index. It sets
// STUDIO_LIBRARIES and answers the environment the Studio runs with and
// each library's index.
func eightFolders(t *testing.T, gufiBin string) (map[string]string, map[string]string) {
	t.Helper()
	// Not under t.TempDir: with GUFI, the registry's background probe may
	// write into the index folder after the test ends.
	dir, err := os.MkdirTemp("", "scope8-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	roots := map[string]string{}
	var defs []map[string]any
	for _, id := range eightIDs {
		src := filepath.Join(dir, "src", id)
		if id == "kb" {
			src = filepath.Join(dir, "kb")
		}
		os.MkdirAll(src, 0o755)
		os.WriteFile(filepath.Join(src, "reservoir-"+id+".txt"), []byte("Reservoir survey notes kept in "+id+".\n"), 0o644)
		ix := filepath.Join(dir, "idx", id)
		os.MkdirAll(ix, 0o755)
		if gufiBin != "" {
			if out, err := exec.Command(filepath.Join(gufiBin, "gufi_dir2index"), "-x", src, ix).CombinedOutput(); err != nil {
				t.Fatalf("index %s: %v %s", id, err, out)
			}
			ix = filepath.Join(ix, filepath.Base(src))
		} else {
			os.WriteFile(filepath.Join(ix, "db.db"), nil, 0o644)
		}
		roots[id] = ix
		if id != "kb" {
			label := strings.ToUpper(id[:1]) + id[1:]
			defs = append(defs, map[string]any{"id": id, "label": label, "indexRoot": ix, "sourceRoot": src})
		}
	}
	b, _ := json.Marshal(defs)
	t.Setenv("STUDIO_LIBRARIES", string(b))
	t.Setenv("PW_CLI", filepath.Join(dir, "no-pw"))
	gufi := gufiBin
	if gufi == "" {
		gufi = filepath.Join(dir, "no-gufi")
	}
	env := map[string]string{"INDEX_BASE": filepath.Join(dir, "ix"), "KB_ROOT": filepath.Join(dir, "kb"), "STUDIO_WEB_DIST": filepath.Join(dir, "web"), "GUFI_BIN": gufi}
	if gufiBin != "" {
		env["KB_INDEX_ROOT"] = roots["kb"]
		t.Setenv("STUDIO_EXTERNAL_DB_PATTERN", "")
	}
	return env, roots
}

// eightLibraries is a module over eightFolders.
func eightLibraries(t *testing.T, gufiBin string) (*Module, map[string]string) {
	t.Helper()
	env, roots := eightFolders(t, gufiBin)
	cfg, _ := config.Load(func(k string) string { return env[k] })
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	mux := http.NewServeMux()
	kbpkg.Register(mux, a)
	Register(mux, a)
	return Default, roots
}

// scopeTools runs each tool as the Studio does, and keeps the libraries
// each call ran in.
type scopeTools struct {
	fakeTools
	m    *Module
	mu   *sync.Mutex
	seen *[][]string
}

func (s scopeTools) Specs(r *http.Request, tools []string, has bool, platform, changesOK bool, groups []string) (*Specs, error) {
	return goTools{s.m}.Specs(r, tools, has, platform, changesOK, groups)
}

func (s scopeTools) Execute(r *http.Request, name, args string, ctx ToolCtx) (*Outcome, error) {
	s.mu.Lock()
	*s.seen = append(*s.seen, ctx.Library)
	s.mu.Unlock()
	return goTools{s.m}.Execute(r, name, args, ctx)
}

// TestScopedChatLoopKeepsTheScope drives a chat scoped to two of eight
// libraries through the Studio's loop over two turns: the model asks for
// every library, then on the next turn for one outside the scope.
func TestScopedChatLoopKeepsTheScope(t *testing.T) {
	env, _ := eightFolders(t, "")
	m, srv, gw, _ := newTestModule(t, env)
	var seen [][]string
	m.Tools = scopeTools{fakeTools: m.Tools.(fakeTools), m: m, mu: &sync.Mutex{}, seen: &seen}
	c := m.Conv.Create(nil, "")
	scope := []any{"desktop", "papers"}
	gw.load([]reply{call("search_kb", `{"query":"reservoir","library":"all"}`), text("Nothing in those two.")})
	first := post(t, srv.URL, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "library": scope,
		"messages": []any{map[string]any{"role": "user", "content": "Find the reservoir survey."}}})
	if !strings.Contains(first, `0 hits, 2 libraries searched`) {
		t.Errorf("first turn's tool line: %s", first)
	}
	gw.load([]reply{call("read_kb_file", `{"path":"reservoir-projects.txt","library":"projects"}`), text("Not in scope.")})
	second := post(t, srv.URL, map[string]any{"conversationId": c.ID, "userMessageId": "u2", "library": scope,
		"messages": []any{map[string]any{"role": "user", "content": "Find the reservoir survey."}, map[string]any{"role": "assistant", "content": "Nothing in those two."},
			map[string]any{"role": "user", "content": "Read it in Projects."}}})
	if !strings.Contains(second, `"summary":"outside this chat's scope"`) {
		t.Errorf("second turn's tool line: %s", second)
	}
	// What the model read back: one line, and nothing from Projects.
	gw.mu.Lock()
	last := string(gw.requests[len(gw.requests)-1])
	gw.mu.Unlock()
	if !strings.Contains(last, `Not searched: Projects is outside this chat's scope`) || strings.Contains(last, "Reservoir survey notes kept in projects") {
		t.Errorf("the model read: %s", last)
	}
	if len(seen) != 2 {
		t.Fatalf("tool calls: %q", seen)
	}
	for _, s := range seen {
		if !reflect.DeepEqual(s, []string{"desktop", "papers"}) {
			t.Errorf("a call ran in %q", s)
		}
	}
}

// TestScopedPWCodeChatThroughMCP calls the tools as a pw code chat's
// session does, through /api/mcp with the chat's token: the chat's scope
// holds there too.
func TestScopedPWCodeChatThroughMCP(t *testing.T) {
	env, _ := eightFolders(t, "")
	m, base := pwModule(t, &fakePW{}, env)
	var seen [][]string
	m.Tools = scopeTools{fakeTools: m.Tools.(fakeTools), m: m, mu: &sync.Mutex{}, seen: &seen}
	c := m.Conv.Create(nil, "")
	m.Conv.SetPWCode(c.ID, &conversations.PWCodeLink{Site: agentsites.Local, Session: "s1", Library: []string{"desktop", "papers"}})
	tok, err := m.issueChatToken(nil, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	rpc := func(name, args string) string {
		body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + name + `","arguments":` + args + `}}`
		req, _ := http.NewRequest(http.MethodPost, base+"/api/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return string(b)
	}
	for _, c := range []struct{ name, args, want string }{
		{"search_kb", `{"query":"reservoir","library":"all"}`, "this chat does not search it"},
		{"search_kb", `{"query":"reservoir"}`, "this chat does not search it"},
		{"search_kb", `{"query":"reservoir","library":"kb"}`, "Not searched: My library is outside this chat's scope"},
		{"query_corpus", `{"canned":"largest","library":"share"}`, "Not searched: Share is outside this chat's scope"},
		{"read_kb_file", `{"path":"reservoir-onedrive.txt","library":"onedrive"}`, "Not searched: Onedrive is outside this chat's scope"},
		{"list_libraries", `{}`, "This chat is scoped to these libraries"},
	} {
		got := rpc(c.name, c.args)
		if !strings.Contains(got, c.want) || strings.Contains(got, "Reservoir survey notes kept in") {
			t.Errorf("%s %s: %s", c.name, c.args, got)
		}
	}
	for _, s := range seen {
		if !reflect.DeepEqual(s, []string{"desktop", "papers"}) {
			t.Errorf("a call ran in %q", s)
		}
	}
}

// scopedCall is what a tool was run with, as the guard passed it on.
type scopedCall struct {
	ran     bool
	library any
}

// TestScopeLimitsEveryLibraryTool runs each tool that takes a library in a
// chat scoped to two of eight libraries: a library outside them searches
// and reads nothing, "all" and no library at all mean the two, and a chat
// with no scope keeps the model's choice.
func TestScopeLimitsEveryLibraryTool(t *testing.T) {
	m, _ := eightLibraries(t, "")
	scope := []string{"desktop", "papers"}
	r := httptest.NewRequest(http.MethodPost, "/api/chat/stream", nil)
	run := func(name string, args map[string]any, lib []string) (scopedCall, *Outcome) {
		var got scopedCall
		fn := func(_ *Module, _ *http.Request, a map[string]any, ctx ToolCtx) (*Outcome, error) {
			got = scopedCall{ran: true, library: a["library"]}
			if !reflect.DeepEqual(ctx.Library, lib) {
				t.Errorf("%s: the tool saw scope %q", name, ctx.Library)
			}
			return &Outcome{Result: "ran", Summary: "ran"}, nil
		}
		o, err := m.withinScope(fn, r, name, args, ToolCtx{Library: lib})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return got, o
	}
	const outside = "outside this chat's scope. The person chose Desktop, Papers in the chat's Scope menu; only they can change it."
	for _, name := range []string{"search_kb", "query_corpus"} {
		// No library, or "all": the chat's two.
		for _, arg := range []any{nil, "", "all", "ALL", []any{"all"}} {
			args := map[string]any{"query": "reservoir"}
			if arg != nil {
				args["library"] = arg
			}
			c, o := run(name, args, scope)
			if !c.ran || c.library != nil || o.Result != "ran" {
				t.Errorf("%s library %#v: ran %v with %#v, said %q", name, arg, c.ran, c.library, o.Result)
			}
		}
		// Only libraries outside the scope: nothing runs.
		for _, arg := range []any{"projects", "kb", "projects, onedrive", "Projects"} {
			c, o := run(name, map[string]any{"query": "reservoir", "library": arg}, scope)
			if c.ran || !strings.HasPrefix(o.Result, "Not searched: ") || !strings.HasSuffix(o.Result, outside) || !strings.Contains(o.Summary, "outside this chat's scope") {
				t.Errorf("%s library %q: ran %v, said %q (%s)", name, arg, c.ran, o.Result, o.Summary)
			}
		}
		// Some inside, some outside: the inside ones, and a line for the rest.
		c, o := run(name, map[string]any{"query": "reservoir", "library": "papers,share"}, scope)
		if !c.ran || c.library != "papers" || o.Result != "ran\nNot searched: Share is "+outside {
			t.Errorf("%s papers,share: ran %v with %#v, said %q", name, c.ran, c.library, o.Result)
		}
		// A library by the name the person sees.
		if c, _ := run(name, map[string]any{"query": "reservoir", "library": "Desktop"}, scope); c.library != "desktop" {
			t.Errorf("%s by name: %#v", name, c.library)
		}
		// No scope chosen: the model's library, as before.
		for _, lib := range [][]string{nil, {"all"}} {
			if c, _ := run(name, map[string]any{"query": "reservoir", "library": "projects"}, lib); !c.ran || c.library != "projects" {
				t.Errorf("%s unscoped %q: %#v", name, lib, c)
			}
		}
	}
	for _, name := range []string{"read_kb_file", "read_original", "list_kb_dir", "show_in_viewer", "apply_labels"} {
		c, o := run(name, map[string]any{"path": "a.txt", "library": "projects"}, scope)
		if c.ran || !o.Failed || o.Result != "Not searched: Projects is "+outside {
			t.Errorf("%s outside: ran %v, said %q", name, c.ran, o.Result)
		}
		for _, arg := range []any{nil, "papers", "Papers"} {
			args := map[string]any{"path": "a.txt"}
			if arg != nil {
				args["library"] = arg
			}
			if c, _ := run(name, args, scope); !c.ran {
				t.Errorf("%s library %#v did not run", name, arg)
			}
		}
		if c, _ := run(name, map[string]any{"path": "a.txt", "library": "projects"}, nil); !c.ran {
			t.Errorf("%s unscoped did not run", name)
		}
	}
	// Tools that take no library run as they are.
	if c, _ := run("list_workflows", map[string]any{"library": "projects"}, scope); !c.ran {
		t.Error("list_workflows did not run")
	}
}

// TestScopedChatToolsEndToEnd runs the tools themselves, as the Studio's
// loop and a pw code chat's session through /api/mcp both run them, in a
// chat scoped to two of eight libraries.
func TestScopedChatToolsEndToEnd(t *testing.T) {
	m, _ := eightLibraries(t, "")
	scope := []string{"desktop", "papers"}
	r := httptest.NewRequest(http.MethodPost, "/api/chat/stream", nil)
	exec := func(name, args string, lib []string) *Outcome {
		o, ok := m.executeInGo(r, name, args, ToolCtx{Library: lib})
		if !ok || o == nil {
			t.Fatalf("%s did not run", name)
		}
		return o
	}
	// The model is told only of the two.
	o := exec("list_libraries", `{}`, scope)
	if !strings.HasPrefix(o.Result, "This chat is scoped to these libraries") || o.Summary != "2 libraries" || strings.Contains(o.Result, "projects:") {
		t.Errorf("list_libraries: %s\n%s", o.Summary, o.Result)
	}
	if o := exec("list_libraries", `{}`, nil); o.Summary != "8 libraries" {
		t.Errorf("unscoped list_libraries: %s", o.Summary)
	}
	// Without GUFI only the main library can be searched, by grep, and the
	// chat does not search it.
	for _, args := range []string{`{"query":"reservoir"}`, `{"query":"reservoir","library":"all"}`} {
		o := exec("search_kb", args, scope)
		if o.Summary != "0 hits, 2 libraries searched" || strings.Contains(o.Result, "reservoir-kb") {
			t.Errorf("search_kb %s: %s\n%s", args, o.Summary, o.Result)
		}
	}
	o = exec("search_kb", `{"query":"reservoir","library":"kb"}`, scope)
	if o.Summary != "0 hits: outside this chat's scope" || strings.Contains(o.Result, "reservoir-kb") {
		t.Errorf("search_kb in kb: %s\n%s", o.Summary, o.Result)
	}
	if o := exec("search_kb", `{"query":"reservoir"}`, []string{"kb", "papers"}); !strings.Contains(o.Result, "reservoir-kb.txt") {
		t.Errorf("a scope with the main library: %s", o.Result)
	}
	o = exec("read_kb_file", `{"path":"reservoir-projects.txt","library":"projects"}`, scope)
	if !strings.HasPrefix(o.Result, "Not searched: Projects is outside") || strings.Contains(o.Result, "Reservoir survey") {
		t.Errorf("read_kb_file outside: %s", o.Result)
	}
	o = exec("list_kb_dir", `{"path":"","library":"onedrive"}`, scope)
	if !strings.HasPrefix(o.Result, "Not searched: Onedrive is outside") {
		t.Errorf("list_kb_dir outside: %s", o.Result)
	}
	o = exec("list_kb_dir", `{"path":"","library":"papers"}`, scope)
	if !strings.Contains(o.Result, "reservoir-papers.txt") {
		t.Errorf("list_kb_dir inside: %s", o.Result)
	}
}

// TestScopedSearchRunsGUFIOnlyThere searches eight GUFI indexes in a chat
// scoped to two, as each tool is called: no library, "all", one outside,
// and through a pw code chat's /api/mcp call. Each GUFI command the tool
// details show reads only the two libraries' indexes.
func TestScopedSearchRunsGUFIOnlyThere(t *testing.T) {
	bin := os.Getenv("STUDIO_GUFI_BIN")
	if bin == "" {
		bin = "/opt/gufi/bin"
	}
	if exec.Command(filepath.Join(bin, "gufi_query"), "--version").Run() != nil {
		t.Skip("GUFI not installed")
	}
	m, roots := eightLibraries(t, bin)
	scope := []string{"desktop", "papers"}
	r := httptest.NewRequest(http.MethodPost, "/api/chat/stream", nil)
	// check: the commands read each library in want, and no other.
	check := func(what string, o *Outcome, want ...string) {
		t.Helper()
		if len(o.Gufi) == 0 {
			t.Errorf("%s: no GUFI commands (%s)", what, o.Result)
			return
		}
		cmds := string(o.Gufi)
		for id, root := range roots {
			if in := strings.Contains(cmds, root); in != slices.Contains(want, id) {
				t.Errorf("%s: the commands read %s: %v", what, id, in)
			}
		}
	}
	for _, c := range []struct {
		args, summary string
		want          []string
	}{
		{`{"query":"reservoir"}`, "2 hits, 2 libraries searched", scope},
		{`{"query":"reservoir","library":"all"}`, "2 hits, 2 libraries searched", scope},
		{`{"query":"reservoir","library":["all"]}`, "2 hits, 2 libraries searched", scope},
		{`{"query":"reservoir","library":"papers,projects"}`, "1 hit, 1 library searched", []string{"papers"}},
	} {
		o, _ := m.executeInGo(r, "search_kb", c.args, ToolCtx{Library: scope})
		check("search_kb "+c.args, o, c.want...)
		if o.Summary != c.summary {
			t.Errorf("search_kb %s: %s", c.args, o.Summary)
		}
	}
	o, _ := m.executeInGo(r, "query_corpus", `{"canned":"largest","library":"all"}`, ToolCtx{Library: scope})
	check("query_corpus all", o, scope...)
	o, _ = m.executeInGo(r, "search_kb", `{"query":"reservoir","library":"onedrive"}`, ToolCtx{Library: scope})
	if len(o.Gufi) != 0 || !strings.HasPrefix(o.Result, "Not searched: Onedrive") {
		t.Errorf("outside: %s %s", o.Gufi, o.Result)
	}
}
