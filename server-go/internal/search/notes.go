package search

import (
	"slices"
	"strings"
	"unicode"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// The lines a search's answer gives besides its hits, the same in
// search_kb's answer and on the Search page.

// Words is what a search looked for by its words, for the line
// MeaningNote gives: plain words are joined with AND, so where no file
// holds them all, files may still hold some.
type Words struct {
	// most is the most words or phrases a file had to hold together, in
	// one group; groups is how many groups (OR) have any.
	most, groups int
	// phrase: the one thing searched is a phrase of several words.
	phrase bool
	// excluding: an excluded word leaves out files, which may hold the
	// words searched.
	excluding bool
	// spaceless: a word of the search has a letter of a script written
	// without spaces between words, which the word index (unicode61)
	// takes as one token with the text around it, so it finds no row for
	// a word a file holds: nothing is said of what it found.
	spaceless bool
	// Labels is the label limit of the search (ScopeOpts.Labels): only
	// files that carry one were looked at.
	Labels []string
}

// WithLabels is "with the label a", or "with one of the labels a and b": a
// label limit as the lines an answer gives say it, "" for none.
func WithLabels(labels []string) string {
	switch len(labels) {
	case 0:
		return ""
	case 1:
		return "with the label " + labels[0]
	}
	return "with one of the labels " + strings.Join(labels[:len(labels)-1], ", ") + " or " + labels[len(labels)-1]
}

// spaceless are the scripts written without spaces between words.
var spaceless = []*unicode.RangeTable{unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar}

// WordsOf is Words for a search: q, or a refined search's text.
func WordsOf(q string, refine *gufi.RefineSpec) Words {
	if refine != nil {
		q = refine.Text
	}
	p := gufi.ParseSearchQuery(q)
	w := Words{excluding: gufi.Excludes(q)}
	for _, g := range p.Groups {
		for _, i := range append(slices.Clone(g.Items), g.Negatives...) {
			w.spaceless = w.spaceless || strings.ContainsFunc(i.Text, func(r rune) bool { return unicode.IsOneOf(spaceless, r) })
		}
		n := 0
		for _, i := range g.Items {
			if strings.IndexFunc(i.Text, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) >= 0 {
				n++
				w.phrase = i.Phrase && len(strings.Fields(i.Text)) > 1
			}
		}
		if n > 0 {
			w.groups++
			w.most = max(w.most, n)
		}
	}
	w.phrase = w.phrase && w.most == 1 && w.groups == 1
	return w
}

// One is whether the search looked for one word or one phrase.
func (w Words) One() bool { return w.most == 1 && w.groups == 1 && !w.excluding }

// MeaningNote says where a library's words found no file (ScopeOpts.NoWords)
// and files of it are listed by meaning: no file was found with the words,
// as the index has text (not past its first part of a file, nor a file not
// read yet or that could not be read), and those listed are the nearest;
// where several words had to be held together, they may hold some of them.
// It never says a listed file holds none of them, and says nothing for a
// word of a script written without spaces (Words.spaceless). libs: the
// libraries searched; where there are several, the line names them by the
// names people see (a hit may carry its library's id alone, as search_kb's
// hits of the main library do). "" where there is none to say.
func MeaningNote(hits []ScopedHit, noWords []string, libs []libraries.Library, w Words) string {
	several := len(libs) > 1
	var labels []string
	for _, id := range noWords {
		i := slices.IndexFunc(hits, func(h ScopedHit) bool { return h.Library.ID == id && byMeaning(h) })
		if i < 0 {
			continue
		}
		label := hits[i].Library.Label
		if j := slices.IndexFunc(libs, func(l libraries.Library) bool { return l.ID == id && l.Label != "" }); j >= 0 {
			label = libs[j].Label
		}
		if label == "" {
			label = id
		}
		labels = append(labels, label)
	}
	if len(labels) == 0 || w.spaceless {
		return ""
	}
	held, near := "no file was found with all the words searched", "them and may hold some of them"
	switch {
	case w.excluding:
		held, near = "no file matches the words searched", "them"
		if w.most > 1 {
			near = "them and may hold some of them"
		}
	case w.One() && w.phrase:
		held, near = "no file was found with the phrase searched", "it"
	case w.One():
		held, near = "no file was found with the word searched", "it"
	case w.most == 1:
		held, near = "no file was found with any of the words searched", "them"
	}
	if in := WithLabels(w.Labels); in != "" {
		held = strings.Replace(held, "no file ", "no file "+in+" ", 1)
	}
	files := "the files"
	if several {
		held = "In " + andList(labels) + " " + held
		files = map[bool]string{true: "its files", false: "their files"}[len(labels) == 1]
	} else {
		held = strings.ToUpper(held[:1]) + held[1:]
	}
	return held + "; " + files + " found by meaning are the nearest to " + near + "."
}

// PageNotes are the lines the Search page shows above its results: the
// meaning line for one word or one phrase alone, as a question of several
// words, which no file holds whole, would have it nearly always (all 510
// of the questions measured); then an excluded number. search_kb gives
// the meaning line for any search.
func PageNotes(hits []ScopedHit, noWords []string, libs []libraries.Library, q string, refine *gufi.RefineSpec, labels []string) []string {
	var out []string
	w := WordsOf(q, refine)
	w.Labels = labels
	if w.One() {
		if n := MeaningNote(hits, noWords, libs, w); n != "" {
			out = append(out, n)
		}
	}
	if n := NumbersNote(q); n != "" {
		out = append(out, n)
	}
	return out
}

// byMeaning is whether a hit was found by meaning.
func byMeaning(h ScopedHit) bool {
	return gufi.IsVectorKind(h.Mode) || slices.ContainsFunc(h.Kinds, gufi.IsVectorKind)
}

// NumbersNote says where an excluded word of the search begins with a
// digit (gufi.ExcludedNumbers): "seal rated -40" leaves out the files
// holding 40, which may have been meant as the number. "" for none.
func NumbersNote(q string) string {
	ns := gufi.ExcludedNumbers(q)
	if len(ns) == 0 {
		return ""
	}
	held, minus, quoted := make([]string, len(ns)), make([]string, len(ns)), make([]string, len(ns))
	for i, n := range ns {
		held[i], minus[i], quoted[i] = `"`+n+`"`, "-"+n, `"-`+n+`"`
	}
	if len(ns) == 1 {
		return "Files holding " + held[0] + " were left out, as " + minus[0] + " leaves a word out. To search for it, write " + quoted[0] + " in quotes."
	}
	return "Files holding " + strings.Join(held, " or ") + " were left out, as " + strings.Join(minus, " and ") + " leave words out. To search for them, write " + strings.Join(quoted, " and ") + " in quotes."
}

// andList is "a", "a and b", "a, b and c".
func andList(s []string) string {
	if len(s) < 2 {
		return strings.Join(s, "")
	}
	return strings.Join(s[:len(s)-1], ", ") + " and " + s[len(s)-1]
}
