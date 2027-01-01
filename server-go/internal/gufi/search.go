package gufi

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// This file ports the search grammar and the SQL builders of
// server/src/gufi.ts line by line; golden_test.go holds them to Node's
// output. Two JavaScript string rules are kept where the SQL depends on
// them: a string's length counts UTF-16 code units (jsLen), and \s is
// JavaScript's white space (jsSpace), wider than RE2's.

// jsSpace is JavaScript's \s.
const jsSpace = `\t\n\v\f\r \x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}`

// jsLen is a JavaScript string's length.
func jsLen(s string) int { return len(utf16.Encode([]rune(s))) }

// JSTrim is String.prototype.trim.
func JSTrim(s string) string {
	return strings.Trim(s, jsSpaceChars)
}

// q escapes a string literal for GUFI SQL.
func q(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

var stopwords = map[string]bool{}

func init() {
	for _, w := range strings.Fields("a an the and or of to in on for we our is are was be can how what when with up after do does it this that at by from as us you") {
		stopwords[w] = true
	}
}

// QueryItem is one term or phrase.
type QueryItem struct {
	Text   string `json:"text"`
	Phrase bool   `json:"phrase"`
	Prefix bool   `json:"prefix"`
	words  string
}

// fts is the item's text for full-text matching.
func (i QueryItem) fts() string {
	if i.words != "" {
		return i.words
	}
	return i.Text
}

// ftsWord is a bare word for full-text matching. Quotes and stars go, as in
// Text, but an apostrophe between two letters or digits stays: the indexed
// text was split there, so "O'Brien" must match the tokens "o" "brien",
// which "OBrien" (one token, "obrien") never does.
func ftsWord(w string) string {
	r := []rune(w)
	var b strings.Builder
	for i, c := range r {
		switch c {
		case '"', '*':
			continue
		case '\'':
			if i == 0 || i == len(r)-1 || !wordRune(r[i-1]) || !wordRune(r[i+1]) {
				continue
			}
		}
		b.WriteRune(c)
	}
	return b.String()
}

func wordRune(c rune) bool { return unicode.IsLetter(c) || unicode.IsNumber(c) }

// QueryGroup is one OR alternative: every item must match, no negative may.
type QueryGroup struct {
	Items     []QueryItem `json:"items"`
	Negatives []QueryItem `json:"negatives"`
}

// ParsedQuery is parseSearchQuery's result.
type ParsedQuery struct {
	Groups       []QueryGroup `json:"groups"`
	HasOperators bool         `json:"hasOperators"`
	Exact        bool         `json:"exact"`
}

var searchTok = regexp.MustCompile(`(-|NOT[` + jsSpace + `]+)?"([^"]*)"|(-)?([^` + jsSpace + `]+)`)
var quoteChars = regexp.MustCompile(`["'*]`)

// group returns submatch i and whether it took part in the match.
func group(s string, m []int, i int) (string, bool) {
	if m[2*i] < 0 {
		return "", false
	}
	return s[m[2*i]:m[2*i+1]], true
}

// ParseSearchQuery is parseSearchQuery: "quoted words" match as a phrase,
// OR between alternatives, -word or NOT word excludes, word* matches by
// prefix, everything else is a whole word that must be present.
func ParseSearchQuery(raw string) ParsedQuery {
	s := JSTrim(raw)
	type tok struct {
		text, words         string
		phrase, neg, prefix bool
		op                  string
	}
	var toks []tok
	hasOps, pendingNot := false, false
	for _, m := range searchTok.FindAllStringSubmatchIndex(s, -1) {
		if phrase, ok := group(s, m, 2); ok {
			t := JSTrim(strings.ReplaceAll(phrase, `"`, ""))
			_, neg := group(s, m, 1)
			if t != "" {
				toks = append(toks, tok{text: t, phrase: true, neg: neg || pendingNot})
				hasOps = true
			}
			pendingNot = false
			continue
		}
		w, _ := group(s, m, 4)
		_, neg := group(s, m, 3)
		if w == "OR" || w == "AND" {
			toks = append(toks, tok{text: w, op: w})
			hasOps = true
			continue
		}
		if w == "NOT" {
			pendingNot, hasOps = true, true
			continue
		}
		prefix := strings.HasSuffix(w, "*")
		fw := ftsWord(w)
		w = quoteChars.ReplaceAllString(w, "")
		if w == "" {
			continue
		}
		if neg || pendingNot || prefix {
			hasOps = true
		}
		toks = append(toks, tok{text: w, words: fw, neg: neg || pendingNot, prefix: prefix})
		pendingNot = false
	}
	groups := []QueryGroup{{Items: []QueryItem{}, Negatives: []QueryItem{}}}
	for _, t := range toks {
		if t.op == "OR" {
			groups = append(groups, QueryGroup{Items: []QueryItem{}, Negatives: []QueryItem{}})
			continue
		}
		if t.op == "AND" {
			continue
		}
		item := QueryItem{Text: t.text, Phrase: t.phrase, Prefix: t.prefix, words: t.words}
		g := &groups[len(groups)-1]
		if t.neg {
			g.Negatives = append(g.Negatives, item)
		} else {
			g.Items = append(g.Items, item)
		}
	}
	out := ParsedQuery{Groups: []QueryGroup{}, HasOperators: hasOps}
	for _, g := range groups {
		kept := []QueryItem{}
		for _, i := range g.Items {
			if i.Phrase || i.Prefix || !stopwords[strings.ToLower(i.Text)] {
				kept = append(kept, i)
			}
		}
		if len(kept) == 0 {
			kept = g.Items
		}
		if len(kept) > 8 {
			kept = kept[:8]
		}
		g.Items = kept
		if len(g.Items) > 0 || len(g.Negatives) > 0 {
			out.Groups = append(out.Groups, g)
		}
	}
	out.Exact = len(toks) == 1 && toks[0].phrase && !toks[0].neg
	return out
}

func ftsQuote(t string) string { return `"` + strings.ReplaceAll(t, `"`, "") + `"` }

// hasToken says whether fts5 finds a word in t: a letter or a digit. A
// symbol on its own ("&", "-", "/") is no word of any file's, and joined
// to other words with AND it makes the whole expression match nothing.
func hasToken(t string) bool { return strings.IndexFunc(t, wordRune) >= 0 }

// FtsExprFor is the fts5 MATCH expression for a parsed query, or "". A
// term with no letter or digit is left out: "supply & demand" finds the
// files with both words.
func FtsExprFor(p ParsedQuery) string {
	var parts []string
	for _, g := range p.Groups {
		var pos []string
		for _, i := range g.Items {
			if !hasToken(i.fts()) {
				continue
			}
			e := ftsQuote(i.fts())
			if i.Prefix {
				e += "*"
			}
			pos = append(pos, e)
		}
		if len(pos) == 0 {
			continue
		}
		e := pos[0]
		if len(pos) > 1 {
			e = "(" + strings.Join(pos, " AND ") + ")"
		}
		for _, n := range g.Negatives {
			e = "(" + e + " NOT " + ftsQuote(n.fts()) + ")"
		}
		parts = append(parts, e)
	}
	if len(parts) > 1 {
		return strings.Join(parts, " OR ")
	}
	if len(parts) == 1 {
		return parts[0]
	}
	return ""
}

// togetherTokens is how near the words searched stand to one another in a
// file for NearExprFor: about a sentence. A group holds at most eight
// (ParseSearchQuery).
const togetherTokens = 30

// NearExprFor is the fts5 MATCH expression of the files in which the
// words of a group of the query stand together: all of them within
// togetherTokens tokens, or a phrase of two words or more. "" where no
// group has two words: one word in a long file says nothing of a place.
// A term with no letter or digit is left out, as FtsExprFor leaves it.
func NearExprFor(p ParsedQuery) string {
	var parts []string
	for _, g := range p.Groups {
		var pos []string
		var one QueryItem
		for _, i := range g.Items {
			if !hasToken(i.fts()) {
				continue
			}
			e := ftsQuote(i.fts())
			if i.Prefix {
				e += "*"
			}
			pos, one = append(pos, e), i
		}
		var e string
		switch {
		case len(pos) > 1:
			e = fmt.Sprintf("NEAR(%s, %d)", strings.Join(pos, " "), togetherTokens)
		case len(pos) == 1 && one.Phrase && len(strings.Fields(one.fts())) > 1:
			e = pos[0]
		default:
			continue
		}
		for _, n := range g.Negatives {
			e = "(" + e + " NOT " + ftsQuote(n.fts()) + ")"
		}
		parts = append(parts, e)
	}
	return strings.Join(parts, " OR ")
}

// OneWordSearch says whether each group of the query that searches words
// searches one, other than the very common ones (stopwords, which a group
// keeps only where it has nothing else): the searches NearExprFor gives
// "" for that still have words. "the compressor" is one, as "the" is
// dropped; "pump OR fan" is one; "pump OR seal leakage" is not.
func OneWordSearch(p ParsedQuery) bool {
	n := 0
	for _, g := range p.Groups {
		var pos []QueryItem
		for _, i := range g.Items {
			if hasToken(i.fts()) {
				pos = append(pos, i)
			}
		}
		if len(pos) == 0 {
			continue
		}
		one := pos[0]
		if len(pos) > 1 || one.Phrase && len(strings.Fields(one.fts())) > 1 || stopwords[strings.ToLower(one.Text)] {
			return false
		}
		n++
	}
	return n > 0
}

var bareWord = regexp.MustCompile(`^[\p{L}\p{N}_]+$`)
var ftsKeyword = regexp.MustCompile(`^(AND|OR|NOT|NEAR)$`)

// FtsExprBare is the same expression with every term a bareword, for
// gufi_vt; ok is false when a term is more than letters, digits and
// underscores, or nothing positive remains.
func FtsExprBare(query string) (string, bool) {
	bare := func(t string) (string, bool) {
		s := strings.ReplaceAll(t, `"`, "")
		if !bareWord.MatchString(s) {
			return "", false
		}
		if ftsKeyword.MatchString(s) {
			return strings.ToLower(s), true
		}
		return s, true
	}
	var parts []string
	for _, g := range ParseSearchQuery(query).Groups {
		var pos []string
		for _, i := range g.Items {
			b, ok := bare(i.fts())
			if !ok {
				return "", false
			}
			if i.Prefix {
				b += "*"
			}
			pos = append(pos, b)
		}
		if len(pos) == 0 {
			continue
		}
		e := pos[0]
		if len(pos) > 1 {
			e = "(" + strings.Join(pos, " AND ") + ")"
		}
		for _, n := range g.Negatives {
			b, ok := bare(n.fts())
			if !ok {
				return "", false
			}
			e = "(" + e + " NOT " + b + ")"
		}
		parts = append(parts, e)
	}
	if len(parts) == 0 {
		return "", false
	}
	return strings.Join(parts, " OR "), true
}

// walkEntries reads the rows of GUFI's vrpentries, a folder's own entries
// and those it rolled up, with only the columns the walk uses. vrpentries
// joins every summary and entry column through two nested views and a
// UNION, and preparing it in each folder took longer than the search
// itself. It needs summary.isrolledup, which GUFI 0.8.0 added.
var walkEntries = entriesView("name", "inode", "size", "mtime")

func entriesView(cols ...string) string {
	return "SELECT s.name AS sname, s.isrolledup AS sroll, e." + strings.Join(cols, ", e.") + " FROM summary s, entries e WHERE s.isroot == 1 " +
		"UNION ALL SELECT s.name, s.isrolledup, r." + strings.Join(cols, ", r.") + " FROM pentries_rollup r JOIN summary s ON s.inode == r.pinode"
}

// walkFiles is walkEntries as a TEMP view each walk thread makes once (-I).
// gufi_query compiles every statement again in every folder; the view's
// text is parsed once, where the subquery was parsed at each use. Its
// LIMIT -1 keeps SQLite from flattening the UNION ALL into each query with
// an ORDER BY ... LIMIT or a join, which compiles a sorted merge of both
// arms in every folder; the view runs as one subquery instead.
const walkFiles = "walk_files"

// PassageChars is how much of a passage a search by meaning shows.
const PassageChars = 200

var chunkSnippet = func() string {
	flat := `replace(replace(g.ctext, char(10), ' '), char(13), ' ')`
	return fmt.Sprintf(`CASE WHEN g.seq > 0 AND instr(%[1]s, ' ') > 0 THEN substr(%[1]s, instr(%[1]s, ' ') + 1, %[2]d) ELSE substr(%[1]s, 1, %[2]d) END`, flat, PassageChars)
}()

// filePath is an entry's path as the walk's rows give it; foundHere is
// whether the walk found that file in this folder so far, by any kind,
// and may still show it (trimNow): a mark alone (kind 'u') is not a find.
const (
	filePath  = "rpath(e.sname, e.sroll)||'/'||e.name"
	foundHere = filePath + " IN (SELECT p FROM t WHERE k <> 'w' AND k <> 'u')"
)

// filePassages is the passages rows (kind 'w', WalkLimits.Passages) of
// files: of measured, one row per chunk with its distance d, path p,
// name n, passage x, file f and order o, each file's nearest twice
// passages, and with each row the count of the file's chunks measured (s)
// and the model's tag (m), so the last statement tells a file all of whose
// chunks were sent.
func filePassages(measured string, tag, passages int) string {
	return filePassagesCounted(measured, "count(*) OVER (PARTITION BY f)", tag, passages)
}

// filePassagesCounted is filePassages with the count of each file's chunks
// measured as count gives it.
func filePassagesCounted(measured, count string, tag, passages int) string {
	return fmt.Sprintf("INSERT INTO t SELECT 'w', d, p, n, c, %d, x FROM (SELECT d, p, n, x, %s AS c, row_number() OVER (PARTITION BY f ORDER BY d, o) AS rn FROM (%s)) WHERE rn <= %d;", tag, count, measured, 2*passages)
}

// knnMax is the most rows vec0 gives a nearest search (its k).
const knnMax = 4096

// PassageSnippet ends a passage cut at its full width at its last whole
// word, marked as continuing.
func PassageSnippet(s string) string {
	if utf8.RuneCountInString(s) < PassageChars {
		return s
	}
	u := utf16.Encode([]rune(s))
	end := -1
	for i := len(u) - 1; i >= 0; i-- {
		if u[i] == ' ' {
			end = i
			break
		}
	}
	if end > PassageChars/2 {
		return strings.TrimRightFunc(string(utf16.Decode(u[:end])), func(r rune) bool { return strings.ContainsRune(jsSpaceChars, r) }) + " …"
	}
	return s
}

const jsSpaceChars = "\t\n\v\f\r \u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff"

// FtsSQL is full-text search's per-directory SQL for an fts5 expression,
// after WordsInit.
func FtsSQL(expr string, limit int) string {
	return WordsBest("", "", expr, limit)
}

// NamesSQL is name search's per-directory SQL, or "" when the query names
// nothing.
func NamesSQL(queryText string, limit int) string {
	p := ParseSearchQuery(queryText)
	where := NameWhere(p)
	if where == "0" {
		return ""
	}
	return fmt.Sprintf("SELECT rpath(sname, sroll)||'/'||name, name, size, mtime FROM vrpentries WHERE %s ORDER BY %s, name LIMIT %d;", where, NameRank(p), limit)
}

var likeMeta = regexp.MustCompile(`[%_]`)

// NameRank orders name matches: 0 when the name is the query, 1 when it
// starts with its first word, 2 otherwise.
func NameRank(p ParsedQuery) string {
	var first []QueryItem
	for _, g := range p.Groups {
		if len(g.Items) > 0 {
			first = g.Items
			break
		}
	}
	clean := func(t string) string { return likeMeta.ReplaceAllString(t, "") }
	texts := make([]string, len(first))
	for i, it := range first {
		texts[i] = it.Text
	}
	whole := clean(strings.Join(texts, " "))
	lead := ""
	if len(first) > 0 {
		lead = clean(first[0].Text)
	}
	if whole == "" {
		return "2"
	}
	return fmt.Sprintf("CASE WHEN %s OR %s THEN 0 WHEN %s THEN 1 ELSE 2 END", likeOver("name", whole, ""), likeOver("name", whole+".%", ""), likeOver("name", lead+"%", ""))
}

// NameClause is a filename clause for one term.
func NameClause(term string) string { return likeClause("name", term) }

// likeClause matches a term by substring, except that a term of three
// characters or fewer must start a word.
func likeClause(col, term string) string {
	t := strings.ReplaceAll(term, "%", "")
	if strings.ReplaceAll(t, "_", "") == "" {
		return "0"
	}
	if strings.Contains(t, "_") {
		esc := strings.ReplaceAll(strings.ReplaceAll(t, `\`, `\\`), "_", `\_`)
		return likeOver(col, "%"+esc+"%", likeEscape)
	}
	if jsLen(t) > 3 {
		return likeOver(col, "%"+t+"%", "")
	}
	starts := []string{"", " ", "-", "_", ".", "(", "[", ","}
	if col != "name" {
		starts = append(starts, "/")
	}
	ors := make([]string, len(starts))
	for i, sep := range starts {
		pre := ""
		if sep != "" {
			pre = "%" + sep
		}
		if sep == "_" {
			// LIKE reads a bare "_" as any one character.
			ors[i] = likeOver(col, `%\_`+strings.ReplaceAll(t, `\`, `\\`)+"%", likeEscape)
			continue
		}
		ors[i] = likeOver(col, pre+t+"%", "")
	}
	return "(" + strings.Join(ors, " OR ") + ")"
}

const likeEscape = ` ESCAPE '\'`

// likeOver is col LIKE pattern, matched as a person reads a name: a letter
// in either case, in a name kept precomposed (NFC) or decomposed (NFD), as
// macOS and files from it often keep them. SQLite's LIKE folds ASCII
// letters alone and compares the rest byte for byte, and GUFI's SQLite has
// no ICU, so a pattern with other characters is tried in both forms
// (foldedLike). escape is "" or likeEscape. An ASCII pattern costs nothing
// more; another costs a second LIKE where its two forms differ, and a
// replace() of the column for each distinct non-ASCII letter in it that
// has a case.
func likeOver(col, pattern, escape string) string {
	if isASCII(pattern) {
		return col + " LIKE " + q(pattern) + escape
	}
	nfc, nfd := norm.NFC.String(pattern), norm.NFD.String(pattern)
	c := foldedLike(col, nfc, escape)
	if nfd == nfc {
		return c
	}
	return "(" + c + " OR " + foldedLike(col, nfd, escape) + ")"
}

// foldedLike is col LIKE pattern with the pattern's non-ASCII letters
// lowered and their capitals in the column replaced by them.
func foldedLike(col, pattern, escape string) string {
	var b strings.Builder
	seen := map[rune]bool{}
	for _, r := range pattern {
		lo, up, ok := casePair(r)
		if !ok {
			b.WriteRune(r)
			continue
		}
		b.WriteRune(lo)
		if !seen[up] {
			seen[up] = true
			col = "replace(" + col + ", " + q(string(up)) + ", " + q(string(lo)) + ")"
		}
	}
	return col + " LIKE " + q(b.String()) + escape
}

// casePair is a non-ASCII letter's lower and upper case where each is one
// character that maps back to the other: not ß (its capital is SS) or the
// final sigma (its capital lowers to σ). server/src/gufi.ts reads the same
// pairs from JavaScript's toLowerCase and toUpperCase.
func casePair(r rune) (lo, up rune, ok bool) {
	if r < utf8.RuneSelf {
		return r, r, false
	}
	lo, up = unicode.ToLower(r), unicode.ToUpper(r)
	return lo, up, lo != up && unicode.ToLower(up) == lo && unicode.ToUpper(lo) == up
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func whereOver(col string, p ParsedQuery) string {
	var groups []string
	for _, g := range p.Groups {
		var cs []string
		for _, i := range g.Items {
			if c := likeClause(col, i.Text); c != "0" {
				cs = append(cs, c)
			}
		}
		if len(cs) == 0 {
			continue
		}
		if len(cs) > 1 {
			groups = append(groups, "("+strings.Join(cs, " AND ")+")")
		} else {
			groups = append(groups, cs[0])
		}
	}
	if len(groups) == 0 {
		return "0"
	}
	return strings.Join(groups, " OR ")
}

// NameWhere is the WHERE clause of a name search.
func NameWhere(p ParsedQuery) string { return whereOver("name", p) }

var acronym = regexp.MustCompile(`^[A-Z0-9][A-Z0-9-]{0,7}$`)
var digit = regexp.MustCompile(`\d`)

// WantsSemantic is whether meaning hits belong in a blend: for a question
// or a topic, not for an identifier, an acronym, a quoted phrase or a
// query with operators.
func WantsSemantic(raw string) bool {
	p := ParseSearchQuery(raw)
	if p.HasOperators || p.Exact {
		return false
	}
	var words []string
	for _, g := range p.Groups {
		for _, i := range g.Items {
			words = append(words, i.Text)
		}
	}
	if len(words) == 1 {
		w := words[0]
		if jsLen(w) <= 3 || acronym.MatchString(w) || digit.MatchString(w) {
			return false
		}
	}
	return len(words) > 0
}

// relDirSQL is a directory's path below the root it was reached from.
func relDirSQL(roots []string, rp string) string {
	if rp == "" {
		rp = "rpath(sname, sroll)"
	}
	n := utf8.RuneCountInString
	if len(roots) == 1 {
		return fmt.Sprintf("substr(%s, %d)", rp, n(roots[0])+2)
	}
	whens := make([]string, len(roots))
	for i, r := range roots {
		whens[i] = fmt.Sprintf("WHEN substr(%s, 1, %d) = %s THEN substr(%s, %d)", rp, n(r), q(r), rp, n(r)+2)
	}
	return fmt.Sprintf("CASE %s ELSE %s END", strings.Join(whens, " "), rp)
}

// RefineSpec is a refined search: names and paths from Name, words and
// meaning from Text, Match "any" or "all".
type RefineSpec struct {
	Name  string `json:"name"`
	Text  string `json:"text"`
	Match string `json:"match"`
}

type nameTok struct {
	Kind string `json:"kind"` // glob or word
	Text string `json:"text"`
	Neg  bool   `json:"neg"`
}

var nameFilterTok = regexp.MustCompile(`(-)?"([^"]*)"|([^` + jsSpace + `]+)`)
var globChars = regexp.MustCompile(`[*?]`)

// ParseNameFilter is the name field as OR-separated groups of tokens.
func ParseNameFilter(raw string) [][]nameTok {
	groups := [][]nameTok{{}}
	neg := false
	s := JSTrim(raw)
	for _, m := range nameFilterTok.FindAllStringSubmatchIndex(s, -1) {
		if quoted, ok := group(s, m, 2); ok {
			_, minus := group(s, m, 1)
			if t := JSTrim(quoted); t != "" {
				groups[len(groups)-1] = append(groups[len(groups)-1], nameTok{Kind: "word", Text: t, Neg: neg || minus})
			}
			neg = false
			continue
		}
		t, _ := group(s, m, 3)
		switch t {
		case "OR":
			groups = append(groups, []nameTok{})
			neg = false
			continue
		case "AND":
			continue
		case "NOT":
			neg = true
			continue
		}
		dash := strings.HasPrefix(t, "-") && jsLen(t) > 1
		n := neg || dash
		if dash {
			t = t[1:]
		}
		neg = false
		kind := "word"
		if globChars.MatchString(t) {
			kind = "glob"
		}
		groups[len(groups)-1] = append(groups[len(groups)-1], nameTok{Kind: kind, Text: t, Neg: n})
	}
	out := [][]nameTok{}
	for _, g := range groups {
		if len(g) > 0 {
			out = append(out, g)
		}
	}
	return out
}

var globEscape = regexp.MustCompile(`[\\%_]`)

func globLike(glob string) string {
	s := globEscape.ReplaceAllStringFunc(glob, func(c string) string { return `\` + c })
	return strings.ReplaceAll(strings.ReplaceAll(s, "*", "%"), "?", "_")
}

// nameFilterSQL is the name field as SQL over one table alias's entries.
func nameFilterSQL(groups [][]nameTok, roots []string, pre, words, use string) string {
	name := pre + "name"
	rel := relDirSQL(roots, fmt.Sprintf("rpath(%ssname, %ssroll)", pre, pre))
	one := func(t nameTok) string {
		if t.Kind == "glob" {
			col := name
			if strings.Contains(t.Text, "/") {
				col = fmt.Sprintf("ltrim(%s||'/'||%s, '/')", rel, name)
			}
			return likeOver(col, globLike(t.Text), likeEscape)
		}
		n := likeClause(name, t.Text)
		if words == "name" {
			return n
		}
		return fmt.Sprintf("(%s OR %s)", n, likeClause(rel, t.Text))
	}
	var sql []string
	for _, g := range groups {
		var pos, negs []string
		for _, t := range g {
			c := one(t)
			if c == "0" {
				continue
			}
			if t.Neg {
				negs = append(negs, c)
			} else {
				pos = append(pos, c)
			}
		}
		if len(pos) == 0 && use == "list" {
			continue
		}
		if len(pos) == 0 && len(negs) == 0 {
			continue
		}
		parts := pos
		if len(parts) == 0 {
			parts = []string{"1"}
		}
		for _, c := range negs {
			parts = append(parts, "NOT "+c)
		}
		if len(parts) > 1 {
			sql = append(sql, "("+strings.Join(parts, " AND ")+")")
		} else {
			sql = append(sql, parts[0])
		}
	}
	if len(sql) == 0 {
		return "0"
	}
	return strings.Join(sql, " OR ")
}

// WalkLimits is gufi.ts's WalkLimits.
type WalkLimits struct {
	Names         int     `json:"names"`
	Paths         int     `json:"paths"`
	Words         int     `json:"words"`
	WordsPerDir   int     `json:"wordsPerDir"`
	Vectors       int     `json:"vectors"`
	VectorsPerDir int     `json:"vectorsPerDir"`
	StudioText    bool    `json:"studioText"`
	StudioVectors bool    `json:"studioVectors"`
	External      *string `json:"external"`
	DirectEntries bool    `json:"directEntries,omitempty"`
	// Guard: the index keeps text or vectors in external databases in some
	// folders and the Studio's own tables in others, so each statement
	// that reads words or gvec runs as an --internal-copy (GUFI 0.8.1 and
	// later) after a test that the folder has its tables: a folder without
	// them is passed over, not failed (GuardedTables).
	Guard bool `json:"guard,omitempty"`
	// CommonOnly: the external databases hold GUFI's common schema alone,
	// so the walk sends nothing for the Studio's earlier one
	// (ext_bm25_by_file, ext_vectors_by_file).
	CommonOnly bool `json:"commonOnly,omitempty"`
	// KnownOnly: the walk does not mark the files whose meaning is not
	// known (unknown.go), for a command line that is too long with it.
	KnownOnly bool `json:"knownOnly,omitempty"`
	// Passages: above 1, the walk also sends what the Studio chooses up
	// to that many quotes of each kept file from (quotesql.go): its
	// nearest chunks by meaning, the stretches of its text with the words
	// searched, and what is known of its text, as rows of kind 'q'
	// (KindPassage) that rank nothing. Each folder reads them for each
	// file it found (rows of kind 'w', in the walk alone). The files found
	// and their order are as without. 0 or 1: the walk is as it was.
	Passages int `json:"passages,omitempty"`
	// PassageFiles: with Passages, only the files this many places from
	// the top by the walk's fused score bring passages; 0 is all.
	PassageFiles int `json:"passageFiles,omitempty"`
	// Labels: only files of this set are found (labels.go). nil is every
	// file, and the walk is as it was.
	Labels *LabelSet `json:"-"`
}

// GuardedTables are the tests an --internal-copy statement of a guarded
// walk runs first: the folder's db.db (GUFI's tree) has the Studio's
// words table, and its gvec, gchunks and gvecmodel.
const (
	HasWordsSQL = "SELECT 1 FROM tree.sqlite_master WHERE name = 'words';"
	HasGvecSQL  = "SELECT 1 FROM (SELECT count(DISTINCT name) AS n FROM tree.sqlite_master WHERE name IN ('gvec', 'gchunks', 'gvecmodel')) WHERE n = 3;"
	// HasStudioVectorsSQL tests a folder for the endpoint models' vectors,
	// which the meaning pass writes beside gvec (embed/studiovectors.go). A
	// guarded walk reads them only where the table is; an older GUFI fails
	// that statement alone, as it does for gvec.
	HasStudioVectorsSQL = "SELECT 1 FROM tree.sqlite_master WHERE name = 'studio_vectors';"
)

// QueryVector is a query embedding for the models a LIKE pattern names.
type QueryVector struct {
	Pattern string `json:"pattern"`
	Hex     string `json:"hex"`
	// K, when positive, is this model's own vector limit for a directory,
	// and makes it a rank of its own in the final reciprocal rank fusion:
	// a model that ranks well with a smaller K does not spend another
	// model's budget of rows, and distances from different models are
	// never compared, only their ranks. Zero keeps the walk's shared
	// vector limit, for the patterns of one model (the ONNX model's
	// truncations, say) that must fuse as one kind.
	K int `json:"k,omitempty"`
}

// RRFK is reciprocal rank fusion's constant.
const RRFK = 60

// filesGate is the -S that skips -E in a folder with no files of its own.
const filesGate = "SELECT '' WHERE EXISTS (SELECT 1 FROM " + walkFiles + ");"

// labelGate is filesGate for a walk limited to labels: a folder known to
// hold files may hold none that carry one, so Ungated keeps it.
const labelGate = "SELECT '' WHERE EXISTS (SELECT 1 FROM " + labelFiles + ");"

// Ungated is stages without the files gate, for a walk over folders known
// to hold files, where it would pass everywhere.
func Ungated(stages []string) []string {
	for i := 0; i+3 < len(stages); i++ {
		if stages[i] == "-a" && stages[i+1] == "0" && stages[i+2] == "-S" && stages[i+3] == filesGate {
			return append(append(append([]string{}, stages[:i]...), "-a", "1"), stages[i+4:]...)
		}
	}
	return stages
}

// OnePassStages is onePassStages: the stages of one gufi_query walk that
// finds names, folder paths, words and meaning in each directory, trims
// each kind as it goes, and fuses them at the end. nil when the query
// names nothing.
func OnePassStages(queryText string, lim WalkLimits, roots []string, vectors []QueryVector, refine *RefineSpec) []string {
	parsed := ParseSearchQuery(queryText)
	relDir := relDirSQL(roots, "")
	var nWhere, pWhere, expr, rank string
	// near: where the words searched stand together in a file whose
	// meaning is not known (unknown.go); "" for a refined search. every:
	// a search of single words (OneWordSearch), whose files found by
	// words are all marked.
	var near string
	var every bool
	// anyExpr and terms: what the passages' stretches find and are
	// weighed by (quotesql.go).
	var anyExpr string
	terms := StretchTerms(queryText)
	var filter func(pre string) string
	// x: what an excluded word leaves out (exclude.go); nil for a
	// refined search, which has its own filter, or one without.
	var x *exclusion
	var signed []string
	if refine != nil {
		groups := ParseNameFilter(refine.Name)
		text := JSTrim(refine.Text)
		both := refine.Match == "all" && len(groups) > 0 && text != ""
		nWhere, pWhere = "0", "0"
		if !both && lim.Names > 0 {
			nWhere = nameFilterSQL(groups, roots, "", "name", "list")
		}
		if !both && lim.Paths > 0 {
			pWhere = nameFilterSQL(groups, roots, "", "either", "list")
		}
		if lim.Words > 0 {
			expr, anyExpr = text, text
		}
		terms = StretchTerms(text)
		var ws []string
		if len(groups) > 0 {
			for _, t := range groups[0] {
				if t.Kind == "word" && !t.Neg {
					ws = append(ws, t.Text)
				}
			}
		}
		rank = NameRank(ParseSearchQuery(strings.Join(ws, " ")))
		if both {
			f := func(pre string) string { return nameFilterSQL(groups, roots, pre, "either", "filter") }
			if f("") != "0" {
				filter = f
			}
		}
	} else {
		nWhere, pWhere = "0", "0"
		if lim.Names > 0 {
			nWhere = NameWhere(parsed)
		}
		if lim.Paths > 0 {
			pWhere = whereOver(relDir, parsed)
		}
		if lim.Words > 0 {
			expr, anyExpr, near = FtsExprFor(parsed), AnyWordsExpr(parsed), NearExprFor(parsed)
			signed = signedNumbers(parsed)
			every = near == "" && OneWordSearch(parsed)
		}
		rank = NameRank(parsed)
		if x = excludedOf(parsed); x != nil {
			filter = x.filter
		}
	}
	if lim.Labels != nil && filter == nil {
		// The files come from labelFiles; a filter that keeps them all
		// has each statement choose its rows among those files' alone.
		filter = func(string) string { return "1" }
	}
	and := func(pre string) string {
		if filter == nil {
			return ""
		}
		return " AND (" + filter(pre) + ")"
	}
	vecs := vectors
	if lim.Vectors <= 0 {
		vecs = nil
	}
	combined, per := splitVectors(vecs)
	studioWords := lim.StudioText && expr != ""
	studioVecs := lim.StudioVectors && len(combined) > 0
	// studioModels: the library's own endpoint-model vectors, which rank
	// per model like the external databases' (one statement each, below).
	// They are read even where the offline model's shared vector is not
	// here, so a deployment whose queries are all endpoint embeddings still
	// walks its folders.
	studioModels := lim.StudioVectors && len(per) > 0
	external := ""
	if lim.External != nil && *lim.External != "" && (expr != "" || len(vecs) > 0) {
		external = *lim.External
	}
	if nWhere == "0" && pWhere == "0" && !studioWords && !studioVecs && !studioModels && external == "" {
		return nil
	}
	// studioU and extU: the walk marks the files found by words whose
	// meaning is not known, or for a search of one word all of them
	// (unknown.go), in the Studio's tables and in GUFI's common ones;
	// perDir is the most passages of a folder the meaning side reads
	// there.
	if lim.KnownOnly {
		near, every = "", false
	}
	mk := mark{near, every}
	studioU := mk.on() && studioWords && (studioVecs || studioModels)
	extU := mk.on() && external != "" && expr != "" && len(vecs) > 0
	perDir := func(shared bool) int {
		n := 0
		if shared {
			n = lim.VectorsPerDir
		}
		for _, m := range per {
			if n == 0 || m.k < n {
				n = m.k
			}
		}
		return n
	}
	unk := studioU || extU
	const cols = "k TEXT, r REAL, p TEXT, n TEXT, s INT64, m INT64, x TEXT"
	const rp = "rpath(sname, sroll)||'/'||name"
	entries := "vrpentries"
	if lim.DirectEntries {
		entries = walkFiles
	}
	files := entries
	if lim.Labels != nil {
		entries = labelFiles
	}
	vh := lim.Vectors * 3
	held := fmt.Sprintf("CASE k WHEN 'n' THEN %d WHEN 'p' THEN %d WHEN 'f' THEN %d WHEN 'v' THEN %d%s ELSE %d END", lim.Names, lim.Paths, lim.Words, vh, heldCases(per), vh)
	if len(per) == 0 {
		// No per-model ranks: keep the plan exactly as before.
		held = fmt.Sprintf("CASE k WHEN 'n' THEN %d WHEN 'p' THEN %d WHEN 'f' THEN %d ELSE %d END", lim.Names, lim.Paths, lim.Words, vh)
	}
	// Trimming in every folder costs a big tree more than the rows it drops,
	// so the trim waits until t holds 4x what is kept (a LIMIT of 0 skips
	// its subquery), which still bounds t.
	keep := lim.Names + lim.Paths + lim.Words + vh
	for _, m := range per {
		keep += m.k * 3
	}
	// wh is the passages rows (kind 'w', Passages) a thread may hold: twice
	// the passages of each row held. A file's passages and its mark (kind
	// 'u') stay as long as a row of it that ranks does, whatever their
	// distance, so a file the walk keeps keeps them all.
	wh := 0
	if lim.Passages > 1 && (studioVecs || studioModels || studioWords || (lim.External != nil && *lim.External != "" && (len(vecs) > 0 || expr != ""))) {
		wh = 2 * lim.Passages * keep
	}
	trimmed := fmt.Sprintf("SELECT rowid FROM (SELECT rowid, k, row_number() OVER (PARTITION BY k ORDER BY r, p) AS rn FROM t) WHERE rn > %s", held)
	if unk {
		ranks := "(SELECT rowid, k, p, row_number() OVER (PARTITION BY k ORDER BY r, p) AS rn FROM t WHERE k <> 'u')"
		trimmed = fmt.Sprintf("SELECT rowid FROM %[1]s WHERE rn > %[2]s UNION ALL SELECT rowid FROM t WHERE k = 'u' AND p NOT IN (SELECT p FROM %[1]s WHERE rn <= %[2]s)", ranks, held)
	}
	E := []string{fmt.Sprintf("DELETE FROM t WHERE rowid IN (%s LIMIT CASE WHEN (SELECT count(*) FROM t) > %d THEN -1 ELSE 0 END);", trimmed, 4*keep)}
	if wh > 0 {
		// Here each folder keeps the files that may be in the answer
		// (trimNow); this drops the passages and marks of the others.
		E = []string{fmt.Sprintf("DELETE FROM t WHERE (SELECT count(*) FROM t) > %d AND CASE WHEN k IN ('w', 'u') THEN p NOT IN (SELECT p FROM %[2]s) ELSE (k, p) NOT IN %[2]s END;", 4*(keep+wh), bestView)}
	}
	// perVec is a model's query vector in a statement, read from the table
	// qm, where it is written once: several statements measure with it, and
	// Windows starts gufi_query with a command line of at most 32,767
	// characters, of which a vector of 1,536 dimensions is 12,288.
	perVec := func(m modelVector) string {
		return "(SELECT qe FROM qm WHERE k = " + q(m.kind) + ")"
	}
	if x != nil {
		// The folder's files that an excluded word leaves out: GUFI's
		// tables give theirs in the first statement that reads each
		// (commonExternal), this adds those left out by their names,
		// and the Studio's words give theirs below.
		E = append(E, x.start(entries, lim.Guard))
	}
	names, paths := "", ""
	// left: the condition that leaves out the names and paths of the
	// files an excluded word leaves out.
	left := ""
	if x != nil {
		left = " AND " + x.filter("")
	}
	if nWhere != "0" {
		where := nWhere
		if left != "" {
			where = "(" + nWhere + ")" + left
		}
		names = fmt.Sprintf("SELECT * FROM (SELECT 'n', %s, %s, name, size, mtime, '' FROM %s WHERE %s ORDER BY 2, 3 LIMIT %d)", rank, rp, entries, where, lim.Names)
	}
	if pWhere != "0" {
		not := left
		if nWhere != "0" {
			not = " AND NOT (" + nWhere + ")" + left
		}
		paths = fmt.Sprintf("SELECT * FROM (SELECT 'p', length(%s), %s, name, size, mtime, '' FROM %s WHERE (%s)%s ORDER BY 2, 3 LIMIT %d)", relDir, rp, entries, pWhere, not, lim.Paths)
	}
	if names != "" || paths != "" {
		var sel []string
		for _, x := range []string{names, paths} {
			if x != "" {
				sel = append(sel, x)
			}
		}
		E = append(E, "INSERT INTO t "+strings.Join(sel, " UNION ALL ")+";")
	}
	// guarded are the --internal-copy pairs of a guarded walk: the Studio's
	// tables are read where a folder has them.
	var guarded []string
	if x != nil && lim.Guard {
		// The statements here read xt where the folder has the
		// Studio's tables, words or not, before -E: it is made this
		// folder's first, with its names, in every folder.
		guarded = append(guarded, "--internal-copy", "SELECT 1;", x.head(entries))
	}
	own := func(test, stmt string) {
		if lim.Guard {
			guarded = append(guarded, "--internal-copy", test, stmt)
		} else {
			E = append(E, stmt)
		}
	}
	if x != nil && lim.StudioText {
		// After the names, which a folder without words keeps, as before.
		own(HasWordsSQL, x.studioFiles(entries))
	}
	if studioWords {
		own(HasWordsSQL, bestWords("words", "words", "wordf", 2, "CAST(tinode AS TEXT)", "", expr, signed, lim.WordsPerDir, and, entries))
		if wh > 0 {
			// Passages: the facts of each file's text found here so far, and
			// the stretches of it that hold the words searched, so its
			// passages reach past its chunks and come from files with none
			// (quotesql.go). Before the statements that fail in a folder
			// with no chunks.
			own(HasWordsSQL, trimNow+" INSERT INTO t SELECT * FROM "+stretchView+";")
		}
	}
	var ext []string
	if external != "" && !lim.CommonOnly && (expr != "" || x != nil) {
		// The earlier schema's text, a row for each file: what it
		// leaves out, then its best files, in one argument.
		var st []string
		if x != nil {
			st = append(st, x.extFiles("extdb.ext_bm25_by_file", "ext_bm25_by_file", "binode", "bmtime", entries))
		}
		if expr != "" {
			st = append(st, bestWords("extdb.ext_bm25_by_file", "ext_bm25_by_file", "ext_bm25_by_file", -1, InodeText("binode"), "CAST(bmtime AS INT64)", expr, signed, lim.WordsPerDir, and, entries))
		}
		ext = append(ext, strings.Join(st, " "))
	}
	patternRestrict := ""
	if len(per) > 0 {
		patternRestrict = inPatterns(combined)
	}
	if external != "" && len(combined) > 0 && !lim.CommonOnly {
		ext = append(ext, "INSERT INTO t SELECT 'v', sqrt(2.0 * vec_distance_cosine(substr(x.embedding, 1, 1536), qv.qe)), rpath(e.sname, e.sroll)||'/'||e.name, e.name, e.size, e.mtime, "+
			fmt.Sprintf("replace(replace(substr(x.chunk_content, 1, %d), char(10), ' '), char(13), ' ') ", PassageChars)+
			"FROM extdb.ext_vectors_by_file x JOIN qv ON x.vector_model_name LIKE qv.pat "+patternRestrict+
			"JOIN "+entries+" e ON "+InodeJoin("x.vinode", "x.vmtime", "e.inode", "e.mtime")+" "+
			fmt.Sprintf("WHERE length(x.embedding) >= 1536%s ORDER BY 2, 3 LIMIT %d;", and("e."), lim.VectorsPerDir))
	}
	if external != "" && !lim.CommonOnly {
		// A model has one name, exactly: its vectors are named by it, so
		// equality (not LIKE) keeps a name's wildcards and SQLite's
		// case-folding from matching another model's vectors.
		for _, m := range per {
			w := len(m.qv.Hex) / 2
			ext = append(ext, fmt.Sprintf("INSERT INTO t SELECT %s, sqrt(2.0 * vec_distance_cosine(substr(x.embedding, 1, %d), %s)), rpath(e.sname, e.sroll)||'/'||e.name, e.name, e.size, e.mtime, ", q(m.kind), w, perVec(m))+
				fmt.Sprintf("replace(replace(substr(x.chunk_content, 1, %d), char(10), ' '), char(13), ' ') ", PassageChars)+
				"FROM extdb.ext_vectors_by_file x JOIN "+entries+" e ON "+InodeJoin("x.vinode", "x.vmtime", "e.inode", "e.mtime")+" "+
				fmt.Sprintf("WHERE x.vector_model_name = %s AND length(x.embedding) >= %d%s ORDER BY 2, 3 LIMIT %d;", q(m.qv.Pattern), w, and("e."), m.k))
		}
	}
	extMark := mark{}
	if extU {
		extMark = mk
	}
	// marks are the Studio's tables' (studioUnknown). They ask whether a
	// file's meaning was measured, which its rows in t tell: after the
	// nearest of every model, and before the first trimNow, which drops
	// rows. later are the passages, which follow them, each with its test.
	marks := ""
	if studioU {
		marks = studioUnknown(entries, mk, perDir(studioVecs), wh > 0)
	}
	var later [][2]string
	common := commonExternal(external, expr, signed, x, extMark, perDir(len(combined) > 0), combined, per, perVec, lim, and, entries)
	if studioVecs {
		// A folder with no passages has no gvec, where the long statement
		// below fails after it is parsed; this one fails there first. A
		// guarded walk tests for gvec instead and passes the folder over.
		if !lim.Guard {
			E = append(E, "SELECT 1 FROM gvec LIMIT 0;")
		}
		const qe = "(SELECT qe FROM qv WHERE (SELECT model FROM gvecmodel LIMIT 1) LIKE pat LIMIT 1)"
		if filter != nil {
			// vec0 searches the kept files' passages alone, so the others take
			// none of the places. Its MATCH refuses NULL, which qe is where
			// the folder's model has no query vector here: a zero vector
			// stands in and no row is kept, as an error here would stop the
			// statements after this one.
			own(HasGvecSQL, "INSERT INTO t SELECT 'v', k.distance, rpath(e.sname, e.sroll)||'/'||e.name, e.name, e.size, e.mtime, "+
				chunkSnippet+" "+
				fmt.Sprintf("FROM (SELECT cid, distance FROM gvec WHERE fp384 MATCH coalesce(%s, zeroblob(1536)) ", qe)+
				fmt.Sprintf("AND cid IN (SELECT g.cid FROM gchunks g WHERE g.tinode IN (SELECT e.inode FROM %s e WHERE %s)) ORDER BY distance LIMIT %d) k ", entries, filter("e."), lim.VectorsPerDir)+
				fmt.Sprintf("CROSS JOIN gchunks g ON g.cid = k.cid CROSS JOIN %s e ON e.inode = g.tinode WHERE %s IS NOT NULL AND (%s) ORDER BY 2, 3 LIMIT %d;", entries, qe, filter("e."), lim.VectorsPerDir))
		} else {
			own(HasGvecSQL, "INSERT INTO t SELECT 'v', k.distance, rpath(e.sname, e.sroll)||'/'||e.name, e.name, e.size, e.mtime, "+
				chunkSnippet+" "+
				fmt.Sprintf("FROM (SELECT cid, distance FROM gvec WHERE fp384 MATCH %s ORDER BY distance LIMIT %d) k ", qe, lim.VectorsPerDir)+
				"JOIN gchunks g ON g.cid = k.cid JOIN "+entries+" e ON e.inode = g.tinode;")
		}
		if wh > 0 {
			// Passages (WalkLimits.Passages): every file of the folder
			// found here so far, by any kind, sends its own nearest
			// passages, measured as vec0 measures the nearest above, as
			// rows of kind 'w' that rank nothing. Each file's chunks are
			// read by their ids, not searched.
			later = append(later, [2]string{HasGvecSQL, trimNow + " " + studioPassages("SELECT vec_distance_l2(v.fp384, "+qe+") AS d, "+filePath+" AS p, e.name AS n, "+studioChunkText+" AS x, g.tinode AS f, g.seq AS o "+
				"FROM "+entries+" e CROSS JOIN gchunks g ON g.tinode = e.inode CROSS JOIN gvec v ON v.cid = g.cid "+
				"WHERE "+qe+" IS NOT NULL AND "+foundHere, lim.StudioText, 0, lim.Passages)})
		}
	}
	if studioModels {
		// The library's own endpoint-model vectors, one statement per model
		// and its rank, from each folder's studio_vectors. The model is
		// matched by its exact name and its dimensions, so a row another
		// model wrote is never measured against this model's query. The
		// nearest passages of the folder's files are picked first and then
		// matched to their files: entries has no index on inode, so matching
		// every passage scans it once for each.
		for _, m := range per {
			w := len(m.qv.Hex) / 2
			own(HasStudioVectorsSQL, fmt.Sprintf("INSERT INTO t SELECT %s, sqrt(2.0 * k.d), rpath(e.sname, e.sroll)||'/'||e.name, e.name, e.size, e.mtime, ", q(m.kind))+
				chunkSnippet+" "+
				fmt.Sprintf("FROM (SELECT s.cid, vec_distance_cosine(substr(s.v, 1, %d), %s) AS d ", w, perVec(m))+
				fmt.Sprintf("FROM studio_vectors s WHERE s.model = %s AND s.dims * 4 = %d ", q(m.qv.Pattern), w)+
				fmt.Sprintf("AND s.cid IN (SELECT g.cid FROM gchunks g WHERE g.tinode IN (SELECT e.inode FROM %s e WHERE 1%s)) ORDER BY d, s.cid LIMIT %d) k ", entries, and("e."), m.k)+
				fmt.Sprintf("CROSS JOIN gchunks g ON g.cid = k.cid CROSS JOIN %s e ON e.inode = g.tinode WHERE 1%s ORDER BY 2, 3 LIMIT %d;", entries, and("e."), m.k))
		}
		if wh > 0 {
			// Passages: each file found here so far measures each of its
			// chunks with each model (a chunk's nearest window), as the
			// Studio's own passages do above.
			for i, m := range per {
				w := len(m.qv.Hex) / 2
				later = append(later, [2]string{HasStudioVectorsSQL, trimNow + " " + studioPassages(fmt.Sprintf("SELECT min(sqrt(2.0 * vec_distance_cosine(substr(s.v, 1, %d), %s))) AS d, ", w, perVec(m))+filePath+" AS p, e.name AS n, "+studioChunkText+" AS x, g.tinode AS f, g.seq AS o "+
					"FROM "+entries+" e CROSS JOIN gchunks g ON g.tinode = e.inode CROSS JOIN studio_vectors s ON s.cid = g.cid "+
					fmt.Sprintf("WHERE s.model = %s AND s.dims * 4 = %d AND ", q(m.qv.Pattern), w)+foundHere+" GROUP BY g.cid", lim.StudioText, i+1, lim.Passages)})
			}
		}
	}
	if studioVecs || studioModels {
		test := HasGvecSQL
		if !studioVecs {
			test = HasStudioVectorsSQL
		}
		if wh > 0 && studioWords {
			// After the chunks: whether each file's meaning is whole, and
			// the stretches of a file found by meaning alone (quotesql.go).
			later = append(later, [2]string{test, trimNow + " INSERT INTO t SELECT * FROM " + factsView + ";"})
		}
		if marks != "" && len(later) > 0 {
			later[0][1] = marks + " " + later[0][1]
		} else if marks != "" {
			later = [][2]string{{test, marks}}
		}
		for _, l := range later {
			own(l[0], l[1])
		}
	}
	capSQL := fmt.Sprintf("CASE k WHEN 'n' THEN %d WHEN 'p' THEN %d WHEN 'f' THEN %d WHEN 'v' THEN %d%s ELSE %d END",
		lim.Names, lim.Paths, lim.Words, lim.Vectors, capCases(per), lim.Vectors)
	if len(per) == 0 {
		capSQL = fmt.Sprintf("CASE k WHEN 'n' THEN %d WHEN 'p' THEN %d WHEN 'f' THEN %d ELSE %d END", lim.Names, lim.Paths, lim.Words, lim.Vectors)
	}
	I := []string{"CREATE TABLE t (" + cols + ");"}
	if studioWords || (external != "" && expr != "") || x != nil {
		I = append(I, WordsInit)
	}
	if x != nil {
		I = append(I, xtInit)
	}
	if lim.DirectEntries {
		I = append(I, "CREATE TEMP VIEW "+walkFiles+" AS "+walkEntries+" LIMIT -1;")
	}
	if lim.Labels != nil {
		I = append(I, lim.Labels.Init(), labelView(files))
	}
	if wh > 0 && expr != "" && (lim.StudioText || external != "") {
		I = append(I, anyWordsInit(anyExpr, terms))
	}
	if wh > 0 && lim.StudioText {
		I = append(I, studioViews(entries, expr != "", studioWords && (studioVecs || studioModels), lim.Passages))
	}
	if wh > 0 {
		I = append(I, bestInit(capSQL))
	}
	if external != "" && (wh > 0 || len(vecs) > 0) {
		I = append(I, knInit)
	}
	if wh > 0 && external != "" {
		I = append(I, extInit(expr != "", lim.Passages))
	}
	if len(combined) > 0 {
		// Deduplicate the shared offline vector to stay under Cygwin's per-argument limit.
		I = append(I, "CREATE TABLE qv (pat TEXT, qe BLOB);")
		var order []string
		pats := map[string][]string{}
		for _, v := range combined {
			if _, ok := pats[v.Hex]; !ok {
				order = append(order, v.Hex)
			}
			pats[v.Hex] = append(pats[v.Hex], "("+q(v.Pattern)+")")
		}
		for _, h := range order {
			I = append(I, "INSERT INTO qv SELECT column1, X'"+h+"' FROM (VALUES "+strings.Join(pats[h], ", ")+");")
		}
	}
	if len(per) > 0 {
		I = append(I, "CREATE TABLE qm (k TEXT, qe BLOB);")
		for _, m := range per {
			I = append(I, "INSERT INTO qm VALUES ("+q(m.kind)+", X'"+m.qv.Hex+"');")
		}
	}
	out := []string{"-I", strings.Join(I, " "), "-K", "CREATE TABLE agg (" + cols + ");"}
	var extArgs []string
	if len(ext) > 0 {
		extArgs = append(extArgs, strings.Join(ext, " "))
	}
	extArgs = append(extArgs, common...)
	if x != nil && len(extArgs) > 0 {
		// The first list of a folder with external databases.
		extArgs[0] = x.head(entries) + " " + extArgs[0]
	}
	for _, s := range extArgs {
		out = append(out, "--external-copy", external, s)
	}
	// Every statement of -E reads the folder's files, and compiling them is
	// most of a folder's cost, so in the tables the Studio knows a folder
	// with no files of its own or rolled up skips -E (-a 0 runs -E only
	// when -S returns a row; the row prints as an empty line).
	if lim.Labels != nil {
		out = append(out, "-a", "0", "-S", labelGate)
	} else if lim.DirectEntries {
		out = append(out, "-a", "0", "-S", filesGate)
	} else {
		out = append(out, "-a", "1")
	}
	out = append(out, guarded...)
	finalSelect := "SELECT k, r, p, n, s, m, x FROM kept JOIN fused ON p = fp ORDER BY score DESC, p, k;"
	passageFiles, best := "fused", "agg"
	if wh > 0 {
		best = "agg WHERE k <> 'w'"
	}
	fused := fmt.Sprintf("fused AS (SELECT p AS fp, sum(1.0 / (%d.0 + rn)) AS score FROM kept GROUP BY p) ", RRFK)
	// sentMarks: the kept files' marks (kind 'u'), sent after their rows,
	// for the fusion across walks (FuseRows).
	sentMarks := ""
	if unk {
		// A marked file counts its words rank as its rank by each kind of
		// meaning searched where that is better (unknown.go), as FuseRows
		// does.
		best = "agg WHERE k <> 'u'"
		if wh > 0 {
			best = "agg WHERE k NOT IN ('w', 'u')"
		}
		fused = fmt.Sprintf("kc AS (SELECT k, p, 1.0 / (%d.0 + rn) AS c FROM kept), ", RRFK) +
			"fused AS (SELECT p AS fp, sum(c) AS score FROM (SELECT p, c FROM kc UNION ALL SELECT f.p, max(0.0, f.c - coalesce(v.c, 0.0)) FROM kc f JOIN (SELECT DISTINCT k FROM kc WHERE k GLOB 'v*') vk " +
			"LEFT JOIN kc v ON v.p = f.p AND v.k = vk.k WHERE f.k = 'f' AND f.p IN (SELECT p FROM agg WHERE k = 'u')) GROUP BY p) "
		sentMarks = "UNION ALL SELECT 'u', 0, fp, '', 0, 0, '', score"
		finalSelect = "SELECT k, r, p, n, s, m, x FROM (SELECT k, r, p, n, s, m, x, score FROM kept JOIN fused ON p = fp " + sentMarks + " FROM fused WHERE fp IN (SELECT p FROM agg WHERE k = 'u')) ORDER BY score DESC, p, k;"
		sentMarks += ", 2 FROM fused WHERE fp IN (SELECT p FROM agg WHERE k = 'u') "
	}
	if lim.PassageFiles > 0 {
		passageFiles = fmt.Sprintf("(SELECT * FROM fused ORDER BY score DESC, fp LIMIT %d)", lim.PassageFiles)
	}
	if wh > 0 {
		// Each kept file's passages rows (quotesql.go), after the rows that
		// rank: its nearest chunks by meaning, of any model, a chunk two
		// models found once, twice as many as asked, as the Studio takes
		// one at a place or with words another has once (Quotes) and the
		// rest still fill the count; the stretches of its text that hold
		// the words searched, as many as stretchesFor; and the facts of
		// its text.
		// A file whose chunks were all measured and sent, none dropped
		// since (each model's rows, 'w', as many as its chunks: their s),
		// is marked 'all' in the name column: one with fewer distinct
		// passages than asked has no more. Else the walk may not have
		// brought them.
		// Both are worked out once (MATERIALIZED): asked for each row,
		// agg was read whole for every passage.
		finalSelect = fmt.Sprintf(", pf AS MATERIALIZED (SELECT * FROM %s), ", passageFiles) +
			fmt.Sprintf("allf AS MATERIALIZED (SELECT p AS ap, min(c >= w AND w <= %d) AS a FROM (SELECT p, count(*) AS c, max(s) AS w FROM agg WHERE k = 'w' AND m < %d AND p IN (SELECT fp FROM pf) GROUP BY p, m) GROUP BY p) ", 2*lim.Passages, stretchTag) +
			"SELECT k, r, p, n, s, m, x FROM (SELECT k, r, p, n, s, m, x, score AS o, 0 AS q FROM kept JOIN fused ON p = fp " + sentMarks + "UNION ALL " +
			"SELECT 'q', r, p, CASE WHEN (SELECT a FROM allf WHERE ap = z.p) THEN 'all' ELSE '' END, s, m, x, o, 1 FROM (SELECT r, p, s, m, x, o, g, row_number() OVER (PARTITION BY p, g ORDER BY r, x) AS rn FROM " +
			fmt.Sprintf("(SELECT min(a.r) AS r, a.p AS p, a.s AS s, min(a.m) AS m, a.x AS x, f.score AS o, CASE WHEN min(a.m) >= %d THEN min(a.m) ELSE 0 END AS g ", stretchTag) +
			"FROM agg a JOIN pf f ON a.p = f.fp WHERE a.k = 'w' AND a.x <> '' GROUP BY a.p, a.x)) z " +
			fmt.Sprintf("WHERE rn <= CASE g WHEN 0 THEN %d WHEN %d THEN %d ELSE 1000 END) ORDER BY o DESC, p, q, k, r;", 2*lim.Passages, stretchTag, stretchesFor(lim.Passages))
	}
	return append(out,
		"-E", strings.Join(E, " "),
		"-J", "INSERT INTO agg SELECT * FROM t;",
		"-G", "WITH best AS (SELECT k, min(r) AS r, p, n, s, m, x FROM "+best+" GROUP BY k, p), "+
			"ranked AS (SELECT *, row_number() OVER (PARTITION BY k ORDER BY r, p) AS rn FROM best), "+
			fmt.Sprintf("kept AS (SELECT * FROM ranked WHERE rn <= %s), ", capSQL)+
			fused+
			finalSelect,
	)
}

// modelVector is one query vector that ranks on its own: its kind in the
// fusion, and its limit per directory.
type modelVector struct {
	qv   QueryVector
	kind string
	k    int
}

// splitVectors separates the query vectors with their own K (one rank
// each) from the rest, which share the walk's vector limit and fuse as
// one kind. The kinds are v1, v2, ... so they never collide with the
// shared 'v'.
func splitVectors(vecs []QueryVector) (combined []QueryVector, per []modelVector) {
	for _, v := range vecs {
		if v.K > 0 {
			per = append(per, modelVector{qv: v, kind: fmt.Sprintf("v%d", len(per)+1), k: v.K})
			continue
		}
		combined = append(combined, v)
	}
	return combined, per
}

// inPatterns restricts a qv join to the patterns of the combined vectors,
// so a per-model vector is not counted twice.
func inPatterns(vs []QueryVector) string {
	ps := make([]string, len(vs))
	for i, v := range vs {
		ps[i] = q(v.Pattern)
	}
	return " AND qv.pat IN (" + strings.Join(ps, ", ") + ")"
}

func capCases(per []modelVector) string {
	var b strings.Builder
	for _, m := range per {
		fmt.Fprintf(&b, " WHEN '%s' THEN %d", m.kind, m.k)
	}
	return b.String()
}

func heldCases(per []modelVector) string {
	var b strings.Builder
	for _, m := range per {
		fmt.Fprintf(&b, " WHEN '%s' THEN %d", m.kind, m.k*3)
	}
	return b.String()
}

// bestWords is a folder's k best rows of the fts5 table from (named table)
// for expr, matched on match, as rows of kind 'f'. inode and mtime are the
// table's keys of a file; mtime is "" where it keeps none.
func bestWords(from, table, match string, column int, inode, mtime, expr string, signed []string, k int, and func(string) string, entries string) string {
	return wordsBest("INSERT INTO t ", "'f', k.b, ", from, table, match, column, inode, mtime, expr, signed, k, and("e."), entries)
}

// signedNumbers are the quoted phrases of a parsed query that begin with
// a sign and a digit, such as "-40": fts5 reads "40", which a file
// holding "40 bar" matches as well as one holding "-40 C", so the words'
// rank puts first the files whose text holds the phrase as written
// (wordsBest).
func signedNumbers(p ParsedQuery) []string {
	var out []string
	for _, g := range p.Groups {
		for _, i := range g.Items {
			if r := []rune(i.Text); i.Phrase && len(r) > 1 && (r[0] == '-' || r[0] == '+') && unicode.IsDigit(r[1]) && !slices.Contains(out, i.Text) {
				out = append(out, i.Text)
			}
		}
	}
	return out
}

// WordsInit makes the tables wordsBest gathers a folder's matches in, each
// with an index on its file's keys: once per walk thread (-I). wm_t keys
// a file by its inode as text, as the Studio's words table does; wm_n by
// inode as unsigned decimal text (InodeText) and mtime as an integer, as
// GUFI's external databases do. wq holds
// the expression, so each statement carries it once: an argument to a
// GUFI tool on Windows is cut at about 8 KB.
const WordsInit = "CREATE TEMP TABLE wq (e TEXT); CREATE TEMP TABLE wm_t (r INTEGER, i TEXT, b REAL); CREATE INDEX temp.wm_t_i ON wm_t (i); " +
	"CREATE TEMP TABLE wm_n (r INTEGER, i TEXT, t INTEGER, b REAL); CREATE INDEX temp.wm_n_i ON wm_n (i, t);"

// wordsBest is the statements that write, after into, a folder's k best
// rows of the fts5 table from by bm25, then path, each as sel then path,
// name, size, mtime and snippet: the rows of a join of every match to its
// file, keeping the files filter keeps. They need WordsInit's tables.
//
// The entries have no index on inode, so a join led by the matches scans
// them once for each match, and a common word in a folder of thousands of
// files took seconds. gufi_query turns SQLite's automatic indexes off, so
// the matches go into a table with an index of its own, and the entries
// lead: they are read once, each looked up among the matches. A folder
// without a match reads no entries (EXISTS), and snippet is worked out
// only for the rows kept, by rowid and the file's keys: a folder whose
// words are written again between the two reads gives no snippet rather
// than another file's.
func wordsBest(into, sel, from, table, match string, column int, inode, mtime, expr string, signed []string, k int, filter, entries string) string {
	m, keys, cols, on, same := "wm_t", "r, i, b", inode, "m.i = e.inode", inode+" = k.i"
	if mtime != "" {
		// GUFI's external databases: inode is InodeText on both sides,
		// so an inode above 2^63-1 matches whichever type each holds.
		m, keys, cols, on, same = "wm_n", "r, i, t, b", inode+", "+mtime, "m.i = "+InodeText("e.inode")+" AND m.t = e.mtime", same+" AND "+mtime+" = k.t"
	}
	kt := map[bool]string{true: "m.t, ", false: ""}[mtime != ""]
	// GUFI's common ext_bm25 has a row for each chunk of a file: the k
	// best are of k files, each with its best chunk, so a folder whose
	// long files hold the words in many chunks does not give two files.
	b, by, ob := "m.b", "", "m.b"
	if table == "ext_bm25" {
		b, by, ob = "min(m.b) AS b", " GROUP BY p", "b"
	}
	ex := "(SELECT e FROM wq)"
	// A signed number in quotes: a row whose text holds it as written
	// ranks before those that hold the number alone (signedNumbers).
	rank := "bm25(" + table + ")"
	if len(signed) > 0 {
		col := map[bool]string{true: "wordf", false: "content"}[table == "words"]
		var has []string
		for _, n := range signed {
			has = append(has, "(instr("+col+", "+q(n)+") > 0)")
		}
		rank += " - 1000.0 * (" + strings.Join(has, " + ") + ")"
	}
	return fmt.Sprintf("DELETE FROM wq; INSERT INTO wq VALUES (%s); DELETE FROM %s; INSERT INTO %s (%s) SELECT rowid, %s, %s FROM %s WHERE %s MATCH %s; ", q(expr), m, m, keys, cols, rank, from, match, ex) +
		fmt.Sprintf("%sWITH k AS (SELECT m.r, m.i, %s%s, rpath(e.sname, e.sroll)||'/'||e.name AS p, e.name AS n, e.size AS s, e.mtime AS mt FROM %s e CROSS JOIN %s m ON %s WHERE EXISTS (SELECT 1 FROM %s)%s%s ORDER BY %s, p LIMIT %d) ", into, kt, b, entries, m, on, m, filter, by, ob, k) +
		fmt.Sprintf("SELECT %sk.p, k.n, k.s, k.mt, (SELECT replace(replace(snippet(%s, %d, '[', ']', ' … ', 12), char(10), ' '), char(13), ' ') FROM %s WHERE %s MATCH %s AND rowid = k.r AND %s) FROM k ORDER BY k.b, k.p;", sel, table, column, from, match, ex, same)
}

// WordsBest is wordsBest over the Studio's words table and a folder's
// vrpentries, for the searches that build their own statements; they run
// WordsInit first.
func WordsBest(into, sel, expr string, k int) string {
	return wordsBest(into, sel, "words", "words", "wordf", 2, "CAST(tinode AS TEXT)", "", expr, nil, k, "", "vrpentries")
}

// commonExternal is the walk's reading of GUFI's common external database
// schema (ext_assets, the fts5 table ext_bm25 and the vec0 table
// ext_vectors, published in GUFI's examples): the best text by bm25 and,
// for a model whose query vector the Studio has, the nearest chunks by
// cosine distance on vec0's scale for unit vectors, each matched to the
// directory's entries by inode and mtime. A vector counts its native
// dimensions, the first part of the 4096 floats stored. Each statement is
// an --external-copy of its own: GUFI attaches the file for each, so one
// that holds the earlier schema, or text without vectors, fails only the
// statements whose tables it lacks.
func commonExternal(external, expr string, signed []string, x *exclusion, mk mark, perDir int, combined []QueryVector, per []modelVector, perVec func(modelVector) string, lim WalkLimits, and func(string) string, entries string) []string {
	if external == "" {
		return nil
	}
	var out []string
	// The files an excluded word leaves out, first: they share the
	// words' argument where there is one.
	xs := ""
	if x != nil {
		xs = x.extFiles("extdb.ext_bm25", "ext_bm25", "inode", "mtime", entries)
		if expr == "" {
			out = append(out, xs)
		}
	}
	if expr != "" {
		w := bestWords("extdb.ext_bm25", "ext_bm25", "ext_bm25", -1, InodeText("inode"), "CAST(mtime AS INT64)", expr, signed, lim.WordsPerDir, and, entries)
		if xs != "" {
			w = xs + " " + w
		}
		if mk.every {
			// Marking every file found reads no vectors: it shares the
			// words' argument, so the file is not attached again.
			w += " " + extUnknown(entries, nil, mk, perDir)
		}
		out = append(out, w)
	}
	// The patterns of one query vector are one search; they are one vector
	// but in tests.
	var order []string
	pats := map[string][]string{}
	for _, v := range combined {
		if _, ok := pats[v.Hex]; !ok {
			order = append(order, v.Hex)
		}
		pats[v.Hex] = append(pats[v.Hex], v.Pattern)
	}
	first := len(out)
	for _, h := range order {
		out = append(out, nearestExternal("v", "(SELECT qe FROM qv WHERE pat = "+q(pats[h][0])+")", modelsOf(pats[h], nil), len(h)/2, lim.VectorsPerDir, and, entries, lim.Passages, 100+len(out), mk.near != "")...)
	}
	for _, m := range per {
		out = append(out, nearestExternal(m.kind, "(SELECT "+perVec(m)+" AS qe)", modelsOf(nil, []string{m.qv.Pattern}), len(m.qv.Hex)/2, m.k, and, entries, lim.Passages, 100+len(out), mk.near != "")...)
	}
	unknown := ""
	if mk.near != "" && len(order)+len(per) > 0 {
		// After the nearest vectors, which list the files they measured.
		out[first] = "DELETE FROM " + measuredTable + "; " + out[first]
		var like, names []string
		for _, h := range order {
			like = append(like, pats[h]...)
		}
		for _, m := range per {
			names = append(names, m.qv.Pattern)
		}
		unknown = extUnknown(entries, modelsOf(like, names), mk, perDir)
	}
	// The facts and the marks share an argument: the facts first, as
	// the marks fail where there are no vectors.
	var last []string
	if lim.Passages > 1 && (len(order)+len(per) > 0 || expr != "") {
		last = append(last, extFoundNow(entries), extStretchesNow)
	}
	if unknown != "" {
		last = append(last, unknown)
	}
	if len(last) > 0 {
		out = append(out, strings.Join(last, " "))
	}
	return out
}

// modelsOf is the condition that a model's name, the expression given, is
// one a pattern of like takes, or is exactly one of names.
func modelsOf(like, names []string) func(string) string {
	return func(col string) string {
		var or []string
		for _, p := range like {
			or = append(or, col+" LIKE "+q(p))
		}
		for _, n := range names {
			or = append(or, col+" = "+q(n))
		}
		return "(" + strings.Join(or, " OR ") + ")"
	}
}

// readOnce is the expression of makes of a column, with the column read
// once a row however often the expression names it. vec0 looks up each
// column of each row in a table of its own, every time a statement names
// it: of a folder of thousands of passages, the few columns read for each
// (the inode three times, to tell its form) took most of a search's time.
// The LIMIT keeps SQLite from writing the column back into its places.
func readOnce(col string, of func(string) string) string {
	if strings.Count(of(col), col) < 2 {
		return of(col)
	}
	return "(SELECT " + of("a") + " FROM (SELECT " + col + " AS a LIMIT 1))"
}

// extVectorBytes is the size of a vector in ext_vectors: 4096 floats, a
// model's own dimensions first, then zeros.
const extVectorBytes = 4096 * 4

// bestView is the files (k, p) of t that may be in the answer: of each kind
// that ranks, as many as the walk gives, ranked by file as its end ranks
// them, and a file past the most of one thread's is past the most of all.
// trimNow drops the rows of the others.
//
// A walk with passages works them out, the most a file costs, in each
// folder after trimNow: for the files that may yet be in the answer, and
// not for each of the thousands that hold a common word. A walk without
// has no use for it.
const (
	bestView = "tb"
	trimNow  = "DELETE FROM t WHERE k <> 'w' AND k <> 'u' AND (k, p) NOT IN " + bestView + ";"
)

// bestInit makes bestView; most is the most files of each kind k. The
// index holds all of t that bestView and foundHere read: t itself also has
// the passages, thousands of rows of up to 2,000 characters, which each
// folder read through.
func bestInit(most string) string {
	return "CREATE INDEX t_k ON t (k, p, r) WHERE k <> 'w'; CREATE TEMP VIEW " + bestView + " AS SELECT k, p FROM (SELECT k, p, row_number() OVER (PARTITION BY k ORDER BY min(r), p) AS rn FROM t WHERE k <> 'w' AND k <> 'u' GROUP BY k, p) WHERE rn <= " + most + ";"
}

// measuredTable is the files (inode, mtime) whose vectors were among the
// nearest counted in this folder, of any model, for the marks (extUnknown):
// their rows in t may be gone by then (trimNow).
const measuredTable = "km"

// knInit makes kn, which holds rows of a folder's ext_vectors while they
// are matched to their files (nearestExternal): the distance, the file's
// inode (InodeText) and mtime, the row, its text, asset and chunk, and g,
// whether it counts: 0 or 1 as vec0 found it, 2 as found among the rows
// that count. It makes measuredTable too.
const knInit = "CREATE TABLE kn (d REAL, i TEXT, t INT64, r INTEGER, x TEXT, a TEXT, c INTEGER, g INTEGER); CREATE INDEX kn_i ON kn (i, t); CREATE TABLE " + measuredTable + " (i TEXT, t INT64);"

// nearestExternal is a folder's k nearest passages in ext_vectors to the
// query vector query selects (width bytes), of the models the model
// condition takes, as rows of kind, through kn (knInit).
//
// vec0 finds them, in one pass over the vectors as it stores them: reading
// them row by row through the table, each then matched to its file by a
// scan of the folder's entries, took over a minute in a folder of
// thousands of files. A row counts when it is of the model, at its
// dimensions, and of a file as it is now, which the filter keeps. To ask
// that of every row of the folder costs many times the search itself
// (readOnce), so vec0 gives its k nearest of all rows, and only those are
// asked: where all of them count, or the table has no more, they are the
// nearest that count. Where one does not, the second statement finds the
// nearest among the rows that count, so the others take none of the k
// places. CROSS JOIN keeps the order: the search once, then the files of
// its rows. The distance is worked out from the vectors, as a table may be
// declared with L2; on unit vectors that orders them as cosine does.
//
// An index another tool wrote may have ext_vectors at another size, or as
// an ordinary table, which MATCH cannot search: the first statement fails
// there and leaves kn empty, and the second works out the distance of
// every row that counts.
//
// The rows are read once, into kn, with each inode as text, before they
// are matched to their files: matched straight from ext_vectors, each
// row's inode was read from vec0 and made text again for every entry of
// the folder (InodeIs).
//
// With passages (WalkLimits.Passages above 1), each file the walk found in
// the folder by then takes its own nearest (extPassages). kn then holds
// the vectors of those files alone, with their text: a row of vec0 read
// again by rowid reads its block of vectors, some 0.7 ms a row, and to
// read every row of the folder whole took most of the walk's time. It
// holds the nearest knnMax at most; where it is full, no file is taken as
// having all its chunks measured.
func nearestExternal(kind, query string, model func(string) string, width, k int, and func(string) string, entries string, passages, tag int, marked bool) []string {
	key := inodeText("e.inode")
	files := "(SELECT " + key + ", e.mtime FROM " + entries + " e WHERE 1" + and("e.") + ")"
	// rows reads ext_vectors as x: its distance d, file (i, t) and the
	// first chars characters of its text, and more.
	rows := func(chars int, more string) string {
		return fmt.Sprintf("SELECT sqrt(2.0 * vec_distance_cosine(substr(x.embedding, 1, %d), v.qe)) AS d, %s AS i, CAST(x.mtime AS INT64) AS t, %s AS x, ", width, readOnce("x.inode", inodeText), flatSQL(fmt.Sprintf("substr(x.chunk_content, 1, %d)", chars))) +
			more + " FROM " + query + " v CROSS JOIN extdb.ext_vectors x WHERE "
	}
	of := fmt.Sprintf("%s AND x.vector_native_dimensions * 4 = %d", readOnce("x.vector_model_name", model), width)
	near := fmt.Sprintf("DELETE FROM kn; INSERT INTO kn (d, i, t, x, g) SELECT d, i, t, x, %s AND w * 4 = %d AND (i, t) IN %s FROM (", model("o"), width, files) +
		rows(PassageChars, "x.vector_model_name AS o, x.vector_native_dimensions AS w") +
		fmt.Sprintf("x.embedding MATCH vec_f32(unhex(hex(v.qe) || hex(zeroblob(%d)))) AND x.k = %d LIMIT -1);", max(0, extVectorBytes-width), k)
	// Every row that counts is measured where vec0 found none, or gave
	// all it may and not all of them count. What does not count then
	// goes, and what vec0 found where the rows were measured.
	counted := "INSERT INTO kn (d, i, t, x, g) " + rows(PassageChars, "2") +
		fmt.Sprintf("(SELECT count(*) IN (0, %d) AND NOT coalesce(min(g), 0) FROM kn) AND (i, t) IN %s AND %s ORDER BY d, x.rowid LIMIT %d; ", k, files, of, k) +
		"DELETE FROM kn WHERE g < (SELECT max(1, max(g)) FROM kn); " +
		fmt.Sprintf("INSERT INTO t SELECT %s, x.d, rpath(e.sname, e.sroll)||'/'||e.name, e.name, e.size, e.mtime, x.x FROM kn x CROSS JOIN ", q(kind)) +
		entries + " e ON " + InodeIs("e.inode", "x.i") + " AND x.t = e.mtime " + fmt.Sprintf("WHERE 1%s ORDER BY 2, 3 LIMIT %d;", and("e."), k)
	if marked {
		counted += " INSERT INTO " + measuredTable + " SELECT i, t FROM kn;"
	}
	if passages <= 1 {
		return []string{near, counted}
	}
	return []string{near, counted +
		" " + extFoundNow(entries) + " DELETE FROM kn; INSERT INTO kn (d, i, t, x, r, a, c) " + rows(quoteChunk, "x.rowid AS r, x.asset_id, CAST(x.chunk_id AS INTEGER)") +
		"i IN (SELECT ie FROM " + foundTable + ") AND " + of + fmt.Sprintf(" ORDER BY d, r LIMIT %d; ", knnMax) +
		extPassages("SELECT x.d AS d, p, n, x.x AS x, x.a AS a, x.c AS ck, ie AS f, x.r AS o FROM "+foundTable+" CROSS JOIN kn x ON x.i = ie AND x.t = mt",
			fmt.Sprintf("CASE WHEN (SELECT count(*) FROM kn) >= %d THEN %d ELSE count(*) OVER (PARTITION BY f) END", knnMax, knnMax), tag, passages)}
}

// ChunkSnippet is CHUNK_SNIPPET, the passage SQL searchVector builds its
// walk from.
func ChunkSnippet() string { return chunkSnippet }
