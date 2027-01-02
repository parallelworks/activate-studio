package libapi

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// A library's build ends with a look over its cache, which puts its
// scanned documents read in part on its card; the support text lists them
// as it lists the files that could not be read.
func TestTheCardAndTheSupportTextCountTheDocumentsReadInPart(t *testing.T) {
	f := newBuildFixture(t)
	src := filepath.Join(f.dir, "scans")
	put(t, filepath.Join(src, "survey.pdf"), "%PDF-1.4 made up\n")
	put(t, filepath.Join(src, "notes.md"), "# Notes\nThe quokka survey.\n")
	time.Sleep(20 * time.Millisecond)
	// Its text as the Studio read it before, newer than the file.
	cache := filepath.Join(f.s.Reg.BuiltLibraryDir("scans"), "extract")
	put(t, extract.CacheFile(cache, "survey.pdf"), extract.ProvenancePrefix+"0.10.0 --> <!-- studio pages 40, not read: p31-40 -->\n\nthe harbour survey, page one\n")

	if code, b := f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": src, "label": "Scans", "id": "scans"}); code != 200 {
		t.Fatalf("build: %d %v", code, b)
	}
	f.waitReady("scans")
	var notes, b map[string]any
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		b, _ = f.waitReady("scans")["build"].(map[string]any)
		if n, ok := b["pagesNotRead"].(map[string]any); ok {
			notes = n
			break
		}
	}
	if notes == nil || notes["documents"] != float64(1) || notes["pages"] != float64(10) {
		entry, _ := os.ReadFile(extract.CacheFile(cache, "survey.pdf"))
		t.Fatalf("card: %v; build %v; entry %q", notes, b, entry)
	}
	// The card's line says how to read the rest only to one who may press,
	// where the Studio reads the library's pages here.
	said := func() string {
		b, _ := f.waitReady("scans")["build"].(map[string]any)
		n, _ := b["pagesNotRead"].(map[string]any)
		files, _ := n["files"].([]any)
		if len(files) != 1 {
			t.Fatalf("files %v", n)
		}
		return files[0].(map[string]any)["said"].(string)
	}
	oldReader, oldMay := kb.PagesReader, kb.MayIndex
	t.Cleanup(func() { kb.PagesReader, kb.MayIndex = oldReader, oldMay })
	kb.PagesReader = nil
	if s := said(); strings.Contains(s, "To read them") {
		t.Errorf("with no reader: %q", s)
	}
	kb.PagesReader = readsHere{}
	may := true
	kb.MayIndex = func(*http.Request, kb.Library) (bool, string) { return may, "" }
	if s := said(); !strings.HasSuffix(s, "when it builds a library. To read them, open the file's Indexed text and press Read the remaining pages.") {
		t.Errorf("to one who may press: %q", s)
	}
	may = false
	if s := said(); strings.Contains(s, "To read them") {
		t.Errorf("to one who may not: %q", s)
	}
	_, sup := f.text("/api/libraries/scans/support")
	for _, want := range []string{"Scanned documents read in part: 1, 10 pages not read\n", "  survey.pdf: Pages 31 to 40 of 40 were not read: the Studio reads at most 30 scanned pages of a file when it builds a library.\n"} {
		if !strings.Contains(sup, want) {
			t.Errorf("support: no %q in\n%s", want, sup)
		}
	}
}

// readsHere is a reader of remaining pages that reads every library here.
type readsHere struct{}

func (readsHere) Has(string) bool                    { return true }
func (readsHere) Off(string) string                  { return "" }
func (readsHere) Stop(string, string) bool           { return true }
func (readsHere) State(string, string) kb.PagesState { return kb.PagesState{} }
func (readsHere) NotedIn(string, string) int         { return 0 }

func (readsHere) Ask(string, string, kb.PagesAsk) error { return nil }
