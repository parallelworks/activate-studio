package gufi

import (
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// A file's passages, where several are asked for, are quotes: the file's
// own words, begun and ended on whole words, on whole sentences where one
// is near, with nothing put in by the Studio. They are chosen from what
// the walk sends of the file (quotesql.go): its chunks by meaning, nearest
// first, each shown as the sentences of it that hold the words searched
// (else its start); then the places in its stored text that hold those
// words, in the order they come in the text, those past what its chunks
// cover first. Two passages at one place, one within the other, are one;
// where they overlap, the later loses the overlap, and a place's quote
// that loses its words with it is left out. Two that read the same but
// for spaces and case are one too: the first is kept.

const (
	// quoteWant is about how long a quote is, and quoteMost the longest
	// a sentence it is grown with may make it.
	quoteWant = 200
	quoteMost = 320
	// quoteLeast is the shortest quote left of one that lost its overlap
	// with another.
	quoteLeast = 30
)

// QuoteTerms is the words of a search, lower case, that a quote is chosen
// round: its words and numbers, without the operators of a words query.
func QuoteTerms(q string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(q, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if w == "AND" || w == "OR" || w == "NOT" || w == "NEAR" {
			continue
		}
		if w = strings.ToLower(w); len([]rune(w)) >= 2 && !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out
}

// QuoteOfSnippet is a snippet as a quote: a words snippet without its
// brackets round the words matched and the "…" at its ends; a chunk's,
// cut at PassageChars characters, without the word its cut falls in.
func QuoteOfSnippet(s string) string {
	cut := len([]rune(s)) == PassageChars
	s = strings.NewReplacer("[", "", "]", "").Replace(s)
	s = strings.Join(strings.Fields(s), " ")
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(s, "…"), "…"))
	if t := []rune(s); cut && len(t) > 0 && wordRune(t[len(t)-1]) {
		if i := strings.LastIndexByte(s, ' '); i > 0 {
			s = s[:i]
		}
	}
	return s
}

// quoteRow is one passages row of a file, as quotesql.go describes it.
type quoteRow struct {
	kind  byte
	space string
	pos   int
	text  []rune
	r     float64
	// chunk rows: the text starts with the character before the chunk;
	// cutHead, its place is not known and it may start within a word.
	before, cutHead bool
	// info rows.
	length, whole, found, sent, cover int
	cut                               bool
}

func parseQuoteRow(w WalkRow) (quoteRow, bool) {
	x := w.Snippet
	if len(x) < 2 || x[1] != '|' {
		return quoteRow{}, false
	}
	switch x[0] {
	case 'm':
		f := strings.SplitN(x, "|", 5)
		if len(f) < 5 {
			return quoteRow{}, false
		}
		pos, _ := strconv.Atoi(f[2])
		return quoteRow{kind: 'm', space: f[1], pos: pos, before: f[3] == "1", cutHead: f[3] == "2", text: []rune(f[4]), r: w.R}, true
	case 's':
		f := strings.SplitN(x, "|", 4)
		if len(f) < 4 {
			return quoteRow{}, false
		}
		pos, _ := strconv.Atoi(f[2])
		return quoteRow{kind: 's', space: f[1], pos: pos, text: []rune(f[3]), r: w.R}, true
	case 'i':
		f := strings.Split(x, "|")
		if len(f) < 8 {
			return quoteRow{}, false
		}
		n := func(s string) int { v, _ := strconv.Atoi(s); return v }
		return quoteRow{kind: 'i', space: f[1], length: n(f[2]), whole: n(f[3]), found: n(f[4]), sent: n(f[5]), cut: f[6] == "1", cover: n(f[7])}, true
	}
	return quoteRow{}, false
}

// quoteInfo is one info row for each space: the most of each fact the
// walk sent of it (a walk may send two, studioStretches).
func quoteInfo(infos []quoteRow) []quoteRow {
	var out []quoteRow
	at := map[string]int{}
	for _, in := range infos {
		i, ok := at[in.space]
		if !ok {
			at[in.space] = len(out)
			out = append(out, in)
			continue
		}
		o := &out[i]
		o.length, o.whole, o.found, o.sent, o.cover = max(o.length, in.length), max(o.whole, in.whole), max(o.found, in.found), max(o.sent, in.sent), max(o.cover, in.cover)
		o.cut = o.cut || in.cut
	}
	return out
}

// Quoted is a file's quotes and what the walk knew of its text.
type Quoted struct {
	Passages []string
	// All: the whole text was looked at, by meaning and by the words
	// searched, and every passage near the search was sent: a file with
	// fewer than asked has no more distinct ones.
	All bool
	// TextPart: the index holds only the first part of the file's text.
	TextPart bool
	// MeaningPart: the index has the meaning of only the first part of
	// the file's text; the rest was searched by its words.
	MeaningPart bool
	// Looked: the walk sent what it knew of the file's text.
	Looked bool
}

