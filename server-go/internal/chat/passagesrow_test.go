package chat

import (
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// A file's several passages are kept whole in the call's row, the first
// too, as the model was given them (a quote runs to 320 characters); a
// plain search's snippet is still cut at 300.
func TestPassagesRowKeepsEachPassageWhole(t *testing.T) {
	// Sentences up to n characters, ended on a whole one.
	quote := func(n int) string {
		s := strings.Repeat("The seal leaked at the shaft. ", 20)[:n]
		return s[:strings.LastIndex(s, ".")+1]
	}
	long, longer := quote(320), quote(350)
	if len(longer) <= 300 {
		t.Fatalf("the test's passage is %d characters", len(longer))
	}
	hit := search.ScopedHit{SearchHit: gufi.SearchHit{Path: "quotes/seal.md", Snippet: long, Passages: []string{long, longer}}, Library: search.HitLibrary{ID: "u-lab"}}
	row := passagesHit(hit, hit.Passages)
	if row.Snippet != long || len(row.Passages) != 1 || row.Passages[0] != longer {
		t.Errorf("passages row cut a passage: snippet %d characters, passages %q", len([]rune(row.Snippet)), row.Passages)
	}
	plain := rowHit(search.ScopedHit{SearchHit: gufi.SearchHit{Path: "quotes/seal.md", Snippet: longer}, Library: search.HitLibrary{ID: "u-lab"}}, "u-lab")
	if r := []rune(plain.Snippet); len(r) != 301 || !strings.HasSuffix(plain.Snippet, "…") {
		t.Errorf("a plain snippet is %d characters: %q", len(r), plain.Snippet)
	}
}

// A short file's one passage is its row's snippet, as the model was given
// it: the row does not show the file's heading where the passage has
// none.
func TestAFilesOnePassageIsItsRowsSnippet(t *testing.T) {
	quote := "- Margin agreed at 4.2 m. - Next test in January."
	hit := search.ScopedHit{SearchHit: gufi.SearchHit{Path: "meetings/review.md", Snippet: "# Review of the rig - Margin agreed at 4.2 m. - Next test in January.", Passages: []string{quote}}}
	if row := passagesHit(hit, hit.Passages); row.Snippet != quote || len(row.Passages) != 0 {
		t.Errorf("row %+v", row)
	}
	// No passage sent: the snippet as before.
	hit.Passages = nil
	if row := passagesHit(hit, []string{gufi.QuoteOfSnippet(hit.Snippet)}); row.Snippet != hit.Snippet {
		t.Errorf("row %+v", row)
	}
}
