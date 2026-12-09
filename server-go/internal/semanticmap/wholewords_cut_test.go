package semanticmap

import (
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
)

// cutText is a text whose 681st character begins a word that appears
// nowhere else, after a 680-character run that ends at a word boundary:
// the window's first cut falls right where "crosslinkers" begins.
func cutText() string {
	text := strings.Repeat("reef ", 136) + "crosslinkers "
	for len([]rune(text)) < 2600 {
		text += "sonar plankton estuary current coral kelp ocean tide salinity anemometer turbine nacelle gearbox rotor blade sourdough starter flour oven proofing gluten "
	}
	return text
}

func wordsOf(text string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(text) {
		m[w] = true
	}
	return m
}

// TestPassagesCutAtTheStoredWindowKeepTheWordAtTheCut: under the cut the
// pass writes now (passages of embed.PassageChars characters stepping by
// the model's window, w800.680), a word that begins exactly where a
// passage begins is whole. The old cut assumed 880 steps of the 1000
// characters, so the word was taken for the tail of a split one and
// dropped.
func TestPassagesCutAtTheStoredWindowKeepTheWordAtTheCut(t *testing.T) {
	text := cutText()
	parts := embed.ChunkStep(text, embed.OfflineWindow().Step, 12)
	if len(parts) < 3 {
		t.Fatalf("%d passages, want at least 3", len(parts))
	}
	if !strings.HasPrefix(parts[1], "crosslinkers ") {
		t.Fatalf("the second passage starts %q, want the word at the cut", parts[1][:20])
	}
	cut := embed.Window{Cap: embed.OfflineWindow().Cap, Step: embed.OfflineWindow().Step}
	got := wholeWords(parts, cut)
	// The word stands in both passages that hold it: the one that starts
	// where it does and the one before, which overlaps it. The old 880
	// cut's start test found no overlap there and took it for the tail of a
	// split word, keeping one.
	if n := strings.Count(" "+got+" ", " crosslinkers "); n != 2 {
		t.Fatalf("%d crosslinkers, want 2:\n%s", n, got)
	}
	// No pieces of words: every word the passages give back is one of the
	// text's words.
	whole := wordsOf(text)
	for _, w := range strings.Fields(got) {
		if !whole[w] {
			t.Fatalf("%q is not a word of the text", w)
		}
	}
}

// TestPassagesWithoutACutVersionUseTheLegacyWindow: a hash written before
// the cut version names no window, and its passages were cut by the old
// pass, embed.LegacyWindow (step 880); wholeWords must join them with it,
// not with the window the pass cuts with now.
func TestPassagesWithoutACutVersionUseTheLegacyWindow(t *testing.T) {
	text := cutText()
	parts := embed.ChunkStep(text, embed.LegacyWindow().Step, 12)
	if len(parts) < 3 {
		t.Fatalf("%d passages, want at least 3", len(parts))
	}
	got := wholeWords(parts, embed.Window{})
	if want := wholeWords(parts, embed.LegacyWindow()); got != want {
		t.Fatalf("zero window joined %q, want the legacy window's %q", got[:60], want[:60])
	}
	whole := wordsOf(text)
	for _, w := range strings.Fields(got) {
		if !whole[w] {
			t.Fatalf("%q is not a word of the text", w)
		}
	}
}