// candidate is a quote not yet taken: its span [a, b) in src, and where
// src starts in its space's text (abs, -1 where not known).
type candidate struct {
	space string
	src   []rune
	abs   int
	a, b  int
	// edge: src's start and end are the text's own, so a sentence there
	// is whole.
	headWhole, tailWhole bool
	// headWord: src starts at a word's start.
	headWord bool
	// match is where in src the match a stretch's quote is round is
	// (-1 for a chunk's): what is left of it without the match is not
	// kept.
	match int
}

// Quotes is a file's quotes from its passages rows (KindPassage, as the
// walk sends them with passages above 1): at most n, as the comment at
// the top of this file says. all is whether the walk marked every chunk
// of the file as sent.
func Quotes(rows []WalkRow, terms []string, n int, all bool) Quoted {
	var chunks, stretches, infos []quoteRow
	for _, w := range rows {
		r, ok := parseQuoteRow(w)
		if !ok {
			continue
		}
		switch r.kind {
		case 'm':
			chunks = append(chunks, r)
		case 's':
			stretches = append(stretches, r)
		case 'i':
			infos = append(infos, r)
		}
	}
	sort.SliceStable(chunks, func(a, b int) bool {
		if chunks[a].r != chunks[b].r {
			return chunks[a].r < chunks[b].r
		}
		return chunks[a].pos < chunks[b].pos
	})
	sort.SliceStable(stretches, func(a, b int) bool {
		if stretches[a].space != stretches[b].space {
			return stretches[a].space < stretches[b].space
		}
		return stretches[a].pos < stretches[b].pos
	})
	infos = quoteInfo(infos)
	// A file with no meaning in the index (no chunks, and none known)
	// has had all of its chunks sent: none.
	if len(chunks) == 0 && len(infos) > 0 {
		all = true
		for _, in := range infos {
			all = all && in.whole == -1
		}
	}
	lengths, covers := map[string]int{}, map[string]int{}
	out := Quoted{All: all && len(infos) > 0, Looked: len(infos) > 0}
	for _, in := range infos {
		lengths[in.space] = in.length
		covers[in.space] = in.cover
		out.TextPart = out.TextPart || in.cut
		out.MeaningPart = out.MeaningPart || in.whole == 0
		if in.found > in.sent || in.found < 0 || in.cut {
			out.All = false
		}
	}
	var cands []candidate
	for _, c := range chunks {
		src := c.text
		abs := c.pos - 1
		if c.before && len(src) > 0 {
			src = src[1:]
		}
		if c.pos <= 0 {
			abs = -1
		}
		cd := candidate{space: c.space, src: src, abs: abs, headWhole: c.pos == 1, tailWhole: abs >= 0 && abs+len(src) >= lengths[c.space] && lengths[c.space] > 0,
			headWord: c.pos == 1 || c.before && len(c.text) > 0 && !wordRune(c.text[0]) || c.pos <= 0 && !c.cutHead, match: -1}
		// A chunk that starts within a word starts at its next one.
		lo := 0
		if c.before && len(c.text) > 0 && wordRune(c.text[0]) {
			lo = nextWord(src, 0)
		}
		cd.a, cd.b = chooseSpan(src, lo, len(src), cd.headWhole, cd.tailWhole, matchesIn(src, terms))
		cands = append(cands, cd)
	}
	// The stretches past where the chunks end come first, then the
	// others: the chunks stand for the part of the text they cover.
	// A stretch is cut round its first match, so a later match whose
	// quote meets its cut end is a piece of a sentence and is left out;
	// the first, in a margin, is left to the stretch next to it, which
	// holds it whole.
	type held struct {
		space string
		a, b  int
	}
	var spans []held
	for _, s := range stretches {
		spans = append(spans, held{s.space, s.pos - 1, s.pos - 1 + len(plainOf(s.text))})
	}
	elsewhere := func(space string, from, at int, before bool) bool {
		for _, h := range spans {
			if h.space == space && h.a != from && h.a <= at && at < h.b && (h.a < from) == before {
				return true
			}
		}
		return false
	}
	var within []candidate
	for _, s := range stretches {
		plain, marks := unmark(s.text)
		abs := s.pos - 1
		cd := candidate{space: s.space, src: plain, abs: abs, headWhole: abs == 0, headWord: abs == 0, tailWhole: abs+len(plain) >= lengths[s.space] && lengths[s.space] > 0}
		end := trimRight(plain, 0, len(plain))
		for i, m := range marks {
			c := cd
			c.match = m
			c.a, c.b = spanRound(plain, m, cd.headWhole, cd.tailWhole)
			if c.b >= end && !c.tailWhole && (i > 0 || elsewhere(s.space, abs, abs+m, false)) || c.a == 0 && !c.headWhole && (i > 0 || elsewhere(s.space, abs, abs+m, true)) {
				continue
			}
			if cv := covers[s.space]; cv > 0 && abs+m < cv {
				within = append(within, c)
			} else {
				cands = append(cands, c)
			}
		}
	}
	cands = append(cands, within...)
	type taken struct {
		space string
		a, b  int
		norm  string
	}
	var got []taken
	for _, c := range cands {
		if len(out.Passages) >= n {
			break
		}
		if c.abs >= 0 {
			a, b := c.abs+c.a, c.abs+c.b
			inside := false
			for _, t := range got {
				if t.space != c.space || t.a < 0 {
					continue
				}
				if a >= t.a && b <= t.b {
					inside = true
					break
				}
				if t.a > a && t.a < b {
					b = t.a
				} else if t.b > a && t.b < b {
					a = t.b
				}
			}
			if inside {
				continue
			}
			// What is left of it, on whole words; an end at its text's cut
			// edge is not a word's end.
			keepA := c.a == a-c.abs && (a > c.abs || c.headWord)
			keepB := c.b == b-c.abs && (b-c.abs < len(c.src) || c.tailWhole)
			c.a, c.b = wholeWords(c.src, a-c.abs, b-c.abs, keepA, keepB)
			if c.match >= 0 && (c.match < c.a || c.match >= c.b) {
				continue
			}
		} else {
			c.a, c.b = wholeWords(c.src, c.a, c.b, c.a > 0 || c.headWord, c.b < len(c.src) || c.tailWhole)
		}
		if c.b-c.a < quoteLeast && c.b-c.a < len(c.src) {
			continue
		}
		text := strings.Join(strings.Fields(string(c.src[c.a:c.b])), " ")
		if text == "" {
			continue
		}
		norm := strings.ToLower(text)
		same := false
		for _, t := range got {
			if t.norm == norm || (c.abs < 0 || t.a < 0) && strings.Contains(t.norm, norm) {
				same = true
				break
			}
		}
		if same {
			continue
		}
		t := taken{space: c.space, a: -1, b: -1, norm: norm}
		if c.abs >= 0 {
			t.a, t.b = c.abs+c.a, c.abs+c.b
		}
		got = append(got, t)
		out.Passages = append(out.Passages, text)
	}
	return out
}

