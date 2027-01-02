package chat

import (
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// apply_labels names a file of an added library with the library's name in
// front, as the other tools do, and counts one path as one.
func TestApplyLabelsNamesAnAddedLibrarysFile(t *testing.T) {
	m := labeledTree(t)
	if kb.Default == nil {
		t.Skip("no labels here")
	}
	o, _ := runHeld(t, m, "apply_labels", map[string]any{"paths": "plans/no.txt", "add": "draft", "library": "desktop"}, ToolCtx{})
	lib, err := m.namedLibrary("desktop", ToolCtx{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(o.Result, "\n"+lib.Label+"/plans/no.txt: [") || o.Summary != "1 path labeled" {
		t.Errorf("%q, summary %q", o.Result, o.Summary)
	}
}
