package chat

import (
	"encoding/json"
	"io/fs"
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

// filesUnder is every file under dir, by its path there.
func filesUnder(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && p != dir {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	return out
}

func callJSON(v map[string]any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// A path that names a place on the computer outside every library (a home
// folder, ~, a drive letter, a folder at the computer's root) is refused
// before anything is written: the answer names the place, says the tool
// works in libraries only and what can be done, and no folder is made in
// the library. A read of one says it is outside the libraries, not that it
// is not found.
func TestAPathOnTheComputerIsNotWrittenInALibrary(t *testing.T) {
	m, kb := listingStudio(t)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	places := []string{
		"/home/person/out/top5.csv",
		"~/Desktop/top5.csv",
		"~",
		`C:\Users\person\Desktop\top5.csv`,
		"C:/Users/person/Desktop/top5.csv",
		`\\fileserver\share\top5.csv`,
		"/Users/person/Desktop/top5.csv",
		"$HOME/out/top5.csv",
		"%USERPROFILE%\\Desktop\\top5.csv",
		"/tmp/top5.csv",
	}
	for _, p := range places {
		out, ok := m.executeInGo(r, "write_kb_file", callJSON(map[string]any{"path": p, "content": "a,b\n1,2\n"}), ToolCtx{})
		if !ok || out == nil || !out.Failed {
			t.Errorf("write %q: not refused: %+v", p, out)
			continue
		}
		for _, want := range []string{p, "outside every library", "libraries only", "link"} {
			if !strings.Contains(out.Result, want) {
				t.Errorf("write %q: %q does not say %q", p, out.Result, want)
			}
		}
		if got := filesUnder(t, kb); len(got) != 0 {
			t.Fatalf("write %q made %v in the library", p, got)
		}
	}
	// The others that take a path in a library: none reads or changes
	// anything there, and each says why.
	os.WriteFile(filepath.Join(kb, "a.md"), []byte("A\n"), 0o644)
	for _, c := range []struct{ tool, args string }{
		{"read_kb_file", `{"path":"/home/person/out/top5.csv"}`},
		{"read_original", `{"path":"~/Desktop/top5.csv"}`},
		{"list_kb_dir", `{"path":"/Users/person/Desktop"}`},
		{"show_in_viewer", `{"target":"C:\\Users\\person\\Desktop\\top5.csv"}`},
		{"edit_kb_file", `{"path":"/home/person/out/top5.csv","edits":[{"find":"a","replace":"b"}]}`},
		{"copy_kb_files", `{"paths":["a.md"],"dest":"/home/person/out"}`},
		{"move_kb_files", `{"paths":["a.md"],"dest":"~/Desktop"}`},
		{"move_kb_files", `{"paths":["/home/person/out/top5.csv"],"dest":"notes"}`},
		{"rename_kb_file", `{"path":"/home/person/out/top5.csv","name":"b.csv"}`},
		{"write_kb_file", `{"path":"report.pdf","source":"/home/person/out/report.md"}`},
	} {
		out, ok := m.executeInGo(r, c.tool, c.args, ToolCtx{})
		if !ok || out == nil || !out.Failed || !strings.Contains(out.Result, "outside every library") || strings.Contains(out.Result, "not found") {
			t.Errorf("%s %s: %+v", c.tool, c.args, out)
		}
		if got := filesUnder(t, kb); len(got) != 1 || got[0] != "a.md" {
			t.Fatalf("%s %s changed the library: %v", c.tool, c.args, got)
		}
	}
}

// "/notes/a.md", where a model means the library's top and the library has
// a folder notes, is written there as before. A path from the root that
// starts with a computer's folder (/home) is the computer's even where the
// library has one (computertop_test.go); one whose first folder neither
// has makes no new folder (computernew_test.go).
func TestAPathFromTheLibrarysTopIsStillTheLibrarys(t *testing.T) {
	m, kb := listingStudio(t)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	os.MkdirAll(filepath.Join(kb, "notes"), 0o755)
	for _, c := range []struct{ path, at string }{
		{"/notes/a.md", "notes/a.md"},
		{"/top.md", "top.md"},
	} {
		out, ok := m.executeInGo(r, "write_kb_file", callJSON(map[string]any{"path": c.path, "content": "x\n"}), ToolCtx{})
		if !ok || out == nil || out.Failed {
			t.Errorf("%q: %+v", c.path, out)
			continue
		}
		if _, err := os.Stat(filepath.Join(kb, c.at)); err != nil {
			t.Errorf("%q: not written at %s: %v", c.path, c.at, err)
		}
	}
	if out, _ := m.executeInGo(r, "list_kb_dir", `{"path":"/notes"}`, ToolCtx{}); out == nil || out.Failed || !strings.Contains(out.Result, "notes/a.md") {
		t.Errorf("list /notes: %+v", out)
	}
}

// A path inside a library's own folder on this computer is that
// library's path: written, read and listed there, not as a chain of
// folders in another library.
func TestAPathInALibrarysFolderIsThatLibrarysPath(t *testing.T) {
	dir := t.TempDir()
	kb, src := filepath.Join(dir, "kb"), filepath.Join(dir, "lib")
	os.MkdirAll(kb, 0o755)
	os.MkdirAll(filepath.Join(src, "notes"), 0o755)
	os.WriteFile(filepath.Join(src, "notes", "keep.md"), []byte("keep\n"), 0o644)
	t.Setenv("PW_CLI", filepath.Join(dir, "no-pw"))
	cfg, _ := config.Load(func(k string) string {
		return map[string]string{"INDEX_BASE": filepath.Join(dir, "ix"), "KB_ROOT": kb, "STUDIO_WEB_DIST": filepath.Join(dir, "web")}[k]
	})
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	mux := http.NewServeMux()
	kbpkg.Register(mux, a)
	Register(mux, a)
	other := &spaceFake{files: map[string]string{}, dirs: map[string]bool{}, libs: []kbpkg.Library{
		{ID: kbpkg.PrimaryID, Label: "kb", Writable: true, Primary: true},
		{ID: "lib", Label: "Lab notes", Local: true, Writable: true, SourceRoot: src, IndexRoot: filepath.Join(dir, "ix", "lib")},
	}}
	prevR, prevS := kbpkg.LibraryResolver, kbpkg.SpaceFiles
	kbpkg.LibraryResolver, kbpkg.SpaceFiles = other, other
	kbpkg.SetLocalHooks(&kbpkg.LocalHooks{Allowed: func() bool { return true }})
	t.Cleanup(func() {
		kbpkg.LibraryResolver, kbpkg.SpaceFiles = prevR, prevS
		kbpkg.SetLocalHooks(nil)
	})
	m := Default
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)

	out, _ := m.executeInGo(r, "write_kb_file", callJSON(map[string]any{"path": filepath.Join(src, "out", "top5.csv"), "content": "a,b\n"}), ToolCtx{})
	if out == nil || out.Failed {
		t.Fatalf("write into the library's folder: %+v", out)
	}
	if _, err := os.Stat(filepath.Join(src, "out", "top5.csv")); err != nil {
		t.Errorf("not written in the library's folder: %v; library has %v, main has %v", err, filesUnder(t, src), filesUnder(t, kb))
	}
	if got := filesUnder(t, kb); len(got) != 0 {
		t.Errorf("the main library got %v", got)
	}
	if strings.Contains(out.Result, strings.TrimPrefix(src, "/")) {
		t.Errorf("the answer names the computer's path as the library's: %s", out.Result)
	}
	// The main library's own folder, by its path on the computer.
	out, _ = m.executeInGo(r, "write_kb_file", callJSON(map[string]any{"path": filepath.Join(kb, "reports", "a.md"), "content": "x\n"}), ToolCtx{})
	if out == nil || out.Failed {
		t.Fatalf("write into the main library's folder: %+v", out)
	}
	if got := filesUnder(t, kb); strings.Join(got, ",") != "reports,reports/a.md" {
		t.Errorf("main library: %v", got)
	}
	out, _ = m.executeInGo(r, "list_kb_dir", callJSON(map[string]any{"path": filepath.Join(kb, "reports")}), ToolCtx{})
	if out == nil || out.Failed || !strings.Contains(out.Result, "reports/a.md") {
		t.Errorf("list the main library's folder by its path: %+v", out)
	}
	out, _ = m.executeInGo(r, "read_kb_file", callJSON(map[string]any{"path": filepath.Join(kb, "reports", "a.md")}), ToolCtx{})
	if out == nil || out.Failed || strings.Contains(out.Result, "not found") {
		t.Errorf("read a file of the main library by its path: %+v", out)
	}
	// A copy whose destination is the library's folder on the computer
	// stays in it.
	out, _ = m.executeInGo(r, "copy_kb_files", callJSON(map[string]any{"paths": []string{filepath.Join(src, "notes", "keep.md")}, "dest": filepath.Join(src, "kept")}), ToolCtx{})
	if out == nil || out.Failed {
		t.Fatalf("copy by the folder's paths: %+v", out)
	}
	if _, err := os.Stat(filepath.Join(src, "kept", "keep.md")); err != nil {
		t.Errorf("copy: %v; library has %v", err, filesUnder(t, src))
	}
}

// The folder gate sees the path the tool will take: one inside another
// library's folder is that library's, not the shared library's, and one
// outside every library is refused either by the gate, where the call is
// the shared library's, or by the tool, with nothing written.
func TestComputerPathsThroughTheFolderGate(t *testing.T) {
	m := twoLibraries(t)
	m.A.SetFolderState(app.FoldersOn)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	kb := m.A.Cfg.KBRoot
	src := filepath.Join(filepath.Dir(kb), "src", "desktop")
	os.MkdirAll(src, 0o755)
	in := callJSON(map[string]any{"path": filepath.Join(src, "out", "a.csv"), "content": "a\n"})
	args, wrong := m.libraryPaths(r, "write_kb_file", callArgs(in), ToolCtx{})
	if wrong != nil || args["library"] != "desktop" || args["path"] != "out/a.csv" {
		t.Fatalf("the path in Desktop's folder: %v %+v", args, wrong)
	}
	if o := m.folderRefusal(r, "write_kb_file", args, ToolCtx{}, false, false); o != nil {
		t.Errorf("the gate took the path in Desktop's folder for the shared library's: %s", o.Result)
	}
	if o, _ := m.executeInGo(r, "write_kb_file", in, ToolCtx{}); o == nil || !o.Failed || o.Summary == "folder permissions" || !strings.Contains(strings.ToLower(o.Result), "desktop") {
		t.Errorf("write in Desktop's folder: %+v", o)
	}
	if _, _, o := m.gateCall(r, "write_kb_file", in, ToolCtx{}); o != nil {
		t.Errorf("gateCall: %+v", o)
	}
	for _, c := range []struct {
		args    map[string]any
		gate    bool // refused by the gate: the call is the shared library's
		outside bool
	}{
		{map[string]any{"path": "/home/person/out/a.csv", "content": "a\n"}, true, false},
		{map[string]any{"path": "/home/person/out/a.csv", "content": "a\n", "library": "desktop"}, false, true},
		{map[string]any{"path": "~/Desktop/a.csv", "content": "a\n", "library": "Desktop"}, false, true},
	} {
		o, _ := m.executeInGo(r, "write_kb_file", callJSON(c.args), ToolCtx{})
		switch {
		case o == nil || !o.Failed:
			t.Errorf("%v: not refused: %+v", c.args, o)
		case c.gate && o.Summary != "folder permissions":
			t.Errorf("%v: the gate let it through: %+v", c.args, o)
		case c.outside && !strings.Contains(o.Result, "outside every library"):
			t.Errorf("%v: %+v", c.args, o)
		}
		if _, _, g := m.gateCall(r, "write_kb_file", callJSON(c.args), ToolCtx{}); g == nil {
			t.Errorf("%v: gateCall let it run", c.args)
		}
		if got := append(filesUnder(t, kb), filesUnder(t, src)...); len(got) != 0 {
			t.Fatalf("%v: wrote %v", c.args, got)
		}
	}
}

// A delete, which works in the main library, takes a path in the main
// library's folder as its path, and does not take one in another library's
// folder for the main library's file of the same name.
func TestADeleteByAPathOnTheComputer(t *testing.T) {
	m, kb := listingStudio(t)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	args, wrong := m.libraryPaths(r, "delete_kb_files", map[string]any{"paths": []any{filepath.Join(kb, "old", "a.md")}}, ToolCtx{})
	if wrong != nil || args["library"] != nil {
		t.Fatalf("the main library's folder: %v %+v", args, wrong)
	}
	if p, _ := args["paths"].([]any); len(p) != 1 || p[0] != "old/a.md" {
		t.Errorf("paths: %v", args["paths"])
	}
	roots := []localRoot{{id: "lab", label: "Lab notes", root: filepath.Join(filepath.Dir(kb), "lab")}}
	if l, rel, ok := rootOf(roots, filepath.Join(filepath.Dir(kb), "lab", "a.md")); !ok || l.id != "lab" || rel != "a.md" {
		t.Errorf("rootOf: %v %q %v", l, rel, ok)
	}
	if _, _, ok := rootOf(roots, filepath.Join(filepath.Dir(kb), "labs", "a.md")); ok {
		t.Error("a folder whose name starts with the library's is not in it")
	}
}

// A delete held for a yes: the file its card lists is the file the yes
// deletes. A path in the main library's folder on the computer is that
// file, and a chain of folders left in the library by the old fault, with
// a file at the same path, stays.
func TestADeleteHeldForAYesDeletesTheFileItsCardLists(t *testing.T) {
	dir := t.TempDir()
	kb := filepath.Join(dir, "kb")
	stray := filepath.Join(kb, strings.TrimPrefix(filepath.ToSlash(kb), "/"), "old", "a.md")
	for _, f := range []string{filepath.Join(kb, "old", "a.md"), stray} {
		os.MkdirAll(filepath.Dir(f), 0o755)
		os.WriteFile(f, []byte("a\n"), 0o644)
	}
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
	tools := goTools{m: m}
	prep, _ := tools.Prepare(r, "delete_kb_files", callJSON(map[string]any{"paths": []string{filepath.Join(kb, "old", "a.md")}}), "")
	if prep.Problem != "" {
		t.Fatalf("prepare %+v", prep)
	}
	approval, err := tools.Hold(r, map[string]any{"conversationId": "c1", "messageId": "srv-1", "toolCallId": "call_1", "tool": "delete_kb_files", "canonical": prep.Canonical, "args": prep.Args})
	if err != nil {
		t.Fatal(err)
	}
	var part map[string]any
	json.Unmarshal(approval, &part)
	if part["command"] != "old/a.md" {
		t.Errorf("the card lists %v", part["command"])
	}
	got, _ := tools.Answer(r, map[string]any{"conversationId": "c1", "messageId": "srv-1", "toolCallId": "call_1", "allowed": true}, nil)
	if got == nil || !got.OK || got.Failed {
		t.Fatalf("allowed %+v", got)
	}
	if _, err := os.Stat(filepath.Join(kb, "old", "a.md")); err == nil {
		t.Error("the file on the card is still there")
	}
	if _, err := os.Stat(stray); err != nil {
		t.Errorf("the stray file was deleted: %v", err)
	}
}

// piko is offered only where the place is on the computer the Studio runs
// on and piko works there. A place named as another system names it, or a
// home folder this computer does not have, is on another computer: the
// answer says so and offers the library and its link alone. A call on the
// Studio's MCP route, which is piko's own, is told to use its own file
// tools.
func TestPikoIsOfferedOnlyWhereItCanWrite(t *testing.T) {
	m, _ := listingStudio(t)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	write := func(r *http.Request, p string) string {
		t.Helper()
		o, _ := m.executeInGo(r, "write_kb_file", callJSON(map[string]any{"path": p, "content": "x\n"}), ToolCtx{})
		if o == nil || !o.Failed || !strings.Contains(o.Result, "outside every library") {
			t.Fatalf("%q: %+v", p, o)
		}
		return o.Result
	}
	was := pikoHere
	t.Cleanup(func() { pikoHere = was })
	for _, offered := range []bool{false, true} {
		pikoHere = func(*Module) bool { return offered }
		for _, p := range []string{"/tmp/top5.csv", "~/Desktop/top5.csv"} {
			got := write(r, p)
			if strings.Contains(got, "piko can write it there") != offered || strings.Contains(got, "other than the one the Studio runs on") {
				t.Errorf("piko offered %v, %q: %s", offered, p, got)
			}
		}
		for _, p := range []string{`C:\Users\person\Desktop\top5.csv`, "/Users/person/Desktop/top5.csv", `\\fileserver\share\top5.csv`, "~someone/top5.csv"} {
			got := write(r, p)
			if strings.Contains(got, "piko") || !strings.Contains(got, "other than the one the Studio runs on") {
				t.Errorf("piko offered %v, %q: %s", offered, p, got)
			}
		}
	}
	got := write(httptest.NewRequest("POST", "/api/mcp", nil), "/tmp/top5.csv")
	if strings.Contains(got, "piko can") || !strings.Contains(got, "your own file tools") {
		t.Errorf("through the MCP route: %s", got)
	}
	if o, _ := m.executeInGo(r, "read_kb_file", `{"path":"/tmp/top5.csv"}`, ToolCtx{}); !strings.Contains(o.Result, "it was not read. piko can read it there after asking the user.") {
		t.Errorf("read with piko offered: %s", o.Result)
	}
}

// "~name" is a home folder only with a slash after it, and only where the
// library has no folder of that name at its top: "~draft.md" is a file's
// name, "~archive/a.md" a folder of the library where it has one.
func TestATildeNameIsTheLibrarysWhereItHasIt(t *testing.T) {
	m, kb := listingStudio(t)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	os.MkdirAll(filepath.Join(kb, "~archive"), 0o755)
	os.WriteFile(filepath.Join(kb, "~archive", "a.md"), []byte("a\n"), 0o644)
	for _, p := range []string{"~draft.md", "~archive/b.md"} {
		o, _ := m.executeInGo(r, "write_kb_file", callJSON(map[string]any{"path": p, "content": "x\n"}), ToolCtx{})
		if o == nil || o.Failed {
			t.Errorf("write %q: %+v", p, o)
		}
		if _, err := os.Stat(filepath.Join(kb, p)); err != nil {
			t.Errorf("write %q: %v", p, err)
		}
	}
	for _, c := range []struct{ tool, args string }{
		{"read_original", `{"path":"~draft.md"}`},
		{"read_original", `{"path":"~archive/a.md"}`},
		{"list_kb_dir", `{"path":"~archive"}`},
	} {
		if o, _ := m.executeInGo(r, c.tool, c.args, ToolCtx{}); o == nil || o.Failed || strings.Contains(o.Result, "outside every library") {
			t.Errorf("%s %s: %+v", c.tool, c.args, o)
		}
	}
	if args, _ := m.libraryPaths(r, "delete_kb_files", map[string]any{"paths": []any{"~draft.md"}}, ToolCtx{}); m.outsidePaths(r, "delete_kb_files", args, ToolCtx{}) != nil {
		t.Error("a delete of ~draft.md is refused")
	}
	for _, p := range []string{"~/a.md", "~", "~someone/a.md"} {
		o, _ := m.executeInGo(r, "write_kb_file", callJSON(map[string]any{"path": p, "content": "x\n"}), ToolCtx{})
		if o == nil || !o.Failed || !strings.Contains(o.Result, "outside every library") {
			t.Errorf("write %q: %+v", p, o)
		}
	}
}

// A write on a Studio one person uses names the library it went to, so a
// path such as Desktop/top5.csv, which a model asked for the desktop may
// write, is not taken for the computer's desktop.
func TestAWriteSaysItsLibrary(t *testing.T) {
	m, kb := listingStudio(t)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	o, _ := m.executeInGo(r, "write_kb_file", `{"path":"Desktop/top5.csv","content":"a,b\n"}`, ToolCtx{})
	if o == nil || o.Failed || !strings.HasPrefix(o.Result, "Wrote Desktop/top5.csv in My library (") {
		t.Errorf("%+v", o)
	}
	if _, err := os.Stat(filepath.Join(kb, "Desktop", "top5.csv")); err != nil {
		t.Error(err)
	}
}
