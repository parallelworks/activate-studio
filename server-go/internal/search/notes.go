package search

import (
	"slices"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
)

// The lines a search's answer gives besides its hits, the same in
// search_kb's answer and on the Search page.

// MeaningNote says where a library's words found no file (ScopeOpts.NoWords)
// and files of it are listed by meaning: they are the nearest to the
// words, not files that hold them. several: the search covered more than
// one library, so the line names them. "" where there is none to say.
func MeaningNote(hits []ScopedHit, noWords []string, several bool) string {
	var labels []string
	for _, id := range noWords {
		i := slices.IndexFunc(hits, func(h ScopedHit) bool { return h.Library.ID == id && byMeaning(h) })
		if i < 0 {
			continue
		}
		label := hits[i].Library.Label
		if label == "" {
			label = id
		}
		labels = append(labels, label)
	}
	switch {
	case len(labels) == 0:
		return ""
	case !several:
		return "No file matches the words searched; the files found by meaning are the nearest to them."
	case len(labels) == 1:
		return "In " + labels[0] + " no file matches the words searched; its files found by meaning are the nearest to them."
	}
	return "In " + andList(labels) + " no file matches the words searched; their files found by meaning are the nearest to them."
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
