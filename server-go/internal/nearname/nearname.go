// Package nearname finds the folder a person likely meant when a part of
// the path they typed does not exist: one at the same level whose name is
// one or two letters off (a letter missing, added, changed, or two side by
// side swapped).
package nearname

import (
	"sort"
	"strings"
	"unicode/utf8"
)

// distance is the optimal string alignment distance between a and b: the
// fewest letters inserted, deleted, changed, or swapped side by side.
func distance(a, b string) int {
	x, y := []rune(a), []rune(b)
	d := make([][]int, len(x)+1)
	for i := range d {
		d[i] = make([]int, len(y)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(x); i++ {
		for j := 1; j <= len(y); j++ {
			cost := 1
			if x[i-1] == y[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && x[i-1] == y[j-2] && x[i-2] == y[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(x)][len(y)]
}

// numbered says whether typed is name with a number or a word added after
// a separator (data2, data-old, data_2025): a new folder beside name, not
// a slip.
func numbered(typed, name string) bool {
	rest, ok := strings.CutPrefix(typed, name)
	if !ok || rest == "" {
		return false
	}
	if strings.ContainsAny(rest[:1], "-_. ") {
		return true
	}
	return strings.Trim(rest, "0123456789") == ""
}

// Near is the folder among dirs, the names at one level, that typed, a name
// that is not there, is one or two letters off; "" for none. Names of four
// letters or fewer must be one letter off, and a case-only difference
// counts as one. Of several, the nearest, then the first by name.
func Near(typed string, dirs []string) string {
	n := utf8.RuneCountInString(typed)
	if n == 0 {
		return ""
	}
	most := 2
	if n <= 4 {
		most = 1
	}
	best, bestD := "", most+1
	sorted := append([]string(nil), dirs...)
	sort.Strings(sorted)
	for _, name := range sorted {
		if name == "" || name == typed || name == "." || name == ".." || strings.ContainsAny(name, "/\n") {
			continue
		}
		// A hidden folder is offered only for a hidden name.
		if strings.HasPrefix(name, ".") != strings.HasPrefix(typed, ".") {
			continue
		}
		if numbered(typed, name) || numbered(name, typed) {
			continue
		}
		d := distance(typed, name)
		if strings.EqualFold(typed, name) {
			d = 1
		}
		if d < bestD {
			best, bestD = name, d
		}
	}
	return best
}

// Suggest is the path typed with its first missing part, first, the part
// after base, changed to name: "/sharde/ann/studio" from base "/", first
// "sharde" and name "shared" is "/shared/ann/studio". "" where typed does
// not go through base and first.
func Suggest(typed, base, first, name string) string {
	prefix := strings.TrimRight(base, "/") + "/" + first
	rest, ok := strings.CutPrefix(typed, prefix)
	if !ok || (rest != "" && !strings.HasPrefix(rest, "/")) {
		return ""
	}
	return strings.TrimRight(base, "/") + "/" + name + rest
}
