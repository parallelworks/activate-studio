package gufi

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// An excluded word (-word, NOT word, -"a phrase") leaves out every file
// that holds it, whatever found the file: its words, its meaning, its
// name or the mark (unknown.go). fts5 judges the words where it reads
// them: the Studio's words table holds a file's text in one row, so
// "compressor NOT alarm" leaves out the files with both; GUFI's common
// ext_bm25 holds a row for each chunk of 2,000 characters, where it left
// out only the chunks holding both, and the file came back by another
// chunk. The rows of meaning, of names and the mark never looked at the
// word at all.
//
// So each folder first lists its files whose text holds an excluded word,
// by the words index and fts5's own reading of the word, in the table xt
// (their inodes, as the folder's entries hold them); every statement that
// adds a file then leaves those out, the nearest by meaning before they
// are counted, so a folder whose nearest passages are of files left out
// still gives its others. A file whose name holds the word as a whole
// word (nameWord) is left out too, from the first list (head): the name
// is what a person sees first, and alarm-list.txt is no answer to
// "-alarm". A file with no text in the index (names only, or its text
// could not be read) is judged by its name alone.
//
// gufi_query runs a folder's --external-copy statements first, then its
// --internal-copy ones, then -E, each statement list until one fails. xt
// is filled by the first that read each table. The first --external-copy,
// a guarded walk's first --internal-copy and -E first empty it where it is
// of another folder (others) and add the files left out by their names
// (head): a list stopped by a folder that lacks a table leaves none for
// the next, and no statement reads xt before the names are in it. A
// search with no excluded word sends none of this: its statements are
// as before. The filter, in nearly every statement, is short (filter):
// the whole command stays within what Windows starts.

// exclusion is what a search leaves out: for each group of the query, the
// fts5 expression of its excluded words and the names they leave out.
type exclusion struct {
	fts   []string
	names []QueryItem
	group []int
}

// excludedOf is the query's exclusion, or nil. A file is left out where it
// holds an excluded word of each group: a group without one keeps every
// file, and with it the whole search (as fts5 reads "a -b OR c").
func excludedOf(p ParsedQuery) *exclusion {
	x := &exclusion{}
	for _, g := range p.Groups {
		var or []string
		for _, n := range g.Negatives {
			if !hasToken(n.fts()) {
				continue
			}
			or = append(or, ftsQuote(n.fts()))
			x.names = append(x.names, n)
			x.group = append(x.group, len(x.fts))
		}
		if len(or) == 0 {
			if len(g.Items) > 0 {
				return nil
			}
			continue
		}
		x.fts = append(x.fts, strings.Join(or, " OR "))
	}
	if len(x.fts) == 0 {
		return nil
	}
	return x
}

// filter is the condition on a folder's entry (pre: its columns' prefix)
// that keeps the files not left out (xt).
func (x *exclusion) filter(pre string) string { return pre + "inode NOT IN xt" }

// named is the condition on a folder's entry that its name holds an
// excluded word of each group (nameWord), or "".
func (x *exclusion) named() string {
	groups := make([][]string, len(x.fts))
	for i, n := range x.names {
		if c := nameWord("name", n.Text); c != "0" {
			groups[x.group[i]] = append(groups[x.group[i]], c)
		}
	}
	var and []string
	for _, g := range groups {
		if len(g) == 0 {
			return ""
		}
		and = append(and, "("+strings.Join(g, " OR ")+")")
	}
	return strings.Join(and, " AND ")
}

// nameSep is a GLOB class of what parts the words of a name: a character
// other than a digit or a letter, of ASCII; any other character is read as
// a letter (an accent, or a script whose words are runs of letters, as
// fts5's own tokenizer reads them).
const nameSep = "[^0-9a-z\u0080-\uffff]"

// nameWord is the condition that col, a file's name, holds text as a whole
// word, or its words one after the other: "alarm" is in alarm-list.txt and
// in "Alarm log.md", not in alarms.txt or spread.md. A letter other than
// ASCII is matched in either case, the name kept precomposed or not, as
// likeOver matches it.
func nameWord(col, text string) string {
	var toks []string
	for _, f := range strings.FieldsFunc(text, func(r rune) bool { return !wordRune(r) }) {
		toks = append(toks, strings.ToLower(f))
	}
	if len(toks) == 0 {
		return "0"
	}
	one := func(p string) string {
		c := "lower(' ' || " + col + " || ' ')"
		seen := map[rune]bool{}
		for _, r := range p {
			if lo, up, ok := casePair(r); ok && !seen[up] {
				seen[up] = true
				c = "replace(" + c + ", " + q(string(up)) + ", " + q(string(lo)) + ")"
			}
		}
		return c + " GLOB " + q("*"+nameSep+p+nameSep+"*")
	}
	pat := strings.Join(toks, nameSep)
	nfc, nfd := norm.NFC.String(pat), norm.NFD.String(pat)
	if nfc == nfd {
		return one(nfc)
	}
	return "(" + one(nfc) + " OR " + one(nfd) + ")"
}

// xtInit makes xt, and xf, which holds the folder xt is of, once per walk
// thread (-I).
const xtInit = "CREATE TEMP TABLE xt (i INTEGER PRIMARY KEY); CREATE TEMP TABLE xf (k INTEGER PRIMARY KEY, p TEXT);"

