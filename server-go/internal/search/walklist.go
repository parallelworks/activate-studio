package search

import (
	"context"
	"math"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"
)

// unlistedFor is how long a tree whose folders can't be given as a list
// (not plain, past the cache's folders, unreadable) keeps the whole walk
// before it is listed again.
const unlistedFor = 10 * time.Minute

// fillEvery spaces a root's reads of missing counts, so a cache that keeps
// starting over (more folders across libraries than it holds) costs a
// read a minute, not one a search.
var fillEvery = time.Minute

type walkLists struct {
	mu sync.Mutex
	// filled is when a root's folders' counts were last read for a list;
	// unlisted, when a root was last found unable to take a list.
	filled   map[string]time.Time
	unlisted map[string]time.Time
	bg       sync.WaitGroup
}

// walkList is the folders a local walk from root has to open, those with
// entries, for gufi_query's --path-list, when the per-folder cache knows
// every folder's counts, Go reads the stages' --external-copy patterns as
// GUFI does, and no listed folder holds a database they copy from (ok);
// else the walk goes over the whole tree. A cache that lacks some folder's
// counts reads them after this walk, for the next, at most once a minute a
// root.
func (e *Engine) walkList(root string, stages []string) (dirs []string, ok bool) {
	if e.Tags == nil || runtime.GOOS == "windows" {
		return nil, false
	}
	external, ok := externalMatch(stages)
	if !ok {
		return nil, false
	}
	w := &e.walkLists
	w.mu.Lock()
	skip := time.Since(w.unlisted[root]) < unlistedFor
	w.mu.Unlock()
	if skip {
		return nil, false
	}
	dirs, fill, ok := e.Tags.FoldersWithEntries(root, external)
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case ok:
	case !fill:
		if w.unlisted == nil || len(w.unlisted) >= keptRoots {
			w.unlisted = map[string]time.Time{}
		}
		w.unlisted[root] = time.Now()
	case time.Since(w.filled[root]) >= fillEvery:
		if w.filled == nil || len(w.filled) >= keptRoots {
			w.filled = map[string]time.Time{}
		}
		w.filled[root] = time.Now()
		w.bg.Go(func() { e.Tags.FolderTotals(context.Background(), root, "") })
	}
	return dirs, ok
}

// keptRoots bounds the roots remembered as unable to take a list.
const keptRoots = 64

// externalMatch is whether a file name matches a pattern of the stages'
// --external-copy (nil when there is none); ok is false when a pattern is
// not one Go's regexp provably reads as GUFI's PCRE2 does (pcreAlike).
// PCRE2 reads the pattern and the name as bytes (no UTF mode), so both go
// to Go a byte to a rune. A name with a control byte matches: PCRE2's $
// also matches before a final line break, and its newline convention is
// GUFI's build's to choose.
func externalMatch(stages []string) (match func(string) bool, ok bool) {
	var res []*regexp.Regexp
	seen := map[string]bool{}
	for i := 0; i+1 < len(stages); i++ {
		p := stages[i+1]
		if stages[i] != "--external-copy" || seen[p] {
			continue
		}
		seen[p] = true
		if !pcreAlike(p) {
			return nil, false
		}
		re, err := regexp.Compile(bytewise(p))
		if err != nil {
			return nil, false
		}
		res = append(res, re)
	}
	if len(res) == 0 {
		return nil, true
	}
	return func(name string) bool {
		if strings.IndexFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
			return true
		}
		name = bytewise(name)
		for _, re := range res {
			if re.MatchString(name) {
				return true
			}
		}
		return false
	}, true
}

// bytewise is s with each byte as the rune of that value.
func bytewise(s string) string {
	r := make([]rune, len(s))
	for i := 0; i < len(s); i++ {
		r[i] = rune(s[i])
	}
	return string(r)
}

// countRe is a count both read alike, from the brace to the end.
var countRe = regexp.MustCompile(`^\{[0-9]+(,[0-9]*)?\}`)

// pcreAlike is whether p uses only what PCRE2 and Go read alike: literal
// bytes, escaped ASCII punctuation, ., ^, $, groups, (?:, |, counts and
// classes of ASCII that are not negated. Flags, \d and other letter
// escapes, negated or POSIX classes, possessive counts and {,n} are left
// out: in some of them the two differ (Go folds Latin-1 letters without
// case, reads {,n} as itself and \12 as octal).
func pcreAlike(p string) bool {
	repeatable := false
	for i := 0; i < len(p); i++ {
		switch c := p[i]; {
		case c < 0x20 || c == 0x7f || c == ']' || c == '}':
			return false
		case c == '\\':
			if i+1 == len(p) || !isPunct(p[i+1]) {
				return false
			}
			i++
			repeatable = true
		case c == '[':
			n := classLen(p[i:])
			if n == 0 {
				return false
			}
			i += n - 1
			repeatable = true
		case c == '(':
			if strings.HasPrefix(p[i:], "(?:") {
				i += 2
			} else if strings.HasPrefix(p[i:], "(?") || strings.HasPrefix(p[i:], "(*") {
				return false
			}
			repeatable = false
		case c == ')':
			repeatable = true
		case c == '|' || c == '^' || c == '$':
			repeatable = false
		case c == '*' || c == '+' || c == '?' || c == '{':
			if !repeatable {
				return false
			}
			if c == '{' {
				m := countRe.FindString(p[i:])
				if m == "" {
					return false
				}
				i += len(m) - 1
			}
			if i+1 < len(p) && p[i+1] == '?' {
				i++
			}
			repeatable = false
		default:
			repeatable = true
		}
	}
	return true
}

// classLen is the length of the class s starts with, or 0 when it is not
// one pcreAlike takes: a - only first, last or between two single
// characters, and no [ inside.
func classLen(s string) int {
	char := func(i int) int {
		switch c := s[i]; {
		case c == '\\':
			if i+1 < len(s) && isPunct(s[i+1]) {
				return 2
			}
			return 0
		case c < 0x20 || c >= 0x7f || c == '[' || c == ']' || c == '-':
			return 0
		}
		return 1
	}
	if len(s) < 2 || s[1] == '^' || s[1] == ']' {
		return 0
	}
	for i, first := 1, true; i < len(s); first = false {
		switch {
		case s[i] == ']':
			return i + 1
		case s[i] == '-':
			if !first && (i+1 == len(s) || s[i+1] != ']') {
				return 0
			}
			i++
		default:
			n := char(i)
			if n == 0 {
				return 0
			}
			i += n
			if i+1 < len(s) && s[i] == '-' && s[i+1] != ']' {
				m := char(i + 1)
				if m == 0 {
					return 0
				}
				i += 1 + m
			}
		}
	}
	return 0
}

// isPunct is whether c is ASCII punctuation, which an escape makes literal
// in both.
func isPunct(c byte) bool {
	return c > ' ' && c < 0x7f && !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z')
}

// listArgs are gufi_query's options to walk only dirs, read from stdin,
// none descended into, and that list.
func listArgs(dirs []string) ([]string, []byte) {
	var b strings.Builder
	for _, d := range dirs {
		b.WriteString(d)
		b.WriteByte('\n')
	}
	return []string{"--path-list", "/dev/stdin", "--max-level", "0"}, []byte(b.String())
}

// listThreads is walkThreads for a walk over n listed folders.
func listThreads(n int) int {
	return min(localThreads(), max(1, int(math.Ceil(math.Sqrt(float64(n))))))
}
