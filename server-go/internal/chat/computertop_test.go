package chat

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// A library with a folder "home" at its top, as the old fault left in some:
// a path from the root that starts with a computer's folder (/home, /var,
// /Users, ...) is still a place on the computer. Nothing is written, read
// or deleted in the library's folder of that name, the card of a delete
// says so as the run does, and the answer says how to name the library's
// own folder: the same path without the slash in front.
func TestAComputerFolderAtTheLibrarysTopIsStillTheComputers(t *testing.T) {
	m, kb := listingStudio(t)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	stray := filepath.Join(kb, "home", "person", "out", "stray.csv")
	os.MkdirAll(filepath.Dir(stray), 0o755)
	os.WriteFile(stray, []byte("left,behind\n"), 0o644)
	os.MkdirAll(filepath.Join(kb, "var"), 0o755)
	before := filesUnder(t, kb)
	unchanged := func(what string) {
		t.Helper()
		if got := filesUnder(t, kb); strings.Join(got, "|") != strings.Join(before, "|") {
			t.Fatalf("%s changed the library: %v", what, got)
		}
	}
	refused := func(what string, o *Outcome, place, bare string) {
		t.Helper()
		if o == nil || !o.Failed || !strings.Contains(o.Result, place+" is a place") || !strings.Contains(o.Result, "outside every library") {
			t.Fatalf("%s: not refused: %+v", what, o)
		}
		if !strings.Contains(o.Result, "without the slash in front: "+bare) {
			t.Errorf("%s: %q does not say how to name the library's folder %s", what, o.Result, bare)
		}
		if strings.Contains(o.Result, "left,behind") {
			t.Errorf("%s: read the library's file: %q", what, o.Result)
		}
	}

	o, _ := m.executeInGo(r, "write_kb_file", `{"path":"/home/person/out/top5.csv","content":"a,b\n"}`, ToolCtx{})
	refused("write", o, "/home/person/out/top5.csv", "home/person/out/top5.csv")
	unchanged("write")
	o, _ = m.executeInGo(r, "write_kb_file", `{"path":"/home/person/out/top5.csv","content":"a,b\n","library":"kb"}`, ToolCtx{})
	refused("write naming the library", o, "/home/person/out/top5.csv", "home/person/out/top5.csv")
	unchanged("write naming the library")

	// The delete: its card (Prepare, on a request the loop has not marked)
	// and its run alike.
	del := callJSON(map[string]any{"paths": []string{"/home/person/out/stray.csv"}})
	prep, err := goTools{m: m}.Prepare(r, "delete_kb_files", del, "")
	if err != nil || prep == nil || !strings.Contains(prep.Problem, "outside every library") || !strings.Contains(prep.Problem, "Nothing ran") {
		t.Fatalf("the delete's card: %+v %v", prep, err)
	}
	if !strings.Contains(prep.Problem, "without the slash in front: home/person/out/stray.csv") {
		t.Errorf("the delete's card: %q", prep.Problem)
	}
	o, _ = m.executeInGo(r, "delete_kb_files", del, ToolCtx{})
	refused("delete", o, "/home/person/out/stray.csv", "home/person/out/stray.csv")
	unchanged("delete")

	for _, c := range []struct{ tool, args, place, bare string }{
		{"read_kb_file", `{"path":"/home/person/out/stray.csv"}`, "/home/person/out/stray.csv", "home/person/out/stray.csv"},
		{"read_original", `{"path":"/home/person/out/stray.csv"}`, "/home/person/out/stray.csv", "home/person/out/stray.csv"},
		{"list_kb_dir", `{"path":"/var/log"}`, "/var/log", "var/log"},
		{"move_kb_files", `{"paths":["/home/person/out/stray.csv"],"dest":"old"}`, "/home/person/out/stray.csv", "home/person/out/stray.csv"},
	} {
		o, _ := m.executeInGo(r, c.tool, c.args, ToolCtx{})
		refused(c.tool, o, c.place, c.bare)
		unchanged(c.tool)
	}

	// Named without the slash, it is the library's folder.
	if o, _ := m.executeInGo(r, "read_original", `{"path":"home/person/out/stray.csv"}`, ToolCtx{}); o == nil || o.Failed || !strings.Contains(o.Result, "left,behind") {
		t.Errorf("read without the slash: %+v", o)
	}
	if o, _ := m.executeInGo(r, "write_kb_file", `{"path":"home/person/out/top5.csv","content":"a,b\n"}`, ToolCtx{}); o == nil || o.Failed {
		t.Errorf("write without the slash: %+v", o)
	}
	if _, err := os.Stat(filepath.Join(kb, "home", "person", "out", "top5.csv")); err != nil {
		t.Error(err)
	}
	// A path in the library's own folder on the computer is the library's,
	// whatever its first folder; so is the library named at the front.
	inside := filepath.Join(kb, "home", "person", "out", "stray.csv")
	if o, _ := m.executeInGo(r, "read_original", callJSON(map[string]any{"path": inside}), ToolCtx{}); o == nil || o.Failed || !strings.Contains(o.Result, "left,behind") {
		t.Errorf("read by the library's folder: %+v", o)
	}
	if o, _ := m.executeInGo(r, "read_original", `{"path":"/My library/home/person/out/stray.csv"}`, ToolCtx{}); o == nil || o.Failed || !strings.Contains(o.Result, "left,behind") {
		t.Errorf("read by the library's name: %+v", o)
	}
}