// thisFolder is the folder gufi_query is reading, by GUFI's functions: its
// parent's path and its own name.
const thisFolder = "path()||'/'||epath()"

// others empties xt where it is of another folder, and makes it this
// folder's. xt holds inodes, and a library whose folders are on two disks
// has the same inode in each: a row of the folder read before, on another
// disk, left out a file of this one that holds no excluded word. Within a
// folder an inode is one file, as the words tables have it (their rows
// are matched to the entries by inode, ext_bm25 by inode and mtime); a
// folder rolled up from folders on two disks would hold two files of one
// inode, and their words are matched alike.
func others() string {
	return "DELETE FROM xt WHERE (SELECT p FROM xf) IS NOT " + thisFolder + "; REPLACE INTO xf VALUES (0, " + thisFolder + ");"
}

// head makes xt this folder's (others) and adds to it the folder's files
// whose names the search leaves out: the start of the first list of a
// folder that reads xt, the first --external-copy, a guarded walk's first
// --internal-copy and -E, so a file left out by its name alone takes no
// place among a folder's nearest.
func (x *exclusion) head(entries string) string {
	s := others()
	if n := x.named(); n != "" {
		s += " INSERT OR IGNORE INTO xt SELECT inode FROM " + entries + " WHERE " + n + ";"
	}
	return s
}

// start is -E's first statement: head, then the rows of the files in xt
// that statements before -E added are dropped. In a guarded walk the
// first --internal-copy, which every folder runs before -E, has made xt
// this folder's with its names: the drop alone.
func (x *exclusion) start(entries string, guarded bool) string {
	if guarded {
		return dropFound(entries)
	}
	return x.head(entries) + " " + dropFound(entries)
}

// dropFound drops the rows of the folder's files in xt that statements
// before it added.
func dropFound(entries string) string {
	return "DELETE FROM t WHERE p IN (SELECT " + filePath + " FROM " + entries + " e WHERE e.inode IN xt);"
}

// files is the statements that add to xt the folder's files whose text in
// the fts5 table from holds an excluded word of each group, matched on
// match; key is a file's key there, as the folder's entry e gives it.
func (x *exclusion) files(from, match, key, entry, entries string) string {
	var sel []string
	for _, e := range x.fts {
		sel = append(sel, "SELECT "+key+" FROM "+from+" WHERE "+match+" MATCH "+q(e))
	}
	return "INSERT OR IGNORE INTO xt SELECT e.inode FROM " + entries + " e WHERE " + entry + " IN (" + strings.Join(sel, " INTERSECT ") + ");"
}

// studioFiles is files for the Studio's words table, which keys a file by
// its inode as text, compared to the entry's as a number, as wordsBest
// compares them. It comes after the names (-E) and GUFI's tables, so the
// rows those added of the files it finds are dropped, and after xt was
// made this folder's: by start in -E, by a guarded walk's first
// --internal-copy before it (head).
func (x *exclusion) studioFiles(entries string) string {
	return x.files("words", "wordf", "tinode", "e.inode", entries) + " " + dropFound(entries)
}

// extFiles is files for a table of GUFI's external databases, which key a
// file by its inode as unsigned text and its mtime (inodeText). The first
// --external-copy begins with head.
func (x *exclusion) extFiles(from, match, inode, mtime, entries string) string {
	return x.files(from, match, inodeText(inode)+", CAST("+mtime+" AS INT64)", "("+inodeText("e.inode")+", e.mtime)", entries)
}

// WithoutExcluded is the query with its excluded words and phrases taken
// out, for the words embedded for a search by meaning: "-alarm" or "NOT
// alarm" would pull the query vector towards the word left out. A query
// without one is given back as it is.
func WithoutExcluded(raw string) string {
	s := JSTrim(raw)
	var b strings.Builder
	last, cut, pendingNot := 0, false, false
	for _, m := range searchTok.FindAllStringSubmatchIndex(s, -1) {
		_, negPhrase := group(s, m, 1)
		_, isPhrase := group(s, m, 2)
		w, _ := group(s, m, 4)
		_, negWord := group(s, m, 3)
		drop := false
		switch {
		case isPhrase:
			drop = negPhrase || pendingNot
			pendingNot = false
		case w == "NOT":
			drop, pendingNot = true, true
		case w == "OR" || w == "AND":
		default:
			drop = negWord || pendingNot
			pendingNot = false
		}
		if drop {
			b.WriteString(s[last:m[0]])
			last, cut = m[1], true
		}
	}
	if !cut {
		return raw
	}
	b.WriteString(s[last:])
	return JSTrim(wsSplit.ReplaceAllString(b.String(), " "))
}

// Excludes is whether the query leaves out the files holding a word
// (excludedOf).
func Excludes(raw string) bool { return excludedOf(ParseSearchQuery(raw)) != nil }

// ExcludedNumbers is the excluded words of the query that begin with a
// digit, where the query leaves files out: "-40" in "seal rated -40" may be
// meant as the number. A quoted "-40" is a phrase searched for, not left
// out.
func ExcludedNumbers(raw string) []string {
	x := excludedOf(ParseSearchQuery(raw))
	if x == nil {
		return nil
	}
	var out []string
	for _, n := range x.names {
		if r, _ := utf8.DecodeRuneInString(n.Text); !n.Phrase && unicode.IsDigit(r) && !slices.Contains(out, n.Text) {
			out = append(out, n.Text)
		}
	}
	return out
}
