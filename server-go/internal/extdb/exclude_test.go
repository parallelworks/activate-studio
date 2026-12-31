package extdb

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// excludedFiles is the kiln folder with files that hold "kiln" and not
// "squeal": a short note on the kiln shed, a long log that holds "kiln"
// in its second paragraph alone, a note whose name holds "squeal", a file
// with no text (its name alone is in the index), and a note on the
// furnace near by meaning, with none of the words. In the six long logs
// "squeal" stands by "kiln"; in the log that holds the words spread
// out, "kiln" is in its first chunk of GUFI's tables and "squeal" in
// its third; the short kiln note, nearest by meaning, holds it too.
func excludedFiles() []kilnFile {
	shed := "The kiln shed was locked at dusk and the key hung by the door."
	list := "Kiln tasks for the week: sweep the floor and stack the shelves."
	furnace := "Furnace lining: the hot face bricks of the furnace crack when it is fired too fast; let it cool slowly."
	var quiet []string
	for n := 1; n <= 20; n++ {
		p := kilnParagraph("quiet", n)
		if n == 2 {
			p = "A kiln brick lay by the gate. " + p
		}
		quiet = append(quiet, p)
	}
	q := "# Field log quiet\n\n" + strings.Join(quiet, "\n\n") + "\n"
	var qp []string
	for s := 0; s < 4; s++ {
		qp = append(qp, q[s*880:s*880+1000])
	}
	return append(kilnFiles(),
		kilnFile{"kiln-shed.md", shed, []string{shed}, 40},
		kilnFile{"long-quiet.md", q, qp, 80},
		kilnFile{"squeal-list.md", list, []string{list}, 45},
		kilnFile{"kiln-tally.bin", "", nil, 0},
		kilnFile{"furnace-note.md", furnace, []string{furnace}, 36})
}

// An excluded word leaves out every file that holds it, whatever found
// it. Before, in GUFI's tables, the words left out only the chunks that
// held both words, so the log with "squeal" two chunks after "kiln" came
// back by its first; in both formats the kiln note came back by meaning,
// and the list whose name holds "squeal" by its words. Now none of them
// is listed, and the files with "kiln" and not "squeal" lead. The file
// with no text is listed by its name, as it was: its words are not known.
// -word, NOT word, a phrase and a search of two words with one excluded;
// in both formats, here and over ssh, with one passage and with five.
func TestAnExcludedWordLeavesOutEveryFileHoldingIt(t *testing.T) {
	bin := convertBin(t)
	together := []string{"long-amber.md", "long-basil.md", "long-cedar.md", "long-delta.md", "long-ember.md", "long-flint.md", "kiln-note.md"}
	for _, c := range kilnEngines(t, bin, excludedFiles()) {
		t.Run(c.name, func(t *testing.T) {
			for _, s := range []struct {
				q          string
				out, first []string
			}{
				{"kiln -squeal", append([]string{"long-spread.md", "squeal-list.md"}, together...), []string{"kiln-shed.md", "long-quiet.md"}},
				{"kiln NOT squeal", append([]string{"long-spread.md", "squeal-list.md"}, together...), []string{"kiln-shed.md", "long-quiet.md"}},
				{`kiln -"drum roller"`, together, []string{"kiln-shed.md", "long-quiet.md", "long-spread.md", "squeal-list.md"}},
				{"kiln shed -squeal", append([]string{"long-spread.md", "squeal-list.md"}, together...), []string{"kiln-shed.md"}},
			} {
				for _, passages := range []int{1, 5} {
					got := namesOf(c.e.SearchScope(context.Background(), c.libs, s.q, 20, search.ScopeOpts{Semantic: true, Passages: passages, DeadlineMs: -1}))
					for _, n := range s.out {
						if slices.Contains(got, n) {
							t.Errorf("%q passages %d: %s holds the word left out: %v", s.q, passages, n, got)
						}
					}
					var words []string
					for _, n := range got {
						if n != "kiln-tally.bin" {
							words = append(words, n)
						}
					}
					if len(words) < len(s.first) || !sameSet(words[:len(s.first)], s.first) {
						t.Errorf("%q passages %d: %v first, want %v", s.q, passages, got, s.first)
					}
					if !strings.Contains(s.q, "shed") && !slices.Contains(got, "kiln-tally.bin") {
						t.Errorf("%q passages %d: the file with no text is not listed: %v", s.q, passages, got)
					}
				}
			}
		})
	}
}

