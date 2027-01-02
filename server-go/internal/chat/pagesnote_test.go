package chat

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// read_kb_file says which pages of a scanned document were not read,
// from the first line of its entry in the library's extraction cache; a
// document read whole, and a file whose own text looks like the record,
// have no such line; a library the Studio only reads has no cache to say
// it from.
func TestReadKBFileSaysThePagesNotRead(t *testing.T) {
	m, _, _, _ := newTestModule(t, nil)
	roots := kb.RootsFrom(m.A.Cfg)
	stamp := "<!-- studio source 10 1700000000000000000 1700000000000000000 " + strings.Repeat("a", 64) + " -->"
	put := func(name, entry string) {
		os.MkdirAll(roots.KBRoot, 0o755)
		os.WriteFile(filepath.Join(roots.KBRoot, name), []byte("%PDF-1.4\n"), 0o644)
		p := roots.ExtractPath(name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(entry), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("long.pdf", stamp+" <!-- studio pages 180, not read: 31-180 (page limit) -->\nSCANNED-TEXT\n")
	put("short.pdf", stamp+"\nSHORT-TEXT\n<!-- studio pages 9, not read: 2-9 (page limit) -->\n")
	r := httptest.NewRequest("POST", "/", nil)
	read := func(path string) string {
		t.Helper()
		o, handled := m.executeInGo(r, "read_kb_file", callJSON(map[string]any{"path": path}), ToolCtx{})
		if !handled || o == nil || o.Failed {
			t.Fatalf("%s: %+v", path, o)
		}
		return o.Result
	}
	got := read("long.pdf")
	if !strings.Contains(got, "SCANNED-TEXT") || !strings.Contains(got, "[Pages 31 to 180 of 180 were not read: the Studio reads at most 30 scanned pages of a file when it builds a library. Say so when the answer may be on those pages.]") {
		t.Errorf("long.pdf:\n%s", got)
	}
	if got := read("short.pdf"); !strings.Contains(got, "SHORT-TEXT") || strings.Contains(got, "were not read") {
		t.Errorf("short.pdf, read whole, with a line of its own like the record:\n%s", got)
	}
	if c := m.pagesCache(libraries.Library{ID: "elsewhere", IndexRoot: t.TempDir()}); c != "" {
		t.Errorf("a library only read has a cache to say pages from: %q", c)
	}
}
