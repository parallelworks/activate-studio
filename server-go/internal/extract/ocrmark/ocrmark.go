// Package ocrmark is downmark's mark on a page its OCR filled in,
// "<!-- downmark: page 1 includes OCR text -->". The extractor reads it to
// tell that a document was already read as ink; it is not text of the
// document, so the words and passages leave it out, and a snippet from an
// index built while they still held it shows without it.
package ocrmark

import (
	"regexp"
	"strings"
)

// Phrase is in every mark; text without it holds none.
const Phrase = "includes OCR text"

// entryMark is a mark as downmark writes it in an entry, with the blank
// line after it, so that the pages either side keep the one blank line
// between them.
var entryMark = regexp.MustCompile(`<!--[ \t]*downmark:[ \t]*page[ \t]+\d+[ \t]+includes OCR text[ \t]*-->(?:\r?\n){0,2}`)

// Strip is text without downmark's OCR marks.
func Strip(text string) string {
	if !strings.Contains(text, Phrase) {
		return text
	}
	return entryMark.ReplaceAllString(text, "")
}

// A snippet flattens newlines to spaces, may start or stop inside a mark,
// and full-text search puts brackets around the words it matched.
const (
	sp   = `[\s\x{a0}]`
	word = `\[?%s\]?`
)

func w(s string) string { return strings.Replace(word, "%s", regexp.QuoteMeta(s), 1) }

var (
	tail = w("downmark") + `:` + sp + `*` + w("page") + sp + `+\[?\d+\]?` + sp + `+` +
		w("includes") + sp + `+` + w("OCR") + sp + `+` + w("text") + sp + `*(?:-->|[\x{2013}\x{2014}]>)`
	// snippetMark is a whole mark, with or without its opening, and the
	// space after it.
	snippetMark = regexp.MustCompile(`(?:<!--` + sp + `*)?` + tail + sp + `*`)
	// headCut is a snippet that starts inside a mark: the words up to its
	// end, from "page" on.
	headCut = regexp.MustCompile(`^(` + sp + `*(?:…|\.\.\.)?` + sp + `*)(?:(?:(?:(?:` + w("page") + sp + `+)?\[?\d+\]?` + sp + `+)?` +
		w("includes") + sp + `+)?` + w("OCR") + sp + `+)?` + w("text") + sp + `*(?:-->|[\x{2013}\x{2014}]>)` + sp + `*`)
	// tailCut is a snippet that stops inside a mark.
	tailCut = regexp.MustCompile(sp + `*<!--` + sp + `*([^<>]*)$`)
	digits  = regexp.MustCompile(`\d+`)
	spaces  = regexp.MustCompile(sp + `+`)
)

// whole is a mark with its page number as N and its spaces single.
const whole = "downmark: page N includes OCR text --"

// Clean is a snippet without downmark's OCR marks, whole or cut short.
func Clean(snippet string) string {
	if !strings.Contains(snippet, "-->") && !strings.Contains(snippet, "<!--") &&
		!strings.ContainsAny(snippet, "\u2013\u2014") {
		return snippet
	}
	s := snippetMark.ReplaceAllString(snippet, "")
	s = headCut.ReplaceAllString(s, "$1")
	if m := tailCut.FindStringSubmatchIndex(s); m != nil {
		rest := strings.NewReplacer("[", "", "]", "").Replace(s[m[2]:m[3]])
		rest = digits.ReplaceAllString(spaces.ReplaceAllString(rest, " "), "N")
		if strings.HasPrefix(whole, strings.TrimSpace(rest)) {
			s = s[:m[0]]
		}
	}
	return s
}