// A folder's nearest passages by meaning are counted after the files an
// excluded word leaves out: the twelve orchard notes hold "pear" and are
// nearer than the furnace note, so before, they took the folder's ten
// places by meaning, and the furnace note, with none of the words, was
// not found. Now it is, and no orchard note is listed.
func TestAFolderWhoseNearestAreLeftOutGivesItsOthers(t *testing.T) {
	bin := convertBin(t)
	for _, c := range kilnEngines(t, bin, excludedFiles()) {
		t.Run(c.name, func(t *testing.T) {
			for _, passages := range []int{1, 5} {
				got := namesOf(c.e.SearchScope(context.Background(), c.libs, "kiln -pear", 20, search.ScopeOpts{Semantic: true, Passages: passages, DeadlineMs: -1}))
				for _, n := range got {
					if strings.HasPrefix(n, "short-") {
						t.Errorf("passages %d: %s holds the word left out: %v", passages, n, got)
					}
				}
				if !slices.Contains(got, "furnace-note.md") {
					t.Errorf("passages %d: the furnace note is not found by meaning: %v", passages, got)
				}
			}
		})
	}
}

// heard is an embedder that keeps the texts it is given.
type heard struct {
	search.Embedder
	mu    sync.Mutex
	texts []string
}

func (h *heard) Embed(ctx context.Context, texts []string) ([][]byte, error) {
	h.mu.Lock()
	h.texts = append(h.texts, texts...)
	h.mu.Unlock()
	return h.Embedder.Embed(ctx, texts)
}

// The words embedded for the search by meaning leave the excluded word
// out: "kiln -squeal" embedded whole pulled the query towards "squeal".
func TestTheWordsSearchedByMeaningLeaveTheExcludedOut(t *testing.T) {
	bin := convertBin(t)
	for _, c := range kilnEngines(t, bin, excludedFiles()) {
		t.Run(c.name, func(t *testing.T) {
			h := &heard{Embedder: c.e.Embed}
			c.e.Embed = h
			for q, want := range map[string]string{"kiln -squeal": "kiln", `kiln shed NOT "drum roller"`: "kiln shed"} {
				h.texts = nil
				c.e.SearchScope(context.Background(), c.libs, q, 10, search.ScopeOpts{Semantic: true, Passages: 2, DeadlineMs: -1})
				if len(h.texts) == 0 {
					t.Errorf("%q: nothing embedded", q)
				}
				for _, s := range h.texts {
					if s != want {
						t.Errorf("%q: embedded %q, want %q", q, s, want)
					}
				}
			}
		})
	}
}

func sameSet(a, b []string) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

// "-40" leaves out the files holding 40, which may be meant as the number;
// the line search_kb then gives says to write "-40" in quotes, and so
// written it finds them, by their words, in both formats.
func TestANumberWrittenInQuotesWithItsMinusIsFound(t *testing.T) {
	bin := convertBin(t)
	cold := "The door seal is rated -40 degrees and stays soft in the cold room."
	warm := "The door seal is rated for the warm room by the ovens."
	fs := append(kilnFiles(), kilnFile{"seal-cold.md", cold, []string{cold}, 50}, kilnFile{"seal-warm.md", warm, []string{warm}, 52})
	for _, c := range kilnEngines(t, bin, fs) {
		t.Run(c.name, func(t *testing.T) {
			for _, s := range []struct {
				q        string
				has, not []string
			}{
				{"seal rated -40", []string{"seal-warm.md"}, []string{"seal-cold.md"}},
				{`seal rated "-40"`, []string{"seal-cold.md"}, []string{"seal-warm.md"}},
				{`"-40"`, []string{"seal-cold.md"}, nil},
			} {
				got := namesOf(c.e.SearchScope(context.Background(), c.libs, s.q, 20, search.ScopeOpts{Semantic: true, DeadlineMs: -1}))
				for _, n := range s.has {
					if !slices.Contains(got, n) {
						t.Errorf("%q: %s not found: %v", s.q, n, got)
					}
				}
				if len(s.has) > 0 && (len(got) == 0 || got[0] != s.has[0]) {
					t.Errorf("%q: %v first, want %s", s.q, got, s.has[0])
				}
				for _, n := range s.not {
					if slices.Contains(got, n) {
						t.Errorf("%q: %s found: %v", s.q, n, got)
					}
				}
			}
		})
	}
}