// rootFolderWithSub is a folder at this computer's root that is not one of
// computerTops, and a folder in it.
func rootFolderWithSub(t *testing.T) (string, string) {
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
			if st, err := os.Stat(filepath.Join("/"+n, s.Name())); err == nil && st.IsDir() && !strings.ContainsAny(s.Name(), " :") {
				return n, s.Name()
			}
		}
	}
	t.Skip("no folder at the root with a folder in it")
	return "", ""
}

// Another folder at this computer's root (not one of computerTops) is the
// library's where its top has a folder of that name, unless the path is
// there on the computer and not in the library.
func TestARootFolderAtTheLibrarysTopIsTheLibrarysUnlessTheComputerHasThePath(t *testing.T) {
	m, kb := listingStudio(t)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	top, sub := rootFolderWithSub(t)
	os.MkdirAll(filepath.Join(kb, top), 0o755)
	write := func(p string) *Outcome {
		t.Helper()
		o, _ := m.executeInGo(r, "write_kb_file", callJSON(map[string]any{"path": p, "content": "x\n"}), ToolCtx{})
		return o
	}
	if o := write("/" + top + "/new-note.md"); o == nil || o.Failed {
		t.Errorf("/%s/new-note.md: %+v", top, o)
	}
	if _, err := os.Stat(filepath.Join(kb, top, "new-note.md")); err != nil {
		t.Error(err)
	}
	o := write("/" + top + "/" + sub + "/new-note.md")
	if o == nil || !o.Failed || !strings.Contains(o.Result, "outside every library") || !strings.Contains(o.Result, "without the slash in front: "+top+"/"+sub+"/new-note.md") {
		t.Errorf("/%s/%s/new-note.md, there on the computer: %+v", top, sub, o)
	}
	if _, err := os.Stat(filepath.Join(kb, top, sub)); err == nil {
		t.Errorf("made %s/%s in the library", top, sub)
	}
	os.MkdirAll(filepath.Join(kb, top, sub), 0o755)
	if o := write("/" + top + "/" + sub + "/new-note.md"); o == nil || o.Failed {
		t.Errorf("/%s/%s/new-note.md, in the library too: %+v", top, sub, o)
	}
}

