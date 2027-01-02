package chat

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// How a message names a file with @[...], read the same way here and on the
// page (web/src/mentionScan.ts), with one table of cases for both
// (testdata/mentions.json).
//
// A body may hold brackets that balance, at any depth, as a name is written
// and as a person types one: @[o'neil's [draft] (v2).txt]. A bracket that
// does not balance is written with a backslash before it, @[a\]b.txt], and
// a backslash stands doubled before a bracket, before another backslash
// and at the end. A backslash before anything else is itself.
//
// A token that does not end by this reading, one that meets a newline or
// another "@[" first, holds more than maxMentionBody characters as written
// or runs to the end of the text, is read to its first "]", as every token
// was before. So a lone "[" in an earlier message does not take in the
// next token, and a token without brackets or backslashes reads as it did.

const maxMentionBody = 500

// mentionFirstRe is a token read to its first "]", the reading before
// brackets could balance.
var mentionFirstRe = regexp.MustCompile(`^@\[([^\]\n]{1,500})\]`)

// mentionSpan is one token of a message: where it starts and ends, and its
// body as the person meant it, the backslashes of the written form taken
// off.
type mentionSpan struct {
	start, end int
	body       string
}

// mentionSpans is text's tokens, in order.
func mentionSpans(text string) []mentionSpan {
	var out []mentionSpan
	for i := 0; i < len(text); {
		j := strings.Index(text[i:], "@[")
		if j < 0 {
			break
		}
		at := i + j
		if s, ok := balancedMention(text, at); ok {
			out = append(out, s)
			i = s.end
			continue
		}
		if m := mentionFirstRe.FindStringSubmatchIndex(text[at:]); m != nil {
			out = append(out, mentionSpan{at, at + m[1], text[at+m[2] : at+m[3]]})
			i = at + m[1]
			continue
		}
		i = at + 1
	}
	return out
}

// balancedMention is the token at text[at:], which starts with "@[", read
// with its brackets balanced and its escapes taken off; false where it does
// not end so.
func balancedMention(text string, at int) (mentionSpan, bool) {
	var b strings.Builder
	depth, n := 0, 0
	for k := at + 2; k < len(text) && n <= maxMentionBody; {
		c := text[k]
		switch {
		case c == '\n':
			return mentionSpan{}, false
		case c == '@' && strings.HasPrefix(text[k:], "@["):
			return mentionSpan{}, false
		case c == '\\' && k+1 < len(text) && strings.IndexByte(`[]\`, text[k+1]) >= 0:
			b.WriteByte(text[k+1])
			k += 2
			n += 2
		case c == ']' && depth == 0:
			if n == 0 || n > maxMentionBody {
				return mentionSpan{}, false
			}
			return mentionSpan{at, k + 1, b.String()}, true
		default:
			switch c {
			case '[':
				depth++
			case ']':
				depth--
			}
			_, size := utf8.DecodeRuneInString(text[k:])
			b.WriteString(text[k : k+size])
			k += size
			n++
		}
	}
	return mentionSpan{}, false
}
