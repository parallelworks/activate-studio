package libapi

import (
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// hitsOf is a search's hits as library id:path, sorted.
func (f *buildFixture) hitsOf(q, lib string) []string {
	f.t.Helper()
	_, b := f.call("GET", "/api/search?q="+url.QueryEscape(q)+"&library="+lib, nil)
	var out []string
	hs, _ := b["hits"].([]any)
	for _, h := range hs {
		m := h.(map[string]any)
		out = append(out, m["library"].(map[string]any)["id"].(string)+":"+m["path"].(string))
	}
	sort.Strings(out)
	return out
}

// queryRows is a query's rows as library label:first column, sorted, and
// its nested line.
func (f *buildFixture) queryRows(body map[string]any) ([]string, string) {
	f.t.Helper()
	code, b := f.call("POST", "/api/query", body)
	if code != 200 {
		f.t.Fatalf("query %v: %d %v", body, code, b)
	}
	var out []string
	rows, _ := b["rows"].([]any)
	for _, r := range rows {
		c := r.([]any)
		if body["library"] == "all" {
			out = append(out, fmt.Sprint(c[0])+":"+fmt.Sprint(c[1]))
		} else {
			out = append(out, fmt.Sprint(c[0]))
		}
	}
	sort.Strings(out)
	nested, _ := b["nested"].(string)
	return out, nested
}

// A folder of the main library added as a library of its own: across
// all libraries, a file both hold is one hit, one row and one count,
// under the inner library; a file only the main library has found yet
// stays the main library's. Each library searched alone is as before.
func TestALibraryInsideAnotherIsSearchedOnce(t *testing.T) {
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	// The files track registers before search in the Studio; here after,
	// so search is given its labels as it would have them.
	f.s.Engine.Tags = kb.Default.Tags
	inner := filepath.Join(f.kb, "inner")
	put(t, filepath.Join(inner, "set000", "lynx.md"), "the lynx crossed the ridge\n")
	put(t, filepath.Join(inner, "set000", "ocelot-notes.md"), "nothing here\n")
	put(t, filepath.Join(f.kb, "top.md"), "a lynx at the top\n")
	if code, b := f.call("POST", "/api/index/build", map[string]any{}); code != 200 {
		t.Fatalf("index main: %d %v", code, b)
	}
	eventually(t, "the main library's build", func() bool { return !f.s.ix().Indexing() && len(f.hits("lynx", "kb")) == 2 })
	id := f.addLocal(inner, false)
	kbLabel := f.s.kbLabel()

	// Each library alone: as before.
	want(t, "main alone", f.hitsOf("lynx", "kb"), []string{"kb:inner/set000/lynx.md", "kb:top.md"})
	want(t, "inner alone", f.hitsOf("lynx", id), []string{id + ":set000/lynx.md"})

	// All libraries: full text, and names, once each, the inner library's.
	want(t, "words across all", f.hitsOf("lynx", "all"), []string{id + ":set000/lynx.md", "kb:top.md"})
	want(t, "names across all", f.hitsOf("ocelot", "all"), []string{id + ":set000/ocelot-notes.md"})

	// The last 7 days, and the largest files: one row a file.
	recent, nested := f.queryRows(map[string]any{"canned": "recent", "n": 8, "days": 7, "library": "all"})
	wantRecent := []string{id + ":set000/lynx.md", id + ":set000/ocelot-notes.md", kbLabel + ":main.md", kbLabel + ":top.md"}
	sort.Strings(wantRecent)
	want(t, "recent across all", recent, wantRecent)
	if nested != "" {
		t.Fatalf("a list of files says nothing of nesting: %q", nested)
	}
	largest, _ := f.queryRows(map[string]any{"canned": "largest", "n": 25, "library": "all"})
	if len(largest) != 4 {
		t.Fatalf("largest across all: %q", largest)
	}
	alone, _ := f.queryRows(map[string]any{"canned": "recent", "n": 8, "days": 7, "library": "kb"})
	want(t, "recent in main alone", alone, []string{"inner/set000/lynx.md", "inner/set000/ocelot-notes.md", "main.md", "top.md"})

	// Totals by type are added up from each library, and say so once.
	_, nested = f.queryRows(map[string]any{"canned": "by_extension", "n": 25, "library": "all"})
	if wantSaid := filepath.Base(inner) + " is inside " + kbLabel + ": files there are counted in both."; nested != wantSaid {
		t.Fatalf("by type across all: %q, want %q", nested, wantSaid)
	}
	if _, nested = f.queryRows(map[string]any{"canned": "by_extension", "n": 25, "library": "kb"}); nested != "" {
		t.Fatalf("by type in one library: %q", nested)
	}

	// Stats: each library's line keeps its own count; the total counts a
	// file once, and says why it is not the lines' sum.
	_, st := f.call("GET", "/api/kb/stats?library=all", nil)
	lines := map[string]float64{}
	for _, l := range st["libraries"].([]any) {
		m := l.(map[string]any)
		lines[m["id"].(string)], _ = m["files"].(float64)
	}
	if lines["kb"] != 4 || lines[id] != 2 || st["files"] != 4.0 {
		t.Fatalf("stats: total %v, lines %v", st["files"], lines)
	}
	if said, _ := st["nested"].(string); !strings.Contains(said, " is inside "+kbLabel+": its files are counted once in these totals.") {
		t.Fatalf("stats says: %q", said)
	}
	if _, one := f.call("GET", "/api/kb/stats", nil); one["nested"] != nil {
		t.Fatalf("one library's stats say nothing of nesting: %v", one["nested"])
	}

	// Labels are each library's own. A file labelled in the main library
	// alone keeps its hit there under that label's filter; once the inner
	// library has the label too, the file is the inner library's again.
	if code, b := f.call("POST", "/api/kb/tags", map[string]any{"paths": []string{"inner/set000/lynx.md"}, "add": []string{"kept"}}); code != 200 {
		t.Fatalf("label in main: %d %v", code, b)
	}
	eventually(t, "the label in main", func() bool {
		return slices.Equal(f.hitsOf("lynx", "kb&tags=kept"), []string{"kb:inner/set000/lynx.md"})
	})
	want(t, "labelled in main alone, across all", f.hitsOf("lynx", "all&tags=kept"), []string{"kb:inner/set000/lynx.md"})
	if code, b := f.call("POST", "/api/kb/tags", map[string]any{"paths": []string{"set000/lynx.md"}, "add": []string{"kept"}, "library": id}); code != 200 {
		t.Fatalf("label in inner: %d %v", code, b)
	}
	eventually(t, "the label in inner", func() bool {
		return slices.Equal(f.hitsOf("lynx", "all&tags=kept"), []string{id + ":set000/lynx.md"})
	})

	// A file the inner library has not taken yet, made in the main folder
	// and indexed there: found through the main library meanwhile.
	put(t, filepath.Join(inner, "puma.md"), "a puma passed\n")
	f.indexMain("inner")
	if got := f.hitsOf("puma", id); len(got) != 0 {
		t.Fatalf("the inner library is not behind: %q", got)
	}
	want(t, "behind, across all", f.hitsOf("puma", "all"), []string{"kb:inner/puma.md"})
	// Once the inner library has it, it is the inner library's.
	if _, err := f.s.builds.sync(id); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the inner library's sync", func() bool { return slices.Equal(f.hitsOf("puma", id), []string{id + ":puma.md"}) })
	want(t, "in step, across all", f.hitsOf("puma", "all"), []string{id + ":puma.md"})
}