// labOnAnotherComputer gives m's person a library on another computer,
// Lab quotes (u-lab), whose top cannot be seen from here.
func labOnAnotherComputer(t *testing.T, m *Module) {
	t.Helper()
	dir := t.TempDir()
	h := sha256.Sum256([]byte("single"))
	ix := filepath.Join(dir, "ix")
	ud := filepath.Join(ix, "users", hex.EncodeToString(h[:])[:16])
	os.MkdirAll(ud, 0o755)
	os.WriteFile(filepath.Join(ud, "owner"), []byte("single"), 0o644)
	b, _ := json.Marshal([]any{map[string]any{"id": "u-lab", "label": "Lab quotes", "transport": "ssh", "site": "ada@storage-lab1", "destination": "ada@storage-lab1", "existing": true,
		"resource": "", "sourceDir": "", "sourceRoot": nil, "indexRoot": "/home/ada/.gufi/lab", "gufiBin": "/opt/gufi/bin", "state": "ready", "run": nil, "error": nil, "builtAt": nil, "directories": 3, "files": 1, "scheduler": nil}})
	os.WriteFile(filepath.Join(ud, "libraries.json"), b, 0o644)
	getenv := func(string) string { return "" }
	pool := remote.New(remote.Options{Getenv: getenv, IndexBase: ix, Spawn: func(_, _, _ string) *exec.Cmd { return exec.Command("bash", "-c", "exit 255") }})
	t.Cleanup(pool.Close)
	reg := libraries.New(libraries.Options{KBRoot: filepath.Join(dir, "kb"), IndexBase: ix, GufiIndex: filepath.Join(ix, "gufi", "kb"), GufiBin: filepath.Join(dir, "no-gufi"), Getenv: getenv, SSHSite: remote.SSHSite})
	m.Corpus = &Corpus{Reg: reg, Search: &search.Engine{Reg: reg, Keys: libraries.DeploymentKeys{Getenv: getenv}, IndexBase: ix, KBRoot: filepath.Join(dir, "kb"), GufiBin: filepath.Join(dir, "no-gufi"), Getenv: getenv,
		Pool: pool, Remote: &remote.Runners{Pool: pool}}}
}

// A library on another computer, whose top cannot be seen from here: a
// path that starts with a computer's folder is refused as everywhere; one
// that starts with another folder at this computer's root is read there as
// before, and nothing is moved, deleted or written by it.
func TestARootFolderInALibraryOnAnotherComputer(t *testing.T) {
	m, _ := listingStudio(t)
	labOnAnotherComputer(t, m)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	top, _ := rootFolderWithSub(t)
	call := func(tool string, args map[string]any) *Outcome {
		t.Helper()
		args["library"] = "u-lab"
		got, wrong := m.libraryPaths(r, tool, args, ToolCtx{})
		if wrong != nil {
			return wrong
		}
		return m.outsidePaths(r, tool, got, ToolCtx{})
	}
	if o := call("read_kb_file", map[string]any{"path": "/home/ada/a.md"}); o == nil || !strings.Contains(o.Result, "outside every library") || !strings.Contains(o.Result, "without the slash in front: home/ada/a.md") {
		t.Errorf("read /home/ada/a.md: %+v", o)
	}
	if o := call("read_kb_file", map[string]any{"path": "/" + top + "/a.md"}); o != nil {
		t.Errorf("read /%s/a.md: %+v", top, o)
	}
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"move_kb_files", map[string]any{"paths": []any{"/" + top + "/a.md"}, "dest": "old"}},
		{"move_kb_files", map[string]any{"paths": []any{"a.md"}, "dest": "/" + top + "/old"}},
		{"rename_kb_file", map[string]any{"path": "/" + top + "/a.md", "name": "b.md"}},
		{"write_kb_file", map[string]any{"path": "/" + top + "/a.md", "content": "x"}},
	} {
		if o := call(c.tool, c.args); o == nil || !strings.Contains(o.Result, "Nothing") || !strings.Contains(o.Result, "without the slash in front: "+top+"/") {
			t.Errorf("%s %v: %+v", c.tool, c.args, o)
		}
	}
}

