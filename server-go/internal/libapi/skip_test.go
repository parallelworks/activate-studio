package libapi

import (
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"github.com/parallelworks/activate-studio/server-go/internal/skipfile"
)

func (f *buildFixture) text(u string) (int, string) {
	f.t.Helper()
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, httptest.NewRequest("GET", u, nil))
	b, _ := io.ReadAll(w.Body)
	return w.Code, string(b)
}

func strs(v any) []string {
	var out []string
	l, _ := v.([]any)
	for _, x := range l {
		out = append(out, x.(string))
	}
	return out
}

// A library on a file server with snapshot folders leaves them out by
// default; the add form leaves out a folder and a file type besides, as
// lists of its own; its log is its lines alone, and its support text says
// what it is, what it leaves out and how its build went.
func TestLeftOutFoldersAndTypes(t *testing.T) {
	f := newBuildFixture(t)
	src := filepath.Join(f.dir, "share")
	put(t, filepath.Join(src, "intro.md"), "# Intro\nThe quokka survey.\n")
	put(t, filepath.Join(src, ".snapshot", "hourly.0", "intro.md"), "# Intro\nThe quokka survey.\n")
	put(t, filepath.Join(src, "Archive", "old.md"), "# Old\nThe wombat survey.\n")
	put(t, filepath.Join(src, "logs", "run.txt"), "numbat counts\n")
	put(t, filepath.Join(src, "logs", "notes.md"), "# Notes\nThe bilby counts.\n")

	code, b := f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": src, "label": "Share", "id": "share",
		"leaveOut": map[string]any{"dirs": []any{"Archive"}, "types": []any{"txt"}}})
	if code != 200 {
		t.Fatalf("build: %d %v", code, b)
	}
	l := f.waitReady("share")
	tree := l["indexRoot"].(string)

	if got := f.hits("quokka", "share"); len(got) != 1 || strings.Contains(got[0], ".snapshot") {
		t.Errorf("quokka: %q", got)
	}
	if got := f.hits("wombat", "share"); len(got) != 0 {
		t.Errorf("wombat, in a folder left out: %q", got)
	}
	if got := f.hits("numbat", "share"); len(got) != 0 {
		t.Errorf("numbat, in a file type left out: %q", got)
	}
	if got := f.hits("bilby", "share"); len(got) != 1 {
		t.Errorf("bilby: %q", got)
	}
	for _, rel := range []string{".snapshot", "Archive"} {
		if _, err := os.Stat(filepath.Join(tree, rel)); err == nil {
			t.Errorf("%s is in the index", rel)
		}
	}
	// The file left unread keeps its name.
	if _, err := os.Stat(filepath.Join(tree, "logs", "db.db")); err != nil {
		t.Errorf("logs is not in the index: %v", err)
	}

	_, s := f.call("GET", "/api/libraries/share/skip", nil)
	dirs := strs(s["dirs"])
	if s["ownDirs"] != true || !slices.Contains(dirs, "Archive") || !slices.Contains(dirs, ".snapshot") || !slices.Equal(strs(s["types"]), []string{".txt"}) || s["ownTypes"] != true {
		t.Errorf("lists: %v", s)
	}

	// Its log: its own lines, the passes' and the build's.
	code, log := f.text("/api/libraries/share/log")
	if code != 200 || !strings.Contains(log, "library=share]") || !strings.Contains(log, "] text: ") {
		t.Errorf("log %d:\n%s", code, log)
	}
	for _, line := range strings.Split(strings.TrimSpace(log), "\n") {
		if !strings.Contains(line, "library=share]") {
			t.Errorf("not its line: %q", line)
		}
	}
	code, sup := f.text("/api/libraries/share/support")
	for _, want := range []string{"Library: Share (share)", "Folder: " + src, "Folders left out: ", "Archive (this library's own list)", "File types left out: .txt (this library's own list)", "State: ready", "Last pass:", "  text: done", "this library's lines, newest last:", "library=share]"} {
		if !strings.Contains(sup, want) {
			t.Errorf("support %d: no %q in\n%s", code, want, sup)
		}
	}

	// Back to the lists for all; a change of those reaches it.
	if code, s = f.call("PUT", "/api/libraries/share/skip", map[string]any{"follow": true}); code != 200 || s["ownDirs"] != false || s["ownTypes"] != false {
		t.Fatalf("follow: %d %v", code, s)
	}
	if code, s = f.call("PUT", "/api/index/skip", map[string]any{"types": []any{"ISO", "*.vmdk"}}); code != 200 || !slices.Equal(strs(s["types"]), []string{".iso", ".vmdk"}) {
		t.Fatalf("all: %d %v", code, s)
	}
	if _, s = f.call("GET", "/api/libraries/share/skip", nil); !slices.Equal(strs(s["types"]), []string{".iso", ".vmdk"}) || s["ownTypes"] != false || !slices.Equal(strs(s["dirs"]), skipfile.Default) {
		t.Errorf("follows: %v", s)
	}
	// The next sync applies them: the folder is indexed, and the file type
	// no longer left out is read.
	if _, err := f.s.builds.sync("share"); err != nil {
		t.Fatal(err)
	}
	if got := f.hits("wombat", "share"); len(got) != 1 {
		t.Errorf("wombat, after the sync: %q", got)
	}
	if got := f.hits("numbat", "share"); len(got) != 1 {
		t.Errorf("numbat, after the sync: %q", got)
	}
	// And a type left out again loses its text at the sync after.
	if code, _ := f.call("PUT", "/api/libraries/share/skip", map[string]any{"types": []any{".txt"}}); code != 200 {
		t.Fatal(code)
	}
	if _, err := f.s.builds.sync("share"); err != nil {
		t.Fatal(err)
	}
	if got := f.hits("numbat", "share"); len(got) != 0 {
		t.Errorf("numbat, left out again: %q", got)
	}
	// An index built before .snapshot was listed holds the snapshots, and
	// the sync, which looks at no folder whose name starts with a dot,
	// would keep them: the first sync after the upgrade takes them out.
	put(t, filepath.Join(tree, ".snapshot", "hourly.0", "db.db"), "")
	put(t, filepath.Join(tree, "logs", "~snapshot", "db.db"), "")
	rec := index.ReadDepthRecord(f.s.builds.depthFile("share"))
	rec.SkipDirs = nil
	index.WriteDepthRecord(f.s.builds.depthFile("share"), *rec)
	if _, err := f.s.builds.sync("share"); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{".snapshot", "logs/~snapshot"} {
		if _, err := os.Stat(filepath.Join(tree, rel)); err == nil {
			t.Errorf("%s is still in the index", rel)
		}
	}
	if _, err := os.Stat(filepath.Join(tree, "logs", "db.db")); err != nil {
		t.Errorf("logs went too: %v", err)
	}
	if code, log := f.text("/api/libraries/share/log"); !strings.Contains(log, "took 2 folders named .snapshot, ~snapshot out of the index") {
		t.Errorf("log %d:\n%s", code, log)
	}
	if got := index.ReadDepthRecord(f.s.builds.depthFile("share")); got == nil || !slices.Contains(got.SkipDirs, ".snapshot") {
		t.Errorf("record: %+v", got)
	}

	// Bad lists are refused before anything is added.
	if code, _ := f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": src, "id": "again", "leaveOut": map[string]any{"dirs": "Archive"}}); code != 400 {
		t.Errorf("a leaveOut not a list: %d", code)
	}
	if code, _ := f.call("PUT", "/api/libraries/share/skip", map[string]any{}); code != 400 {
		t.Errorf("an empty change: %d", code)
	}
	if code, _ := f.call("GET", "/api/libraries/nope/skip", nil); code != 404 {
		t.Errorf("no such library: %d", code)
	}
}
