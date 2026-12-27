package chat

import (
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// The assistant's rename and move in the main library do not take away a
// folder that is, or holds, another library's (one level down, inner, and
// two, notes/deep): the tool answers with the reason kb gives, and nothing
// changes. What is in such a folder is renamed as any file.
func TestTheAssistantKeepsTheLibrariesInTheMainOne(t *testing.T) {
	b := newOneBed(t, "")
	for _, p := range []string{"inner/a.md", "notes/deep/b.md", "other/o.md"} {
		os.MkdirAll(filepath.Join(b.kb, filepath.Dir(p)), 0o755)
		os.WriteFile(filepath.Join(b.kb, p), []byte("x"), 0o644)
	}
	inner, deep := filepath.Join(b.kb, "inner"), filepath.Join(b.kb, "notes", "deep")
	// As libapi says it (localHolds), for these two libraries.
	kbpkg.SetLocalHooks(&kbpkg.LocalHooks{Holds: func(lib kbpkg.Library, _ *auth.User) func(string, bool) string {
		return func(abs string, _ bool) string {
			switch {
			case lib.ID != kbpkg.PrimaryID:
			case abs == inner:
				return "This folder is the folder of inner, a library of this Studio. Remove that library first, in Settings, Indexing, Libraries."
			case abs == deep:
				return "This folder is the folder of deep, a library of this Studio. Remove that library first, in Settings, Indexing, Libraries."
			case strings.HasPrefix(deep, abs+string(filepath.Separator)):
				return "This folder holds deep, a library of this Studio. Remove that library first, in Settings, Indexing, Libraries."
			}
			return ""
		}
	}})
	t.Cleanup(func() { kbpkg.SetLocalHooks(nil) })
	tree := func() []string {
		var out []string
		filepath.WalkDir(b.kb, func(p string, d fs.DirEntry, err error) error {
			if err == nil && p != b.kb {
				rel, _ := filepath.Rel(b.kb, p)
				out = append(out, rel)
			}
			return nil
		})
		slices.Sort(out)
		return out
	}
	before := tree()
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	for path, why := range map[string]string{"inner": "is the folder of inner", "notes/deep": "is the folder of deep", "notes": "holds deep"} {
		for _, c := range []struct{ tool, args string }{
			{"rename_kb_file", `{"path":"` + path + `","name":"renamed"}`},
			{"rename_kb_file", `{"path":"My library/` + path + `","name":"renamed"}`},
			{"move_kb_files", `{"paths":["` + path + `"],"dest":"other"}`},
			{"move_kb_files", `{"paths":["` + path + `"],"name":"renamed"}`},
			{"delete_kb_files", `{"paths":["` + path + `"]}`},
		} {
			out := b.call(r, "c-keep", c.tool, c.args)
			if !strings.Contains(out.Result, why) || !strings.Contains(out.Result, "Remove that library first, in Settings, Indexing, Libraries.") {
				t.Errorf("%s %s: %+v", c.tool, c.args, out)
			}
			if got := tree(); !slices.Equal(got, before) {
				t.Fatalf("%s %s changed the library: %q", c.tool, c.args, got)
			}
		}
	}
	b.mustRun(t, r, "rename_kb_file", `{"path":"inner/a.md","name":"a2.md"}`)
	b.mustRun(t, r, "move_kb_files", `{"paths":["notes/deep/b.md"],"dest":"notes"}`)
	if !b.inMain("inner/a2.md") || !b.inMain("notes/b.md") {
		t.Fatalf("a file in a library's folder: %q", tree())
	}
}