// A place on another computer than the Studio's is said in one sentence
// that does not contradict itself.
func TestAPlaceOnAnotherComputerIsSaidOnce(t *testing.T) {
	m, _ := listingStudio(t)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	for _, p := range []string{"/Users/person/Desktop/top5.csv", `C:\Users\person\Desktop\top5.csv`} {
		o, _ := m.executeInGo(r, "write_kb_file", callJSON(map[string]any{"path": p, "content": "x\n"}), ToolCtx{})
		if o == nil || !o.Failed {
			t.Fatalf("%q: %+v", p, o)
		}
		if !strings.Contains(o.Result, p+" is a place on a computer other than the one the Studio runs on, outside every library") || strings.Contains(o.Result, "a place on the computer,") || strings.Contains(o.Result, "It is not on the computer") {
			t.Errorf("%q: %s", p, o.Result)
		}
	}
	o, _ := m.executeInGo(r, "write_kb_file", `{"path":"/tmp/top5.csv","content":"x\n"}`, ToolCtx{})
	if o == nil || !strings.Contains(o.Result, "/tmp/top5.csv is a place on the computer the Studio runs on, outside every library") {
		t.Errorf("/tmp: %+v", o)
	}
}

// A library named Home (as one made of a person's home folder may be): a
// path from the root that starts with /home is still the computer's, not
// that library's. Nothing is written or read in it, and the answer says to
// name the library without the slash in front, which then is the
// library's. A library with another name at the front stays as it is.
func TestALibraryNamedHomeDoesNotTakeTheComputersHome(t *testing.T) {
	dir := t.TempDir()
	kb, src := filepath.Join(dir, "kb"), filepath.Join(dir, "lib")
	os.MkdirAll(kb, 0o755)
	os.MkdirAll(filepath.Join(src, "person", "notes"), 0o755)
	os.WriteFile(filepath.Join(src, "person", "notes", "keep.md"), []byte("kept here\n"), 0o644)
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
	before := filesUnder(t, src)

	o, _ := m.executeInGo(r, "write_kb_file", `{"path":"/home/person/out/top5.csv","content":"a,b\n"}`, ToolCtx{})
	if o == nil || !o.Failed || !strings.Contains(o.Result, "outside every library") {
		t.Errorf("write: not refused: %+v", o)
	} else if !strings.Contains(o.Result, "Where the user means the library Home, name the path without the slash in front: home/person/out/top5.csv.") {
		t.Errorf("write: %q does not say how to name the library", o.Result)
	}
	if got := filesUnder(t, src); strings.Join(got, "|") != strings.Join(before, "|") {
		t.Fatalf("write changed the library Home: %v", got)
	}
	if got := filesUnder(t, kb); len(got) != 0 {
		t.Fatalf("write changed the main library: %v", got)
	}
	for _, tool := range []string{"read_kb_file", "read_original"} {
		o, _ := m.executeInGo(r, tool, `{"path":"/home/person/notes/keep.md"}`, ToolCtx{})
		if o == nil || !o.Failed || !strings.Contains(o.Result, "outside every library") || strings.Contains(o.Result, "kept here") {
			t.Errorf("%s: %+v", tool, o)
		}
	}

	// Without the slash it is the library's, its name in any case.
	// (The read tools find a library in the corpus's list, which this fake
	// does not fill: the call's library and path are what they get.)
	if got := m.libraryFromPath(r, map[string]any{"path": "home/person/notes/keep.md"}); got["library"] != "home-lib" || got["path"] != "person/notes/keep.md" {
		t.Errorf("read without the slash: %v", got)
	}
	if o, _ := m.executeInGo(r, "write_kb_file", `{"path":"home/person/out/top5.csv","content":"a,b\n"}`, ToolCtx{}); o == nil || o.Failed {
		t.Errorf("write without the slash: %+v", o)
	}
	if _, err := os.Stat(filepath.Join(src, "person", "out", "top5.csv")); err != nil {
		t.Errorf("not written in the library Home: %v", err)
	}
	if got := filesUnder(t, kb); len(got) != 0 {
		t.Errorf("the main library got %v", got)
	}
}
