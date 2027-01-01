package search

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// folderTextMax is the most bytes of one file's text that an answer for
// several files holds; a longer one is read alone, as many at once as
// there are, which takes less time than one long answer. The answer for the 25
// files read_kb_file takes stays under 10 MB then, quotes doubled: a
// person's session gives up an answer past 51 MB (remote's
// personAnswerMax, in base64), and this computer's gufi_query and the
// Studio's own sessions have no limit. A variable for tests.
var folderTextMax = 200_000

// folderNamesMax is the most characters the names take in one query, each
// as Windows counts it on a command line: with its statement, under the 8 KB
// an argument may have there (argMax). More names are asked for in another.
const folderNamesMax = 6000

// IndexedTexts is IndexedTextState of several files of one folder, by
// name, with one query for them all, and one more for those without the
// Studio's text where the folder may have an external database. Each
// answer is the one the file has alone: its text is found by the name in
// its row, a file the query did not settle is read alone, and where the
// query fails every file of it says why.
func (e *Engine) IndexedTexts(ctx context.Context, indexRoot, dir string, names []string) map[string]IndexedText {
	out := map[string]IndexedText{}
	shown := e.showsText()
	var ask []string
	for _, n := range names {
		if _, seen := out[n]; seen {
			continue
		}
		out[n] = IndexedText{State: "none"}
		// Whether the file's text may be shown is asked of each, before
		// its name is in a query.
		if shown(indexRoot, path.Join(dir, n)) {
			ask = append(ask, n)
		}
	}
	if len(ask) == 1 {
		out[ask[0]] = e.IndexedTextState(ctx, indexRoot, dir, ask[0])
		return out
	}
	if !e.textOnlyExternal(indexRoot) {
		for _, part := range nameParts(ask) {
			e.folderTexts(ctx, indexRoot, dir, part, wordsArgs, out)
		}
	}
	remote := strings.HasPrefix(indexRoot, libraries.RemotePrefix)
	if gufi.ExternalPattern() == nil || !remote && !hasExternal(filepath.Join(indexRoot, dir)) {
		return out
	}
	ask = slices.DeleteFunc(ask, func(n string) bool { return out[n].State == "text" })
	for _, part := range nameParts(ask) {
		alt := map[string]IndexedText{}
		e.folderTexts(ctx, indexRoot, dir, part, externalTextArgs, alt)
		for n, t := range alt {
			if t.State == "text" {
				out[n] = t
			}
		}
	}
	return out
}

// nameParts is names in lists of at most folderNamesMax characters.
func nameParts(names []string) [][]string {
	var out [][]string
	size := 0
	for _, n := range names {
		c := len(escapeWindowsArg(q(n))) + 2
		if len(out) == 0 || size+c > folderNamesMax {
			out, size = append(out, nil), 0
		}
		out[len(out)-1] = append(out[len(out)-1], n)
		size += c
	}
	return out
}

// folderTexts asks for the text of names with args' query and puts each
// answer in out.
func (e *Engine) folderTexts(ctx context.Context, indexRoot, dir string, names []string, args func(...string) []string, out map[string]IndexedText) {
	if len(names) > 1 {
		answer, err := e.textQuery(ctx, indexRoot, dir, args(names...))
		if err != nil || answer == "" {
			for _, n := range names {
				out[n] = textOf(answer, err)
			}
			return
		}
		texts, whole := textRows(answer)
		names = slices.DeleteFunc(slices.Clone(names), func(n string) bool {
			t, ok := texts[n]
			if ok && !t.long || !ok && whole {
				// With the line end a query for one file prints.
				out[n] = textOf(t.text+"\n", nil)
				return true
			}
			return false
		})
	}
	// One name, one whose text is long, or one an answer that stopped
	// early does not have.
	alone := make([]IndexedText, len(names))
	var wg sync.WaitGroup
	for i, n := range names {
		wg.Go(func() { alone[i] = textOf(e.textQuery(ctx, indexRoot, dir, args(n))) })
	}
	wg.Wait()
	for i, n := range names {
		out[n] = alone[i]
	}
}

// rowText is a file's text in an answer for several; long where it was
// left out for its length.
type rowText struct {
	text string
	long bool
}

// textRowsEnd is the last row of an answer that is whole.
const textRowsEnd = "end"

// textRow is the column a file's row has in an answer for several: its name
// and its text, each as SQL writes it in quotes, so that no text, whatever
// is in it, reads as another row.
func textRow(name, text string) string {
	return fmt.Sprintf("quote(CAST(%s AS TEXT))||' '||CASE WHEN length(CAST(%s AS BLOB)) > %d THEN 'long' ELSE quote(CAST(%s AS TEXT)) END", name, text, folderTextMax, text)
}

// textRows reads textRow's rows, the first of each name, and whether the
// answer came to its end.
func textRows(s string) (texts map[string]rowText, whole bool) {
	texts = map[string]rowText{}
	for s != "" {
		if s == textRowsEnd+"\n" {
			return texts, true
		}
		name, rest, ok := sqlText(s)
		if !ok || !strings.HasPrefix(rest, " ") {
			break
		}
		var t rowText
		if r, is := strings.CutPrefix(rest, " long\n"); is {
			t.long, s = true, r
		} else if r, is := strings.CutPrefix(rest, " NULL\n"); is {
			s = r
		} else if t.text, rest, ok = sqlText(rest[1:]); ok && strings.HasPrefix(rest, "\n") {
			s = rest[1:]
		} else {
			break
		}
		if _, seen := texts[name]; !seen {
			texts[name] = t
		}
	}
	return texts, false
}

// sqlText reads the SQL text literal s starts with.
func sqlText(s string) (text, rest string, ok bool) {
	if !strings.HasPrefix(s, "'") {
		return "", s, false
	}
	for i := 1; i < len(s); i++ {
		j := strings.IndexByte(s[i:], '\'')
		if j < 0 {
			break
		}
		i += j
		if i+1 == len(s) || s[i+1] != '\'' {
			return strings.ReplaceAll(s[1:i], "''", "'"), s[i+1:], true
		}
		i++
	}
	return "", s, false
}

// namesIn is names as a condition on column: as one file's query has it, or
// a list.
func namesIn(column string, names []string) string {
	if len(names) == 1 {
		return column + " = " + q(names[0])
	}
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = q(n)
	}
	return column + " IN (" + strings.Join(quoted, ", ") + ")"
}
