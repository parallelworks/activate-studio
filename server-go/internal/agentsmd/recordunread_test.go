package agentsmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The record of the folders the Studio wrote in people's own libraries is
// not written over while it cannot be read: a change there is refused
// before it is made, and once it reads the change goes and is kept.
func TestASpaceRecordNotReadRefusesAChangeFirst(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("an account that permissions apply to")
	}
	srv, root, stand := server(t)
	if code, out := call(t, srv, "POST", "/api/agents-md/apply", map[string]any{"library": "mine", "folder": "notes", "instructions": "reviewer"}); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	file := filepath.Join(filepath.Dir(root), "ix", "agents-md", "space-folders.json")
	good, _ := os.ReadFile(file)
	os.Chmod(file, 0)
	t.Cleanup(func() { os.Chmod(file, 0o600) })
	stand.changed = nil

	code, out := call(t, srv, "POST", "/api/agents-md/apply", map[string]any{"library": "mine", "folder": "drafts", "instructions": "reviewer"})
	if code != 409 || !strings.Contains(out["error"].(string), "space-folders.json") {
		t.Fatalf("not refused: %d %v", code, out)
	}
	if code, _ := call(t, srv, "POST", "/api/agents-md/remove", map[string]any{"library": "mine", "folder": "notes", "instructions": "reviewer"}); code != 409 {
		t.Fatalf("a removal not refused: %d", code)
	}
	if len(stand.changed) != 0 || stand.files["drafts/AGENTS.md"] != "" {
		t.Fatalf("written in the library: %v", stand.changed)
	}
	// A change in the main library has no record to keep.
	if code, _ := call(t, srv, "POST", "/api/agents-md/apply", map[string]any{"folder": "agents/review", "instructions": "reviewer"}); code != 200 {
		t.Fatalf("the main library: %d", code)
	}
	os.Chmod(file, 0o600)
	if b, _ := os.ReadFile(file); string(b) != string(good) {
		t.Fatalf("written over: %s", b)
	}
	if code, _ := call(t, srv, "POST", "/api/agents-md/apply", map[string]any{"library": "mine", "folder": "drafts", "instructions": "reviewer"}); code != 200 {
		t.Fatalf("read again: %d", code)
	}
	if b, _ := os.ReadFile(file); !strings.Contains(string(b), `"notes"`) || !strings.Contains(string(b), `"drafts"`) {
		t.Errorf("kept: %s", b)
	}
}
