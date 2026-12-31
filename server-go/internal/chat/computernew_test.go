package chat

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// A call that makes something (a write, the destination of a copy or a
// move) makes no new folder at a library's top from a path with a slash in
// front: where neither the library nor this computer has its first folder,
// nothing is done, and the answer says how to make it in the library (the
// path without the slash) and what to do for a folder on a computer. A
// file at the top ("/w.csv") and a folder the library has ("/notes/a.md")
// are written as before; a read is read as before.
func TestNoNewFolderAtALibrarysTopFromASlashInFront(t *testing.T) {
	m, kb := listingStudio(t)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	if rootHas("fieldwork") {
		t.Skip("this computer has /fieldwork")
	}
	os.MkdirAll(filepath.Join(kb, "notes"), 0o755)
	os.WriteFile(filepath.Join(kb, "a.md"), []byte("A\n"), 0o644)
	before := filesUnder(t, kb)
	unchanged := func(what string) {
		t.Helper()
		if got := filesUnder(t, kb); strings.Join(got, "|") != strings.Join(before, "|") {
			t.Fatalf("%s changed the library: %v", what, got)
		}
	}
	for _, c := range []struct{ tool, args, bare, lead string }{
		{"write_kb_file", `{"path":"/fieldwork/proj/w.csv","content":"a,b\n"}`, "fieldwork/proj/w.csv", "Not written: "},
		{"copy_kb_files", `{"paths":["a.md"],"dest":"/fieldwork/proj"}`, "fieldwork/proj", "Nothing was done: "},
		{"move_kb_files", `{"paths":["a.md"],"dest":"/fieldwork/proj"}`, "fieldwork/proj", "Nothing was done: "},
		{"copy_kb_files", `{"paths":["a.md"],"dest":"/fieldwork"}`, "fieldwork", "Nothing was done: "},
	} {
		o, _ := m.executeInGo(r, c.tool, c.args, ToolCtx{})
		if o == nil || !o.Failed || !strings.HasPrefix(o.Result, c.lead) {
			t.Fatalf("%s %s: not refused: %+v", c.tool, c.args, o)
		}
		for _, want := range []string{
			"neither the library nor the computer the Studio runs on has a folder fieldwork at its top",
			"makes no new folder at a library's top from a path with a slash in front",
			"without the slash in front: " + c.bare + ".",
			"If a folder on a computer was meant",
		} {
			if !strings.Contains(o.Result, want) {
				t.Errorf("%s %s: %q does not say %q", c.tool, c.args, o.Result, want)
			}
		}
		unchanged(c.tool)
	}
	// A file at the top, and a folder the library has, as before.
	for _, c := range []struct{ path, at string }{{"/w.csv", "w.csv"}, {"/notes/b.md", "notes/b.md"}} {
		if o, _ := m.executeInGo(r, "write_kb_file", callJSON(map[string]any{"path": c.path, "content": "x\n"}), ToolCtx{}); o == nil || o.Failed {
			t.Errorf("write %s: %+v", c.path, o)
		}
		if _, err := os.Stat(filepath.Join(kb, c.at)); err != nil {
			t.Error(err)
		}
	}
	if o, _ := m.executeInGo(r, "copy_kb_files", `{"paths":["a.md"],"dest":"/notes"}`, ToolCtx{}); o == nil || o.Failed {
		t.Errorf("copy to /notes: %+v", o)
	}
	// A read is not refused for it.
	if o, _ := m.executeInGo(r, "read_original", `{"path":"/fieldwork/proj/w.csv"}`, ToolCtx{}); o != nil && strings.Contains(o.Result, "makes no new folder") {
		t.Errorf("read: %+v", o)
	}
	// Without the slash, it is made in the library.
	if o, _ := m.executeInGo(r, "write_kb_file", `{"path":"fieldwork/proj/w.csv","content":"a,b\n"}`, ToolCtx{}); o == nil || o.Failed {
		t.Errorf("write without the slash: %+v", o)
	}
	if _, err := os.Stat(filepath.Join(kb, "fieldwork", "proj", "w.csv")); err != nil {
		t.Error(err)
	}
}

// In a library on another computer, whose top cannot be seen from here, a
// call that makes something by a path with a slash in front gets the same
// answer; a read goes there as before.
func TestNoNewFolderInALibraryOnAnotherComputer(t *testing.T) {
	m, _ := listingStudio(t)
	labOnAnotherComputer(t, m)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	if rootHas("fieldwork") {
		t.Skip("this computer has /fieldwork")
	}
	call := func(tool string, args map[string]any) *Outcome {
		t.Helper()
		args["library"] = "u-lab"
		got, wrong := m.libraryPaths(r, tool, args, ToolCtx{})
		if wrong != nil {
			return wrong
		}
		return m.outsidePaths(r, tool, got, ToolCtx{})
	}
	for _, c := range []struct {
		tool string
		args map[string]any
		bare string
	}{
		{"write_kb_file", map[string]any{"path": "/fieldwork/proj/w.csv", "content": "x"}, "fieldwork/proj/w.csv"},
		{"move_kb_files", map[string]any{"paths": []any{"a.md"}, "dest": "/fieldwork/proj"}, "fieldwork/proj"},
	} {
		o := call(c.tool, c.args)
		if o == nil || !strings.Contains(o.Result, "the top of Lab quotes cannot be seen from here") || !strings.Contains(o.Result, "without the slash in front: "+c.bare+".") {
			t.Errorf("%s: %+v", c.tool, o)
		}
	}
	if o := call("read_kb_file", map[string]any{"path": "/fieldwork/proj/w.csv"}); o != nil {
		t.Errorf("read: %+v", o)
	}
}

