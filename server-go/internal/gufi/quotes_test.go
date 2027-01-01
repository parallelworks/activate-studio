package gufi

import (
	"fmt"
	"math/rand/v2"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// chunkRow is a passages row of a chunk at place pos (from 1) of text.
func chunkRow(text string, pos, end int, d float64) WalkRow {
	b, from := 0, pos-1
	if pos > 1 {
		b, from = 1, pos-2
	}
	return WalkRow{Kind: KindPassage, R: d, Snippet: fmt.Sprintf("m||%d|%d|%s", pos, b, text[from:end])}
}

// stretchRow is a passages row of all of text, each term marked.
func stretchRow(text, term string) WalkRow {
	return WalkRow{Kind: KindPassage, R: 1000, Snippet: "s||1|" + strings.ReplaceAll(text, term, "\x02"+term+"\x03")}
}

func infoRow(length, whole, found, sent int, cut bool, cover int) WalkRow {
	c := 0
	if cut {
		c = 1
	}
	return WalkRow{Kind: KindPassage, Snippet: fmt.Sprintf("i||%d|%d|%d|%d|%d|%d", length, whole, found, sent, c, cover)}
}

// Two neighbouring chunks are two passages: the second loses what it
// shares with the first, and is kept.
func TestNeighbouringChunksAreTwoQuotes(t *testing.T) {
	seam := "The seam sentence holds the fox word, right in the overlap of the two chunks."
	text := "Alpha comes first in this note, before anything else is said. " + seam + " Omega comes last, where the river bends past the old mill and the road."
	at := strings.Index(text, seam)
	rows := []WalkRow{
		chunkRow(text, 1, at+len(seam), 0.1),
		chunkRow(text, at+10, len(text), 0.2),
		infoRow(len(text), 1, 0, 11, false, len(text)),
	}
	q := Quotes(rows, []string{"fox"}, 5, true)
	want := []string{"Alpha comes first in this note, before anything else is said. " + seam, "Omega comes last, where the river bends past the old mill and the road."}
	if !reflect.DeepEqual(q.Passages, want) || !q.All || q.MeaningPart || q.TextPart {
		t.Errorf("%+v\nwant %q", q, want)
	}
}

// Two places with the same words are one quote; the file still has no
// more distinct ones.
func TestTheSameWordsAtTwoPlacesAreOneQuote(t *testing.T) {
	p := "The fox ran far away from the barn today, and nobody saw where it went after that."
	text := p + "\n\nThe fox ran far away from the barn today, and nobody saw where it went after that.\n"
	rows := []WalkRow{stretchRow(strings.ReplaceAll(text, "\n", " "), "fox"), infoRow(len(text), -1, 1, 11, false, -1)}
	q := Quotes(rows, []string{"fox"}, 5, false)
	if !reflect.DeepEqual(q.Passages, []string{p}) || !q.All {
		t.Errorf("%+v", q)
	}
}

// What the walk knew of a file's text: a file with more places than were
// sent, one the index holds the first part of, and one with the meaning
// of only its first part, are none of them one with no more.
func TestQuotesSayWhatWasLookedAt(t *testing.T) {
	text := "A heron stood in the reeds by the lake all morning, waiting for the fish to rise."
	for _, c := range []struct {
		name                string
		info                WalkRow
		all, part, meanPart bool
	}{
		{"all", infoRow(len(text), 1, 1, 11, false, len(text)), true, false, false},
		{"more places", infoRow(len(text), 1, 12, 11, false, len(text)), false, false, false},
		{"first part of the text", infoRow(TextCap, 1, 1, 11, true, len(text)), false, true, false},
		{"first part of the meaning", infoRow(len(text), 0, 1, 11, false, 40), true, false, true},
	} {
		q := Quotes([]WalkRow{chunkRow(text, 1, len(text), 0.1), c.info}, []string{"heron"}, 5, true)
		if q.All != c.all || q.TextPart != c.part || q.MeaningPart != c.meanPart || !reflect.DeepEqual(q.Passages, []string{text}) {
			t.Errorf("%s: %+v", c.name, q)
		}
	}
	// No facts of the text: not one with no more.
	if q := Quotes([]WalkRow{chunkRow(text, 1, len(text), 0.1)}, []string{"heron"}, 5, true); q.All {
		t.Errorf("no facts: %+v", q)
	}
}

// A snippet as a quote has no brackets or "…", and no word cut.
func TestQuoteOfSnippet(t *testing.T) {
	if got := QuoteOfSnippet(" … [Seal] [leakage] at the [pump] [shaft] … "); got != "Seal leakage at the pump shaft" {
		t.Errorf("%q", got)
	}
	cut := strings.Repeat("abcd ", 39) + "abcde"
	if got := QuoteOfSnippet(cut); got != strings.TrimSpace(strings.Repeat("abcd ", 39)) {
		t.Errorf("%q", got)
	}
}

// A stretch is cut round its first match: a later match whose sentence
// its cut end goes through gives no quote, as the piece would end within
// the sentence.
func TestAStretchGivesNoPieceOfASentenceAtItsCutEnd(t *testing.T) {
	text := "Visit 1. A lynx was seen at the pond, after the thaw, and the warden wrote it in the log. " +
		strings.Repeat("The path to the hide was cleared at dawn by the field team. ", 3) +
		"Visit 2. The tracks near the lynx den were fresh again, as the warden said in the evening report."
	cut := strings.Index(text, "den were")
	rows := []WalkRow{stretchRow(text[:cut], "lynx"), infoRow(len(text), -1, 1, 3, false, -1)}
	q := Quotes(rows, []string{"lynx"}, 5, false)
	for _, p := range q.Passages {
		if !strings.Contains(text, p) || strings.Contains(p, "near the lynx") {
			t.Errorf("passage %q", p)
		}
	}
	if len(q.Passages) != 1 || !strings.HasPrefix(q.Passages[0], "A lynx was seen") {
		t.Errorf("passages %q", q.Passages)
	}
}

// walkRows is what a walk sends of text, as quotesql.go has it: the
// chunks at [from, to) with their distances, the parts of stretchChars
// that hold a word of terms but the very common ones (each word marked,
// as a words search does), the passages+1 that hold
// the most of them with their margins, and the facts, the meaning covered
// to cover (-1: no chunks).
func walkRows(text string, terms []string, chunks [][3]float64, passages, cover int) []WalkRow {
	var rows []WalkRow
	for _, c := range chunks {
		rows = append(rows, chunkRow(text, int(c[0])+1, int(c[1]), c[2]))
	}
	flat := []rune(strings.NewReplacer("\n", " ", "\r", " ").Replace(text))
	var marked []rune
	for i := 0; i < len(flat); i++ {
		if (i == 0 || !wordRune(flat[i-1])) && wordRune(flat[i]) {
			j := i
			for j < len(flat) && wordRune(flat[j]) {
				j++
			}
			for _, t := range countTerms(terms) {
				if strings.ToLower(string(flat[i:j])) == t {
					marked = append(marked, '\x02')
					break
				}
			}
		}
		marked = append(marked, flat[i])
	}
	type part struct{ i, score int }
	var parts []part
	for i := 0; i*stretchChars < len(marked); i++ {
		lo := strings.ToLower(string(marked[i*stretchChars : min(len(marked), (i+1)*stretchChars)]))
		if !strings.ContainsRune(lo, '\x02') {
			continue
		}
		n := 0
		for _, t := range countTerms(terms) {
			if strings.Contains(lo, "\x02"+t) || strings.Contains(lo, " "+t) {
				n++
			}
		}
		parts = append(parts, part{i, n})
	}
	found := len(parts)
	sort.SliceStable(parts, func(a, b int) bool { return parts[a].score > parts[b].score })
	for _, p := range parts[:min(len(parts), stretchesFor(passages))] {
		s0 := max(0, p.i*stretchChars-stretchMargin)
		pos := 1 + len(strings.ReplaceAll(string(marked[:s0]), "\x02", ""))
		rows = append(rows, WalkRow{Kind: KindPassage, R: 1000, Snippet: fmt.Sprintf("s||%d|%s", pos, string(marked[s0:min(len(marked), (p.i+1)*stretchChars+stretchMargin)]))})
	}
	whole := -1
	if cover >= 0 {
		whole = 0
		if cover >= len([]rune(text)) {
			whole = 1
		}
	}
	return append(rows, infoRow(len([]rune(text)), whole, found, stretchesFor(passages), false, cover))
}

// lateText is a long file whose words searched are all in its last
// paragraphs: its first twelve are of a belt, its header and its last
// four of a valve.
func lateText() string {
	var ps []string
	for n := 1; n <= 12; n++ {
		ps = append(ps, fmt.Sprintf("B-%d. The conveyor belt was walked at the drive pulley during the first round. The fitter wrote \"tracking %d mm off, steady\" on the card, and the day crew said the sound was the same as on Monday. "+
			"Load was normal, and nothing on the walkway needed work. Note %d of the belt file: no action, look again on the next round.", n, n+2, n))
	}
	for n := 13; n <= 16; n++ {
		ps = append(ps, fmt.Sprintf("B-%d. Packing leak at the valve stem was found late, on the second walk, from the yard side of the plant. She wrote \"drip rate %d drops a minute, rising\" on the card. "+
			"Late note %d: the packing leak at the valve stem must be fixed before the restart.", n, 2*n, n))
	}
	return "# Belt and valve log\n\n" + strings.Join(ps, "\n\n") + "\n"
}

// A place that holds the words searched is not kept out by chunks that
// hold none of them, not even the nearest: the places with the most of
// the words come first, in the order of the text, then the header with
// one word of four, then one chunk at most.
func TestALatePlaceWithTheWordsComesBeforeChunksWithout(t *testing.T) {
	text := lateText()
	terms := QuoteTerms("packing leak at the valve stem")
	late := strings.Index(text, "B-13.")
	// Four chunks of the first part, the second nearest.
	var chunks [][3]float64
	for i, d := range []float64{0.3, 0.1, 0.2, 0.4} {
		chunks = append(chunks, [3]float64{float64(i * 880), float64(min(i*880+1000, late-200)), d})
	}
	for _, n := range []int{2, 3, 4} {
		q := Quotes(walkRows(text, terms, chunks, n, late-200), terms, n, true)
		if len(q.Passages) != n || q.All {
			t.Errorf("%d: %+v", n, q)
			continue
		}
		for _, p := range q.Passages {
			if strings.Index(text, p) < late || !strings.Contains(p, "valve stem") {
				t.Errorf("%d: a passage not of the late paragraphs: %q", n, p)
			}
		}
	}
	q := Quotes(walkRows(text, terms, chunks, 10, late-200), terms, 10, true)
	if len(q.Passages) != 6 || !strings.HasPrefix(q.Passages[4], "# Belt and valve log") || strings.Contains(q.Passages[5], "valve") || q.All {
		t.Errorf("ten asked: %+v", q)
	}
	// Words alone: the four late paragraphs, each begun at its sentence,
	// then the header; none is left.
	q = Quotes(walkRows(text, terms, nil, 10, -1), terms, 10, true)
	if len(q.Passages) != 5 || !strings.HasPrefix(q.Passages[4], "# Belt and valve log") || !q.All {
		t.Errorf("words alone: %+v", q)
	}
	for _, p := range q.Passages[:4] {
		if !strings.Contains(p, "valve stem") || !strings.HasPrefix(p, "Packing") {
			t.Errorf("words alone, a passage not begun at its sentence: %q", p)
		}
	}
}

// Where no place holds half of four words searched, the nearest chunk
// leads; a place that holds one of them comes before the chunks that
// hold none, and of those one more is given.
func TestAPlaceWithOneWordOfFourComesBeforeChunksWithNone(t *testing.T) {
	text := lateText()
	terms := QuoteTerms("packing leak at the valve stem")
	late := strings.Index(text, "B-13.")
	text = text[:late] + "The valve room was locked for the night.\n"
	var chunks [][3]float64
	for i := range 4 {
		chunks = append(chunks, [3]float64{float64(i * 880), float64(i*880 + 1000), 0.1 * float64(i+1)})
	}
	q := Quotes(walkRows(text, terms, chunks, 5, 3640), terms, 5, true)
	flat := strings.Join(strings.Fields(strings.ReplaceAll(text, "\n", " ")), " ")
	if len(q.Passages) != 3 || q.Passages[1] != "The valve room was locked for the night." || q.All {
		t.Fatalf("%+v", q)
	}
	for i, at := range []int{0, 2} {
		if p := q.Passages[at]; strings.Index(flat, p) < 0 || strings.Index(flat, p) >= i*880+1000 {
			t.Errorf("passage %d is not of chunk %d: %q", at+1, i+1, p)
		}
	}
}

// A heading taken with the sentence after it, which a chunk taken before
// holds, is what is left of it: two words of four. Places with all four
// come first, though they read alike but for a part and a number.
func TestAHeadingCutOffItsSentenceWaitsItsTurn(t *testing.T) {
	var ps []string
	for n := 1; n <= 12; n++ {
		ps = append(ps, fmt.Sprintf("SR-B-P%d. Seal leakage at the pump shaft was checked on part %d, again, after the run. The fitter wrote \"drip rate %d drops a minute, steady\" in the log. "+
			"Leakage at the shaft rose with the suction pressure and fell when the flush was cleaned. Note %d: the seal leakage was within the limit, but within is not fine.", n, n, 3*n, n))
	}
	text := "# Seal leakage report\n\n" + strings.Join(ps, "\n\n") + "\n"
	terms := QuoteTerms("seal leakage at the pump shaft")
	var chunks [][3]float64
	for i, d := range []float64{0.1, 0.3, 0.2, 0.4} {
		chunks = append(chunks, [3]float64{float64(i * 880), float64(i*880 + 1000), d})
	}
	q := Quotes(walkRows(text, terms, chunks, 5, 3640), terms, 5, true)
	if len(q.Passages) != 5 {
		t.Fatalf("%+v", q)
	}
	for i, p := range q.Passages {
		if strings.HasPrefix(p, "#") || !strings.Contains(p, "Seal leakage at the pump shaft") {
			t.Errorf("passage %d: %q", i+1, p)
		}
	}
}

// A file of many places alike, each with the words searched: as many as
// asked, and not said to have no more where more are left; where all
// were given, it has no more.
func TestManyPlacesAlikeAreNotSaidToBeAll(t *testing.T) {
	var ps []string
	for n := 1; n <= 12; n++ {
		ps = append(ps, fmt.Sprintf("Station %d: the pump seal was checked after the run, and the seal held at %d bar.", n, n+3))
	}
	text := strings.Join(ps, "\n\n") + "\n"
	terms := QuoteTerms("pump seal")
	for _, c := range []struct {
		n, got int
		all    bool
	}{{5, 5, false}, {20, 12, true}} {
		q := Quotes(walkRows(text, terms, nil, c.n, -1), terms, c.n, true)
		if len(q.Passages) != c.got || q.All != c.all {
			t.Errorf("%d asked: %d given, all %v: %q", c.n, len(q.Passages), q.All, q.Passages)
		}
	}
}

// A match in a stretch's margin is quoted from the stretch whose own part
// holds it, whole, not cut short at the margin's end.
func TestAMatchInAMarginIsQuotedFromItsOwnStretch(t *testing.T) {
	filler := strings.Repeat("The tower fan ran at its usual speed all day long. ", 40)
	// A match in each of the first two parts; the second's is in the
	// first stretch's margin, near its end, which cuts the sentence after
	// it.
	at := stretchChars + stretchMargin - 100
	text := "The seal was fine. " + filler[:at-19] + "The pump seal was checked at noon. " + strings.Repeat("Afterwards the crew wrote a long line in the log, ", 4) + "and went home.\n"
	terms := QuoteTerms("pump seal")
	rows := walkRows(text, terms, nil, 5, -1)
	q := Quotes(rows, terms, 5, true)
	if len(q.Passages) != 2 || !strings.HasPrefix(q.Passages[0], "The pump seal was checked at noon. Afterwards") || !strings.HasPrefix(q.Passages[1], "The seal was fine.") {
		t.Errorf("%q", q.Passages)
	}
}

// Every passage is the file's own words: in its text as they stand
// (spaces aside), from a whole word to a whole word, none twice, at most
// quoteMost characters, over random texts with accents, quotes, brackets
// and Japanese, chunks and stretches as a walk sends them. QUOTES_RANDOM
// sets how many texts.
func TestQuotesAreTheTextsOwnWords(t *testing.T) {
	count := 1500
	if n, err := strconv.Atoi(os.Getenv("QUOTES_RANDOM")); err == nil {
		count = n
	}
	rng := rand.New(rand.NewPCG(7, 11))
	vocab := strings.Fields("seal leakage pump shaft the at of a Zoë Müller café naïve “quoted” (bracket) [note] valve stem rate drops minute 12.5 l/s 4,2 x—y it's o'clock 東京 漏れ ポンプ e.g. Mr. Dr. … --")
	ends := []string{". ", "? ", "! ", ".\" ", "\n\n", ", ", " ", " ", " ", " ", "; "}
	quotes := 0
	for k := 0; k < count; k++ {
		var b strings.Builder
		for b.Len() < 50+rng.IntN(7000) {
			b.WriteString(vocab[rng.IntN(len(vocab))])
			b.WriteString(ends[rng.IntN(len(ends))])
		}
		text := b.String()
		rs := []rune(text)
		var q string
		for i := 0; i < 1+rng.IntN(5); i++ {
			q += vocab[rng.IntN(len(vocab))] + " "
		}
		terms := QuoteTerms(q)
		n := []int{2, 3, 5}[rng.IntN(3)]
		var rows []WalkRow
		cover := -1
		if rng.IntN(3) > 0 {
			for c := 0; c < 1+rng.IntN(2*n) && c*880 < len(rs); c++ {
				from, to := c*880, min(len(rs), c*880+1000)
				pos, x := from+1, string(rs[from:to])
				b := 0
				if from > 0 {
					b, x = 1, string(rs[from-1:to])
				}
				rows = append(rows, WalkRow{Kind: KindPassage, R: rng.Float64(), Snippet: fmt.Sprintf("m||%d|%d|%s", pos, b, strings.NewReplacer("\n", " ").Replace(x))})
				cover = to
			}
		}
		for _, r := range walkRows(text, terms, nil, n, cover) {
			rows = append(rows, r)
		}
		got := Quotes(rows, terms, n, rng.IntN(2) == 0)
		flat := strings.Join(strings.Fields(text), " ")
		fr := []rune(flat)
		seen := map[string]bool{}
		for _, p := range got.Passages {
			at := strings.Index(flat, p)
			if at < 0 {
				t.Fatalf("text %d: a passage not in its text: %q\n%q", k, p, text)
			}
			a := len([]rune(flat[:at]))
			z := a + len([]rune(p))
			if a > 0 && wordRune(fr[a-1]) && wordRune(fr[a]) || z < len(fr) && wordRune(fr[z-1]) && wordRune(fr[z]) {
				t.Fatalf("text %d: a passage cuts a word: %q", k, p)
			}
			if len([]rune(p)) > quoteMost || seen[strings.ToLower(p)] {
				t.Fatalf("text %d: a passage too long or twice: %q", k, p)
			}
			seen[strings.ToLower(p)] = true
			quotes++
		}
	}
	t.Logf("%d quotes of %d texts", quotes, count)
}

// A chunk's quote is not its file's heading where the heading holds
// fewer than half the words searched: the chunk's first sentence after
// it.
func TestAHeadingWithOneWordIsNotAChunksQuote(t *testing.T) {
	text := lateText()
	terms := QuoteTerms("packing leak at the valve stem")
	q := Quotes([]WalkRow{chunkRow(text, 1, 1000, 0.1), infoRow(len(text), 0, 0, 3, false, 1000)}, terms, 2, true)
	if len(q.Passages) != 1 || !strings.HasPrefix(q.Passages[0], "B-1. The conveyor belt") {
		t.Errorf("%q", q.Passages)
	}
}

// A word the search excludes is not a word to have: a place that holds
// it is not weighed up by it, nor a quote chosen round it.
func TestAWordTheSearchExcludesIsNotWeighed(t *testing.T) {
	for q, want := range map[string]string{
		"leak -pump":               "leak",
		"seal leak NOT pump":       "seal leak",
		`gland leak -"pump shaft"`: "gland leak",
		"pump leak -pump":          "pump leak",
		"leak-proof seal":          "leak proof seal",
		"pump OR leak -pump":       "pump leak",
	} {
		if got := strings.Join(StretchTerms(q), " "); got != want {
			t.Errorf("%q weighs %q, want %q", q, got, want)
		}
	}
}