func spaceRune(r rune) bool { return unicode.IsSpace(r) }

// nextWord is where the first word at or after i starts that does not go
// on from before i.
func nextWord(t []rune, i int) int {
	for i < len(t) && !spaceRune(t[i]) {
		i++
	}
	for i < len(t) && spaceRune(t[i]) {
		i++
	}
	return i
}

// plainOf is t without its match markers.
func plainOf(t []rune) []rune {
	p, _ := unmark(t)
	return p
}

// unmark is a stretch's text without its match markers, and where each
// match starts in it.
func unmark(t []rune) ([]rune, []int) {
	out := make([]rune, 0, len(t))
	var marks []int
	for _, r := range t {
		switch r {
		case '\x02':
			marks = append(marks, len(out))
		case '\x03':
		default:
			out = append(out, r)
		}
	}
	return out, marks
}

// matchesIn is where the terms start in t as words (case aside, a term
// at the start of a longer word counting), in order.
func matchesIn(t []rune, terms []string) []int {
	if len(terms) == 0 {
		return nil
	}
	low := []rune(strings.ToLower(string(t)))
	if len(low) != len(t) {
		return nil
	}
	var out []int
	for i := range low {
		if i > 0 && wordRune(low[i-1]) || !wordRune(low[i]) {
			continue
		}
		for _, term := range terms {
			tr := []rune(term)
			if i+len(tr) <= len(low) && string(low[i:i+len(tr)]) == term {
				out = append(out, i)
				break
			}
		}
	}
	return out
}

// sentence is a sentence's span in a text, and whether it is whole there.
type sentence struct {
	a, b  int
	whole bool
}

// sentencesIn cuts t[lo:hi] into sentences: one ends after ., ! or ?
// (and a closing quote or bracket) before a space, or at two spaces or
// more (a line end). The first is whole where lo is the text's start or
// follows an end; the last where it ends with one or hi is the text's end.
func sentencesIn(t []rune, lo, hi int, headWhole, tailWhole bool) []sentence {
	var out []sentence
	start := lo
	for start < hi && spaceRune(t[start]) {
		start++
	}
	first := true
	for i := start; i < hi; i++ {
		end := -1
		if strings.ContainsRune(".!?", t[i]) {
			j := i + 1
			for j < hi && strings.ContainsRune("\"')]’”", t[j]) {
				j++
			}
			if j == hi && tailWhole || j < hi && spaceRune(t[j]) {
				end = j
			}
		} else if i+1 < hi && spaceRune(t[i]) && spaceRune(t[i+1]) && i > start {
			end = i
		}
		if end < 0 {
			continue
		}
		if end > start {
			out = append(out, sentence{start, trimRight(t, start, end), !first || headWhole})
			first = false
		}
		start = end
		for start < hi && spaceRune(t[start]) {
			start++
		}
		i = start - 1
	}
	if start < hi {
		out = append(out, sentence{start, trimRight(t, start, hi), (!first || headWhole) && tailWhole})
	}
	return out
}

