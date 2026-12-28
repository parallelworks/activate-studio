package chat

import (
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// A move or copy that puts nothing in its destination makes no folder
// there, nor any above it, in the main library and in a folder library: a
// folder into a new folder inside itself is refused, so the new folder
// would be inside it. A folder that was there before stays, empty or not.
func TestARefusedMoveOrCopyLeavesNoFolder(t *testing.T) {
	b := newROBed(t)
	for _, root := range []string{b.kb, b.rw} {
		os.MkdirAll(filepath.Join(root, "sub", "had"), 0o755)
		os.WriteFile(filepath.Join(root, "sub", "s.md"), []byte("s\n"), 0o644)
	}
	b.mainTop = tree(t, b.kb)
	rwTop := tree(t, b.rw)
	calls := []struct{ name, tool, args string }{
		{"a move in My library", "move_kb_files", `{"paths":["sub"],"dest":"sub/new/deeper"}`},
		{"a copy in My library", "copy_kb_files", `{"paths":["sub"],"dest":"sub/new/deeper"}`},
		{"a move into a folder that was there", "move_kb_files", `{"paths":["sub"],"dest":"sub/had/new"}`},
		{"a move into an empty folder that was there", "move_kb_files", `{"paths":["sub"],"dest":"sub/had"}`},
		{"a move in a folder library", "move_kb_files", `{"library":"ext-rw","paths":["sub"],"dest":"sub/new/deeper"}`},
		{"a copy in a folder library", "copy_kb_files", `{"library":"ext-rw","paths":["sub"],"dest":"sub/new/deeper"}`},
		{"a move in a folder library by its name", "move_kb_files", `{"paths":["ext-rw/sub"],"dest":"ext-rw/sub/new/deeper"}`},
	}
	for _, c := range calls {
		out := b.call(t, c.tool, c.args)
		if !out.Failed || !strings.Contains(out.Result, "into itself") || !strings.Contains(out.Result, "Nothing was") {
			t.Errorf("%s: %+v", c.name, out)
		}
		b.unchanged(t, c.name)
		if got := tree(t, b.rw); !maps.Equal(got, rwTop) {
			t.Errorf("%s: the folder library changed: %v", c.name, got)
		}
	}
	// One that moves something keeps the folder it made.
	out := b.call(t, "move_kb_files", `{"paths":["sub/s.md","sub"],"dest":"sub/new/deeper"}`)
	if out.Failed {
		t.Fatalf("a move of a file and its folder: %+v", out)
	}
	if _, err := os.Stat(filepath.Join(b.kb, "sub", "new", "deeper", "s.md")); err != nil {
		t.Fatalf("the file moved into the new folder: %v %+v", err, out)
	}
}

// The case seen: My library's folder inner is also a library, so a move of
// it into a new folder is refused, and that folder is not made.
func TestARefusedMoveOfALibrarysFolderMakesNoFolder(t *testing.T) {
	b := newOneBed(t, "")
	os.MkdirAll(filepath.Join(b.kb, "inner"), 0o755)
	os.WriteFile(filepath.Join(b.kb, "inner", "a.md"), []byte("x"), 0o644)
	inner := filepath.Join(b.kb, "inner")
	kbpkg.SetLocalHooks(&kbpkg.LocalHooks{Holds: func(lib kbpkg.Library, _ *auth.User) func(string, bool) string {
		return func(abs string, _ bool) string {
			if lib.ID == kbpkg.PrimaryID && abs == inner {
				return "This folder is the folder of inner, a library of this Studio. Remove that library first, in Settings, Indexing, Libraries."
			}
			return ""
		}
	}})
	t.Cleanup(func() { kbpkg.SetLocalHooks(nil) })
	names := func() []string {
		es, _ := os.ReadDir(b.kb)
		var out []string
		for _, e := range es {
			if !strings.HasPrefix(e.Name(), ".") {
				out = append(out, e.Name())
			}
		}
		slices.Sort(out)
		return out
	}
	before := names()
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	for _, dest := range []string{"moved", "moved/deeper"} {
		out := b.call(r, "c-keep", "move_kb_files", `{"paths":["inner"],"dest":"`+dest+`"}`)
		if !strings.Contains(out.Result, "is the folder of inner") || !strings.Contains(out.Result, "Nothing was moved.") {
			t.Errorf("%s: %+v", dest, out)
		}
		if got := names(); !slices.Equal(got, before) {
			t.Errorf("%s: My library's top is %q, was %q", dest, got, before)
		}
	}
}