// Where a library is named Home and My library has a folder home at its
// top, the hint says what reaches each: the path without the slash is the
// library Home's; the folder needs its library named in the call.
func TestTheHintSaysWhatReachesTheLibraryAndTheFolder(t *testing.T) {
	dir := t.TempDir()
	kb, src := filepath.Join(dir, "kb"), filepath.Join(dir, "lib")
	os.MkdirAll(filepath.Join(kb, "home"), 0o755)
	os.MkdirAll(src, 0o755)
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
		{ID: "home-lib", Label: "Home", Local: true, Writable: true, SourceRoot: src, IndexRoot: filepath.Join(dir, "ix", "home-lib")},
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
	o, _ := m.executeInGo(r, "write_kb_file", `{"path":"/home/person/out/top5.csv","content":"a,b\n"}`, ToolCtx{})
	if o == nil || !o.Failed {
		t.Fatalf("%+v", o)
	}
	for _, want := range []string{
		"Where the user means the library Home, name the path without the slash in front: home/person/out/top5.csv.",
		"Where the user means the folder home at the top of " + m.mainPlace(r).label() + `, name that library in the call as well, library "kb", with the same path: home/person/out/top5.csv.`,
	} {
		if !strings.Contains(o.Result, want) {
			t.Errorf("%q does not say %q", o.Result, want)
		}
	}
	if strings.Contains(o.Result, "or the folder") {
		t.Errorf("one hint for both: %q", o.Result)
	}
	if got := filesUnder(t, kb); strings.Join(got, "|") != "home" {
		t.Errorf("the main library: %v", got)
	}
	// The folder alone: the path without the slash reaches it.
	other.libs = other.libs[:1]
	o, _ = m.executeInGo(r, "write_kb_file", `{"path":"/home/person/out/top5.csv","content":"a,b\n"}`, ToolCtx{})
	if o == nil || !strings.Contains(o.Result, "Where the user means the folder home at the top of "+m.mainPlace(r).label()+", name the path without the slash in front: home/person/out/top5.csv.") {
		t.Errorf("the folder alone: %+v", o)
	}
}

// rootFolderWithFile is a folder at this computer's root that is not one of
// computerTops, and a file in it.
func rootFolderWithFile(t *testing.T) (string, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("no folders at the root here")
	}
	tops, _ := os.ReadDir("/")
	names := []string{}
	for _, e := range tops {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for _, n := range names {
		if computerTops[strings.ToLower(n)] || strings.ContainsAny(n, " +") {
			continue
		}
		if st, err := os.Stat("/" + n); err != nil || !st.IsDir() {
			continue
		}
		subs, err := os.ReadDir("/" + n)
		if err != nil {
			continue
		}
		for _, s := range subs {
			if st, err := os.Stat(filepath.Join("/"+n, s.Name())); err == nil && st.Mode().IsRegular() && !strings.ContainsAny(s.Name(), " :") {
				return n, s.Name()
			}
		}
	}
	t.Skip("no folder at the root with a file in it")
	return "", ""
}

// A path from the root that is in the library and on the computer alike
// is the library's, and a read of it says the computer has one there too,
// in the Studio's note, a paragraph of its own after the file's text, which
// ends as it is on the disk; after a listing of folders only, the listing
// keeps its lines. Where only the library has it, nothing more is said.
func TestAReadOfATieSaysTheComputerHasOneToo(t *testing.T) {
	m, kb := listingStudio(t)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	top, file := rootFolderWithFile(t)
	os.MkdirAll(filepath.Join(kb, top), 0o755)
	place := "/" + top + "/" + file
	note := "[the Studio's note: the computer the Studio runs on has " + place + " too, outside every library; what is above is the library's.]"
	for _, disk := range []string{"the library's copy\n", "the library's copy, no line break at its end"} {
		os.WriteFile(filepath.Join(kb, top, file), []byte(disk), 0o644)
		for _, tool := range []string{"read_original", "read_kb_file"} {
			o, _ := m.executeInGo(r, tool, callJSON(map[string]any{"path": place}), ToolCtx{})
			if o == nil || o.Failed {
				t.Fatalf("%s %s: %+v", tool, place, o)
			}
			sep := "\n\n"
			if strings.HasSuffix(disk, "\n") {
				sep = "\n"
			}
			if !strings.HasSuffix(o.Result, "\n"+disk+sep+note) {
				t.Errorf("%s %q: %q does not end with the file's text, a blank line and %q", tool, disk, o.Result, note)
			}
		}
	}
	os.WriteFile(filepath.Join(kb, top, "only-here.md"), []byte("only in the library\n"), 0o644)
	o, _ := m.executeInGo(r, "read_original", callJSON(map[string]any{"path": "/" + top + "/only-here.md"}), ToolCtx{})
	if o == nil || o.Failed || strings.Contains(o.Result, "the Studio's note") {
		t.Errorf("read of the library's alone: %+v", o)
	}
	// A listing of folders only: its lines, then the note.
	os.Remove(filepath.Join(kb, top, file))
	os.Remove(filepath.Join(kb, top, "only-here.md"))
	os.MkdirAll(filepath.Join(kb, top, "proj"), 0o755)
	o, _ = m.executeInGo(r, "list_kb_dir", callJSON(map[string]any{"path": "/" + top}), ToolCtx{})
	want := "d " + top + "/proj/\n\n[the Studio's note: the computer the Studio runs on has /" + top + " too, outside every library; what is above is the library's.]"
	if o == nil || o.Failed || o.Result != want {
		t.Errorf("list /%s: %+v, want %q", top, o, want)
	}
}
