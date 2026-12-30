package chat

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// show_in_viewer called with path, or paths of one file, in place of
// target opens that file; called with several, or none, it says which
// argument it needs, not "Not found" with an empty name.
func TestShowInViewerTakesPathAsTarget(t *testing.T) {
	m, kb := listingStudio(t)
	os.WriteFile(filepath.Join(kb, "seals.md"), []byte("Seals\n"), 0o644)
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	show := func(args map[string]any) *Outcome {
		t.Helper()
		b, _ := json.Marshal(args)
		o, ok := m.executeInGo(r, "show_in_viewer", string(b), ToolCtx{})
		if !ok || o == nil {
			t.Fatalf("%v: not run", args)
		}
		return o
	}
	for _, args := range []map[string]any{
		{"path": "seals.md"},
		{"paths": []string{"seals.md"}},
		{"paths": "seals.md"},
		{"kind": "file", "path": "seals.md", "target": " "},
	} {
		if o := show(args); o.Failed || !strings.Contains(o.Result, "#open=file:seals.md") {
			t.Errorf("%v: %+v", args, o)
		}
	}
	if o := show(map[string]any{"paths": []string{"seals.md", "other.md"}}); !o.Failed || !strings.Contains(o.Result, "one file") || !strings.Contains(o.Result, "seals.md") || !strings.Contains(o.Result, "other.md") {
		t.Errorf("two files: %+v", o)
	}
	for _, args := range []map[string]any{{}, {"target": ""}, {"kind": "file"}} {
		o := show(args)
		if !o.Failed || !strings.Contains(o.Result, "target") || strings.Contains(o.Result, "Not found") {
			t.Errorf("%v: %+v", args, o)
		}
	}
}
