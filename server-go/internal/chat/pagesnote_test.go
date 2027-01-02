package chat

import (
	"net/http"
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
	put("long.pdf", stamp+" <!-- studio pages 180, not read: p31-180 -->\nSCANNED-TEXT\n")
	put("short.pdf", stamp+"\nSHORT-TEXT\n<!-- studio pages 9, not read: p2-9 -->\n")
	r := httptest.NewRequest("POST", "/", nil)
	read := func(path string) string {
		t.Helper()
		o, handled := m.executeInGo(r, "read_kb_file", callJSON(map[string]any{"path": path}), ToolCtx{})
		if !handled || o == nil || o.Failed {
			t.Fatalf("%s: %+v", path, o)
		}
		return o.Result
	}
	// No reader of the remaining pages here: the record's sentence alone.
	oldReader, oldMay := kb.PagesReader, kb.MayIndex
	t.Cleanup(func() { kb.PagesReader, kb.MayIndex = oldReader, oldMay })
	kb.PagesReader = nil
	got := read("long.pdf")
	if !strings.Contains(got, "SCANNED-TEXT") || !strings.Contains(got, "[Pages 31 to 180 of 180 were not read: the Studio reads at most 30 scanned pages of a file when it builds a library. Say so when the answer may be on those pages.]") {
		t.Errorf("long.pdf:\n%s", got)
	}
	// Where the Studio reads the rest here and the person may press, the
	// line says how; not otherwise (above: no reader).
	kb.PagesReader = pressStub{}
	may := true
	kb.MayIndex = func(*http.Request, kb.Library) (bool, string) { return may, "not you" }
	if got := read("long.pdf"); !strings.Contains(got, "when it builds a library. To read them, open the file's Indexed text and press Read the remaining pages. Say so") {
		t.Errorf("long.pdf, with the press:\n%s", got)
	}
	may = false
	if got := read("long.pdf"); strings.Contains(got, "To read them") {
		t.Errorf("long.pdf, to one who may not press:\n%s", got)
	}
	if got := read("short.pdf"); !strings.Contains(got, "SHORT-TEXT") || strings.Contains(got, "were not read") {
		t.Errorf("short.pdf, read whole, with a line of its own like the record:\n%s", got)
	}
	if c := m.pagesCache(libraries.Library{ID: "elsewhere", IndexRoot: t.TempDir()}); c != "" {
		t.Errorf("a library only read has a cache to say pages from: %q", c)
	}
}

// pressStub is a reader of remaining pages that reads every library here.
type pressStub struct{}

func (pressStub) Has(string) bool                       { return true }
func (pressStub) Off(string) string                     { return "" }
func (pressStub) Ask(string, string, kb.PagesAsk) error { return nil }
func (pressStub) Stop(string, string) bool              { return true }
func (pressStub) State(string, string) kb.PagesState    { return kb.PagesState{} }
func (pressStub) NotedIn(string, string) int            { return 0 }