func trimRight(t []rune, a, b int) int {
	for b > a && spaceRune(t[b-1]) {
		b--
	}
	return b
}

// chooseSpan is a chunk's quote within t[lo:hi]: the whole sentence that
// holds the most of the words searched (the first of those), else its
// first whole sentence near its start, grown with its neighbours to about
// quoteWant characters; a sentence too long for that is cut round its
// first match on whole words.
func chooseSpan(t []rune, lo, hi int, headWhole, tailWhole bool, matches []int) (int, int) {
	ss := sentencesIn(t, lo, hi, headWhole, tailWhole)
	if len(ss) == 0 {
		return lo, lo
	}
	best, score := -1, 0
	for i, s := range ss {
		n := 0
		for _, m := range matches {
			if m >= s.a && m < s.b {
				n++
			}
		}
		// A whole sentence wins over a part of one with as many, and one
		// of some length over a heading.
		w := 3 * n
		if s.whole {
			w++
		}
		if s.b-s.a >= 2*quoteLeast {
			w++
		}
		if n > 0 && w > score {
			best, score = i, w
		}
	}
	if best < 0 {
		best = 0
		if !ss[0].whole && len(ss) > 1 && ss[1].a-lo <= quoteMost/2 {
			best = 1
		}
	}
	return grow(t, ss, best, matches)
}

// spanRound is the quote round the match at m in t: its sentence, grown
// with its neighbours to about quoteWant characters.
func spanRound(t []rune, m int, headWhole, tailWhole bool) (int, int) {
	ss := sentencesIn(t, 0, len(t), headWhole, tailWhole)
	for i, s := range ss {
		if m >= s.a && m < s.b {
			return grow(t, ss, i, []int{m})
		}
	}
	return wholeWords(t, max(0, m-quoteWant/2), min(len(t), m+quoteWant/2), m-quoteWant/2 <= 0 && headWhole, m+quoteWant/2 >= len(t) && tailWhole)
}

// grow is sentence i of ss grown with the whole sentences after it, then
// before it, while the quote stays within quoteMost and is shorter than
// quoteWant; a part of a sentence is not added. One longer than quoteMost
// is cut to about quoteWant round its first match (or from its start) on
// whole words.
func grow(t []rune, ss []sentence, i int, matches []int) (int, int) {
	a, b := ss[i].a, ss[i].b
	if b-a > quoteMost {
		at := a
		for _, m := range matches {
			if m >= a && m < b {
				at = m
				break
			}
		}
		from := max(a, at-quoteWant/3)
		to := min(b, from+quoteWant)
		return wholeWords(t, from, to, from == a && ss[i].whole, to == b)
	}
	// A quote goes on past a paragraph's end (a blank line, two spaces
	// or more) only while it is shorter than quoteLeast.
	para := func(from, to int) bool {
		return b-a >= quoteLeast && strings.Count(string(t[from:to]), " ") >= 2
	}
	lo, hi := i, i
	for b-a < quoteWant {
		switch {
		case hi+1 < len(ss) && ss[hi+1].whole && ss[hi+1].b-a <= quoteMost && !para(b, ss[hi+1].a):
			hi++
			b = ss[hi].b
		case lo > 0 && ss[lo-1].whole && b-ss[lo-1].a <= quoteMost && !para(ss[lo-1].b, a):
			lo--
			a = ss[lo].a
		default:
			return a, b
		}
	}
	return a, b
}

// wholeWords is [a, b) of t without a word cut at either end: a moves on
// to the next word where it falls within one or at t's start (unless
// keepA), b back to the end of the last whole word, before one at t's
// end (unless keepB).
func wholeWords(t []rune, a, b int, keepA, keepB bool) (int, int) {
	a, b = max(0, a), min(len(t), b)
	// At t's start, what comes before is not known: t may be cut there.
	if !keepA && a < len(t) && wordRune(t[a]) && (a == 0 || wordRune(t[a-1])) {
		for a < b && !spaceRune(t[a]) {
			a++
		}
	}
	for a < b && spaceRune(t[a]) {
		a++
	}
	if !keepB && b > a && wordRune(t[b-1]) && (b == len(t) || wordRune(t[b])) {
		for b > a && !spaceRune(t[b-1]) {
			b--
		}
	}
	return a, trimRight(t, a, b)
}
