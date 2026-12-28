package chat

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// A folder in the main library that a sync keeps, found another than the
// one indexed (libraries.Registry.HeldWhyAt, through kb's hooks): the
// assistant writes nothing in it, a new file, an edit, a folder a copy
// makes or a move into it, and answers with the reason; the rest of the
// library takes its writes.
func TestTheAssistantWritesNothingInAFolderHeld(t *testing.T) {
	b := newOneBed(t, "")
	nas := filepath.Join(b.kb, "nas")
	os.MkdirAll(nas, 0o755)
	os.WriteFile(filepath.Join(b.kb, "a.md"), []byte("alpha"), 0o644)
	why := nas + " is empty and is not the folder that was indexed, so its drive is probably not connected. Connect it, or press Update index to use the folder as it is."
	kbpkg.SetLocalHooks(&kbpkg.LocalHooks{HeldAt: func(id, rel string) string {
		if id == kbpkg.PrimaryID && (rel == "nas" || strings.HasPrefix(rel, "nas/")) {
			return why
		}
		return ""
	}})
	t.Cleanup(func() { kbpkg.SetLocalHooks(nil) })
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	for _, c := range []struct{ tool, args string }{
		{"write_kb_file", `{"path":"nas/new.md","content":"x"}`},
		{"write_kb_file", `{"path":"nas/deep/new.md","content":"x"}`},
		{"copy_kb_files", `{"paths":["a.md"],"dest":"nas/sub"}`},
		{"copy_kb_files", `{"paths":["a.md"],"dest":"nas"}`},
		{"move_kb_files", `{"paths":["a.md"],"dest":"nas"}`},
	} {
		out := b.call(r, "c-held", c.tool, c.args)
		if !strings.Contains(out.Result, "is empty and is not the folder that was indexed") {
			t.Errorf("%s %s: %+v", c.tool, c.args, out)
		}
		if entries, _ := os.ReadDir(nas); len(entries) != 0 {
			t.Fatalf("%s %s wrote in the folder held: %v", c.tool, c.args, entries)
		}
	}
	b.mustRun(t, r, "write_kb_file", `{"path":"notes/new.md","content":"x"}`)
	if !b.inMain("notes/new.md") || !b.inMain("a.md") {
		t.Fatal("a write beside the folder held")
	}
}
