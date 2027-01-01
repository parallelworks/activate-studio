package libapi

import (
	"net/url"
	"path/filepath"
	"slices"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// The Search page's answer carries the lines search_kb's has besides its
// hits: here, that an excluded number left files out.
func TestASearchSaysWhatItLeftOutByANumber(t *testing.T) {
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	put(t, filepath.Join(f.kb, "seal-rating.md"), "the lip seal is rated -40 C\n")
	put(t, filepath.Join(f.kb, "seal-bench.md"), "the seal is rated at 12 bar\n")
	if code, b := f.call("POST", "/api/index/build", map[string]any{}); code != 200 {
		t.Fatalf("index: %d %v", code, b)
	}
	eventually(t, "the build", func() bool { return !f.s.ix().Indexing() && len(f.hits("rated", "kb")) == 2 })
	notes := func(q string) []string {
		_, b := f.call("GET", "/api/search?q="+url.QueryEscape(q)+"&library=kb", nil)
		var out []string
		ns, _ := b["notes"].([]any)
		for _, n := range ns {
			out = append(out, n.(string))
		}
		return out
	}
	line := `Files holding "40" were left out, as -40 leaves a word out. To search for it, write "-40" in quotes.`
	if got := notes("seal rated -40"); !slices.Equal(got, []string{line}) {
		t.Errorf("seal rated -40: %q", got)
	}
	for _, q := range []string{`seal rated "-40"`, "seal rated", "seal -bench"} {
		if got := notes(q); len(got) != 0 {
			t.Errorf("%s: %q", q, got)
		}
	}
	if got := f.hitsOf("seal rated -40", "kb"); !slices.Equal(got, []string{"kb:seal-bench.md"}) {
		t.Errorf("hits: %v", got)
	}
}
