package search

import (
	"fmt"
	"strings"
	"testing"
)

// valveLate is a long file whose words searched are all in its last
// paragraphs, past what its chunks cover: twelve of a belt (none of the
// words), then four of a valve; its header holds one of them.
var valveLate = func() string {
	var ps []string
	for n := 1; n <= 12; n++ {
		ps = append(ps, fmt.Sprintf("B-%d. The conveyor belt was walked at the drive pulley during the first round. "+
			"The fitter wrote \"tracking %d mm off, steady\" on the card, and the day crew said the sound was the same as on Monday. "+
			"Load was normal, the belt speed held at %d metres a second along the gallery, and nothing on the walkway needed work. "+
			"Note %d of the belt file: no action, look again on the next round.", n, n+2, n%4+2, n))
	}
	for n := 13; n <= 16; n++ {
		ps = append(ps, fmt.Sprintf("B-%d. Packing leak at the valve stem was found late, on the second walk, by Ines Varga from the yard side of the plant. "+
			"She wrote \"drip rate %d drops a minute, rising\" on the card, and asked, \"is the gland nut loose, or is it the rings?\" "+
			"Leak at the stem grew with the line pressure; the bonnet was warm, and the stem showed a scratch. "+
			"Late note %d: the packing leak at the valve stem must be fixed before the restart.", n, 2*n, n))
	}
	return "# Belt and valve log\n\n" + strings.Join(ps, "\n\n") + "\n"
}()

// stationsText is a short file of twelve places alike, each with the
// words searched.
var stationsText = func() string {
	var ps []string
	for n := 1; n <= 12; n++ {
		ps = append(ps, fmt.Sprintf("Station %d: the pump seal was checked after the run, and the seal held at %d bar.", n, n+3))
	}
	return strings.Join(ps, "\n\n") + "\n"
}()

// choiceFiles: the long file with the meaning of its first four chunks
// (the second nearest), and the file of places alike.
var choiceFiles = map[string]passageFile{
	"logs/valve-late.md": {valveLate, []float64{30, 10, 20, 40}},
	"logs/stations.md":   {stationsText, []float64{15}},
}

// atSentence is whether p starts a sentence of the flat text: at its
// start or after a sentence's end.
func atSentence(flat, p string) bool {
	at := strings.Index(flat, p)
	before := strings.TrimRight(flat[:max(at, 0)], " ")
	return at == 0 || at > 0 && strings.ContainsAny(before[len(before)-1:], ".?!\"")
}

// A long file whose words searched are only past its chunks gives the
// places that hold them, not chunks that hold none: its nearest chunk,
// then those places, each begun at its sentence; searched by words alone,
// those places and not its header, which holds one word of four. One
// passage is the search as before. Here and over ssh.
func TestALongFilesLaterPlacesWithTheWordsAreGiven(t *testing.T) {
	e, _ := passagesEngineOf(t, choiceFiles)
	flat := strings.Join(strings.Fields(valveLate), " ")
	late := strings.Index(flat, "B-13.")
	chunks := chunksOf(choiceFiles["logs/valve-late.md"])
	nearest := strings.Join(strings.Fields(chunks[1]), " ")
	if coveredTo(choiceFiles["logs/valve-late.md"]) >= late {
		t.Fatalf("the chunks reach the late paragraphs")
	}
	const q = "packing leak at the valve stem"
	for _, lib := range []string{"here", "u-lab"} {
		t.Run(lib, func(t *testing.T) {
			passageSearch(t, e, lib, q, 0)
			for _, h := range passageSearch(t, e, lib, q, 1).hits {
				if h.Passages != nil {
					t.Errorf("one passage gives passages: %+v", h)
				}
			}
			for _, words := range []bool{false, true} {
				was := e.Embed
				if words {
					e.Embed = nil
				}
				for _, n := range []int{2, 3, 5} {
					var h *ScopedHit
					for _, x := range passageSearch(t, e, lib, q, n).hits {
						if x.Path == "logs/valve-late.md" {
							h = &x
						}
					}
					if h == nil || len(h.Passages) != n {
						t.Errorf("words %v, %d passages: %+v", words, n, h)
						continue
					}
					isQuote(t, h.Path, valveLate, h.Passages)
					rest := h.Passages
					if !words {
						if !strings.Contains(nearest, h.Passages[0]) {
							t.Errorf("%d passages: the first is not of the nearest chunk: %q", n, h.Passages[0])
						}
						rest = rest[1:]
					}
					for _, p := range rest {
						if strings.Index(flat, p) < late || !strings.Contains(p, "stem") || !atSentence(flat, p) {
							t.Errorf("words %v, %d passages: not a late place begun at its sentence: %q", words, n, p)
						}
					}
					if h.PassagesAll {
						t.Errorf("words %v, %d passages: said to have no more", words, n)
					}
				}
				e.Embed = was
			}
		})
	}
}

// A search whose words are nowhere in the file gives its chunks by
// meaning, nearest first, as before.
func TestASearchWhoseWordsAreNotInTheFileGivesItsChunks(t *testing.T) {
	e, _ := passagesEngineOf(t, choiceFiles)
	chunks := chunksOf(choiceFiles["logs/valve-late.md"])
	for _, lib := range []string{"here", "u-lab"} {
		t.Run(lib, func(t *testing.T) {
			passageSearch(t, e, lib, "gasket seepage near the spindle", 0)
			var h *ScopedHit
			for _, x := range passageSearch(t, e, lib, "gasket seepage near the spindle", 5).hits {
				if x.Path == "logs/valve-late.md" {
					h = &x
				}
			}
			if h == nil || len(h.Passages) != 4 {
				t.Fatalf("%+v", h)
			}
			isQuote(t, h.Path, valveLate, h.Passages)
			for i, c := range []int{1, 2, 0, 3} {
				if !strings.Contains(strings.Join(strings.Fields(chunks[c]), " "), h.Passages[i]) {
					t.Errorf("passage %d is not of chunk %d: %q", i+1, c+1, h.Passages[i])
				}
			}
		})
	}
}

// A file of many places alike gives as many as asked and is not said to
// have no more while more are left; given all, it has no more. Searched
// by words alone, here and over ssh.
func TestManyPlacesAlikeAreGivenOrNotSaidToBeAll(t *testing.T) {
	e, _ := passagesEngineOf(t, choiceFiles)
	e.Embed = nil
	for _, lib := range []string{"here", "u-lab"} {
		t.Run(lib, func(t *testing.T) {
			passageSearch(t, e, lib, "pump seal", 0)
			for _, c := range []struct {
				n, got int
				all    bool
			}{{10, 10, false}, {20, 12, true}} {
				var h *ScopedHit
				for _, x := range passageSearch(t, e, lib, "pump seal", c.n).hits {
					if x.Path == "logs/stations.md" {
						h = &x
					}
				}
				if h == nil {
					t.Fatalf("no stations")
				}
				isQuote(t, h.Path, stationsText, h.Passages)
				if len(h.Passages) != c.got || h.PassagesAll != c.all {
					t.Errorf("%d asked: %d given, all %v: %q", c.n, len(h.Passages), h.PassagesAll, h.Passages)
				}
			}
		})
	}
}
