package gufi

import (
	"fmt"
	"slices"
	"strings"
)

// The walk's passages (WalkLimits.Passages above 1) are quotes: what the
// walk sends of each file lets the Studio choose them from the file's own
// stored text (quotes.go), and tell two passages apart by their place in
// that text, not by their words. Each passages row (kind 'w') carries in
// x one of:
//
//	m|<space>|<pos>|<b>|<text>  a chunk by meaning, whole: pos is the
//	    place of its first character in its space's text, from 1 (0 where
//	    it is not found there), and b is 1 where text starts with the
//	    character before the chunk, 2 where its place is not known and it
//	    is not its file's first (it may start within a word)
//	s|<space>|<pos>|<text>      a stretch of the stored text holding words
//	    searched, marked with char(2) before each match: a part of the
//	    text and its margins (stretchChars); pos is the place of its first
//	    character, markers not counted
//	i|<space>|<len>|<whole>|<found>|<sent>|<cut>|<cover>  what the walk
//	    knows of a text: its length, whether every part of it has its
//	    meaning in the index (1, 0, or -1 not known), how many stretches
//	    hold words searched (-1 not known) and how many were sent at most,
//	    whether the index holds only its first part (1), and where its
//	    last chunk by meaning ends (-1 not known)
//
// A space is one text of a file: "" for the Studio's words row, an
// asset's id in GUFI's tables. Line ends are sent as spaces, one for one,
// so places stay those of the stored text. The tag (m column) of a chunk
// row is its model's; stretches are tag stretchTag and the facts infoTag.

const (
	stretchTag = 300
	infoTag    = 301
	// stretchChars is the stored text a stretch is found in: the text is
	// cut every stretchChars characters, and a part that holds words
	// searched is sent whole, with stretchMargin characters each side of
	// it. A sentence of a match in the part is then whole in what is sent,
	// or longer than a quote (quoteMost), which is cut round its match.
	stretchChars  = 1300
	stretchMargin = 400
	// stretchBlock is the blocks a text is cut in before its parts
	// (stretchParts): a whole number of parts.
	stretchBlock = 20 * stretchChars
	// quoteChunk is the most of a chunk by meaning that is sent: the
	// Studio's are 1,000 characters, GUFI's passages about 800.
	quoteChunk = 1200
	// TextCap is the most characters of a file's text the Studio keeps in
	// its words row (extract.MaxText): a row that long may be a file's
	// first part.
	TextCap = 500_000
)

// flatSQL is s with its line ends as spaces.
func flatSQL(s string) string {
	return "replace(replace(" + s + ", char(10), ' '), char(13), ' ')"
}

// stretchesFor is how many stretches of one file a walk sends: one for
// each passage asked, and one more. They are the parts that hold the most
// of the words searched (stretchScore), the first among equals; the
// facts say how many parts hold any, so a file with more than were sent
// is told from one that had no more.
func stretchesFor(passages int) int { return passages + 1 }

// StretchTerms is the words of a search a stretch and a quote are
// weighed by: its words (QuoteTerms) but the very common ones, which a
// words search leaves out too (all of them where it has no other), at
// most eight.
func StretchTerms(q string) []string {
	return countTerms(QuoteTerms(q))
}

func countTerms(terms []string) []string {
	var out []string
	for _, t := range terms {
		if !stopwords[t] {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		out = terms
	}
	return out[:min(len(out), 8)]
}

// stretchScore is how many of the words weighed (termsView) the
// lower-case part lo holds, each at a word's start: after a match marker
// or a space. The words are written once, in -I, and not in each
// statement that weighs parts: an argument on Windows holds about 8 KB.
func stretchScore(lo string) string {
	return "(SELECT count(*) FROM " + termsView + " WHERE instr(" + lo + ", char(2) || " + termsView + ".w) + instr(" + lo + ", ' ' || " + termsView + ".w) > 0)"
}

// AnyWordsExpr is the fts5 expression that matches a text holding any of
// the words of a search, its phrases and prefixes kept and what it
// excludes left out: the stretches are the places with some of them.
func AnyWordsExpr(p ParsedQuery) string {
	var any []string
	for _, g := range p.Groups {
		for _, i := range g.Items {
			if !hasToken(i.fts()) {
				continue
			}
			e := ftsQuote(i.fts())
			if i.Prefix {
				e += "*"
			}
			if !slices.Contains(any, e) {
				any = append(any, e)
			}
		}
	}
	return strings.Join(any, " OR ")
}

// anyView is the table that holds AnyWordsExpr for the stretches (-I),
// and termsView the words they are weighed by (StretchTerms), one a row.
const (
	anyView   = "wo"
	termsView = "wt"
)

// anyWordsInit makes anyView with the expression e and termsView with
// terms.
func anyWordsInit(e string, terms []string) string {
	s := "CREATE TEMP TABLE " + anyView + " (e TEXT); INSERT INTO " + anyView + " VALUES (" + q(e) + "); CREATE TEMP TABLE " + termsView + " (w TEXT);"
	if len(terms) > 0 {
		v := make([]string, len(terms))
		for i, t := range terms {
			v[i] = "(" + q(t) + ")"
		}
		s += " INSERT INTO " + termsView + " VALUES " + strings.Join(v, ", ") + ";"
	}
	return s
}

// stretchParts is the WITH clauses that cut each text of src (one row
// per text, keyed by key, of the file file, its text with the words
// marked in col) into parts of stretchChars and keep those with a match
// as pk: each with its text (sk) and file (sf), its number in the text
// (i), its score (sc), its rank in its file (rn, by score, then place),
// how many parts of its file hold a match (qn), and where its stretch
// starts (s0). pk holds no text: join src on sk for the parts kept.
//
// A text of 500,000 characters has about 385 parts. substr counts the
// characters from the start of the text, so a part cut from the whole
// text costs its place: the text is cut in blocks of stretchBlock first
// (sb, those with a match), then each block into its parts (sl), each
// part's text in lower case read once, and only the numbers and scores
// are ranked.
func stretchParts(src, key, col, file string) string {
	per := stretchBlock / stretchChars
	return fmt.Sprintf("sg (sk, sf, j, L) AS (SELECT %[2]s, %[4]s, 0, length(%[3]s) FROM %[1]s UNION ALL SELECT sk, sf, j + 1, L FROM sg WHERE (j + 1) * %[5]d < L), ", src, key, col, file, stretchBlock) +
		fmt.Sprintf("sb AS MATERIALIZED (SELECT sk, sf, j, min(%[5]d, L - j * %[5]d) AS bl, substr(%[3]s, j * %[5]d + 1, %[5]d) AS b FROM sg JOIN %[1]s ON %[1]s.%[2]s = sg.sk), ", src, key, col, file, stretchBlock) +
		fmt.Sprintf("sn (k) AS (SELECT 0 UNION ALL SELECT k + 1 FROM sn WHERE k < %d), ", per-1) +
		fmt.Sprintf("sl AS MATERIALIZED (SELECT sk, sf, j * %[1]d + k AS i, lower(substr(b, k * %[2]d + 1, %[2]d)) AS lo FROM sb JOIN sn ON k * %[2]d < bl WHERE instr(b, char(2))), ", per, stretchChars) +
		fmt.Sprintf("pk AS (SELECT *, row_number() OVER (PARTITION BY sf ORDER BY sc DESC, sk, i) AS rn, count(*) OVER (PARTITION BY sf) AS qn FROM (SELECT sk, sf, i, max(1, i * %[1]d + 1 - %[2]d) AS s0, %[3]s AS sc FROM sl WHERE instr(lo, char(2))))",
			stretchChars, stretchMargin, stretchScore("lo"))
}

// stretchText is a pk row's stretch as passages rows send it: its place
// and its text, from col.
func stretchText(col string) string {
	return fmt.Sprintf("(1 + length(replace(substr(%[1]s, 1, s0 - 1), char(2), ''))) || '|' || substr(%[1]s, s0, (i + 1) * %[2]d + %[3]d + 1 - s0)", col, stretchChars, stretchMargin)
}

// studioPassages is filePassages for the Studio's own chunks (measured:
// one row per chunk, its distance d, path p, name n, chunk text x, file f
// and order o), each file's nearest twice passages, each sent whole with
// its place in the file's words row where the library has words (words).
func studioPassages(measured string, words bool, tag, passages int) string {
	ws := "ws AS MATERIALIZED (SELECT CAST(tinode AS TEXT) AS ti, " + flatSQL("wordf") + " AS W FROM words WHERE CAST(tinode AS TEXT) IN (SELECT ti FROM " + foundView + "))"
	if !words {
		ws = "ws (ti, W) AS (SELECT NULL, NULL WHERE 0)"
	}
	return fmt.Sprintf("INSERT INTO t WITH %s SELECT 'w', d, p, n, c, %d, 'm||' || pos || '|' || CASE WHEN pos > 1 THEN 1 WHEN pos = 0 AND o > 0 THEN 2 ELSE 0 END || '|' || CASE WHEN pos > 1 THEN substr(W, pos - 1, length(x) + 1) ELSE x END "+
		"FROM (SELECT z.*, coalesce(instr(ws.W, z.x), 0) AS pos, ws.W AS W FROM (SELECT d, p, n, x, f, count(*) OVER (PARTITION BY f) AS c, o, row_number() OVER (PARTITION BY f ORDER BY d, o) AS rn FROM (%s)) z "+
		"LEFT JOIN ws ON ws.ti = CAST(z.f AS TEXT) WHERE rn <= %d);", ws, tag, measured, 2*passages)
}

// studioChunkText is a Studio chunk's text as studioPassages measures it.
var studioChunkText = flatSQL("substr(g.ctext, 1, " + fmt.Sprint(quoteChunk) + ")")

// The views a walk with passages in a Studio index defines once (in -I),
// so each folder's statements stay short: on Windows an argument reaches
// GUFI whole only up to about 8,000 characters.
const (
	// foundView is the files found in the folder so far: ti, p, n.
	foundView = "qf"
	// stretchView and factsView are studioStretches' rows, before the
	// chunks are read and after.
	stretchView = "qs"
	factsView   = "qi"
	// stretchRowsView is the stretches both read send: those of each file
	// found here that has no facts row yet, so the second read sends those
	// of the files the first did not reach.
	stretchRowsView = "qp"
	// extFactsView is extStretches' rows.
	extFactsView = "qx"
)

// studioViews defines foundView and, where the search has words
// (words), stretchView, and where the walk reads chunks too (chunks),
// factsView.
func studioViews(entries string, words, chunks bool, passages int) string {
	v := "CREATE TEMP VIEW " + foundView + " AS SELECT CAST(e.inode AS TEXT) AS ti, " + filePath + " AS p, e.name AS n FROM " + entries + " e WHERE " + foundHere + "; "
	if words {
		v += "CREATE TEMP VIEW " + stretchRowsView + " AS " + studioStretchRows(passages) + "; "
	}
	v += "CREATE TEMP VIEW " + stretchView + " AS " + studioStretches(words, false, passages) + "; "
	if chunks {
		v += "CREATE TEMP VIEW " + factsView + " AS " + studioStretches(words, true, passages) + "; "
	}
	return v
}

// studioStretches is the facts of each file found here that has a words
// row (infoTag), and, where the search has words, the stretches of its
// text that hold them (stretchTag, stretchRowsView).
//
// A walk reads them twice in a library with meaning: first with chunks
// false, before the statements that fail in a folder with no chunks, so
// a file there has its facts and stretches too; then with chunks true,
// after them, for the facts of each file found by then: where its last
// chunk ends, so whether its meaning is whole (-1 where it has none, or
// the chunk is not found in its text), and for a file found by meaning
// alone, its stretches and how many parts hold words searched.
// The Studio takes the most of each fact (quoteInfo).
func studioStretches(words, chunks bool, passages int) string {
	k := stretchesFor(passages)
	with := "WITH fe AS MATERIALIZED (SELECT * FROM " + foundView + " LIMIT -1)"
	fw := " FROM fe JOIN words w ON CAST(w.tinode AS TEXT) = fe.ti"
	found, stretches := "0", ""
	if words {
		with += ", sp AS MATERIALIZED (SELECT * FROM " + stretchRowsView + ")"
		stretches = fmt.Sprintf("SELECT 'w', 1000 + rn, p, n, 0, %d, 's||' || x FROM sp UNION ALL ", stretchTag)
		found = "coalesce((SELECT max(qn) FROM sp WHERE sp.ti = fe.ti), 0)"
	}
	if chunks {
		le := "(SELECT CASE WHEN instr(w.wordf, g.ctext) > 0 THEN instr(w.wordf, g.ctext) + length(g.ctext) - 1 ELSE 0 END FROM gchunks g WHERE g.tinode = fe.ti ORDER BY g.seq DESC LIMIT 1)"
		return fmt.Sprintf("%s %sSELECT 'w', 0, p, n, 0, %d, 'i||' || L || '|' || CASE WHEN coalesce(le, 0) = 0 THEN -1 ELSE le >= L END || '|' || q || '|%d|' || (L >= %d) || '|' || coalesce(nullif(le, 0), -1) FROM (SELECT fe.*, length(w.wordf) AS L, %s AS le, %s AS q%s)",
			with, stretches, infoTag, k, TextCap, le, found, fw)
	}
	return fmt.Sprintf("%s %sSELECT 'w', 0, p, n, 0, %d, 'i||' || length(w.wordf) || '|-1|' || %s || '|%d|' || (length(w.wordf) >= %d) || '|-1'%s",
		with, stretches, infoTag, found, k, TextCap, fw)
}

// studioStretchRows is stretchRowsView: of each file found here that
// has no facts row (infoTag) in t yet and holds some of the words
// searched (anyView), the stretchesFor(passages) parts that hold the most
// (stretchParts), each with its file (ti, p, n), its rank (rn), how many
// parts of its file hold one (qn) and its place and text (x), each match
// marked with char(2) before it.
func studioStretchRows(passages int) string {
	return fmt.Sprintf("WITH RECURSIVE fe AS MATERIALIZED (SELECT * FROM %s WHERE p NOT IN (SELECT p FROM t WHERE k = 'w' AND m = %d) LIMIT -1), ", foundView, infoTag) +
		"hl AS MATERIALIZED (SELECT fe.*, " + flatSQL("highlight(words, 2, char(2), '')") + " AS h FROM fe JOIN words w ON CAST(w.tinode AS TEXT) = fe.ti WHERE words MATCH (SELECT e FROM " + anyView + ")), " +
		stretchParts("hl", "ti", "h", "ti") +
		// A stretch's place is 1 and the text before it, markers aside.
		fmt.Sprintf(" SELECT ti, p, n, rn, qn, %s AS x FROM pk JOIN hl ON hl.ti = pk.sk WHERE rn <= %d", stretchText("h"), stretchesFor(passages))
}

// extText is the text of each asset of GUFI's tables, from its ext_bm25
// chunks (rows: a, cs, st, en and the column col), in order, each at its
// place: the characters between two chunks (a chunk does not keep the
// spaces round it) are spaces.
func extText(rows, col string) string {
	return "SELECT a, group_concat(printf('%*s', max(st - pe, 0), '') || " + col + ", '') AS W FROM (SELECT r.*, coalesce(lag(en) OVER (PARTITION BY a ORDER BY cs), 0) AS pe FROM (" + rows + ") r ORDER BY a, cs) GROUP BY a"
}

// extChunks is the ext_bm25 rows of where, as extText reads them.
func extChunks(where string) string {
	return "SELECT asset_id AS a, CAST(chunk_sequence AS INTEGER) AS cs, CAST(start_position AS INTEGER) AS st, CAST(end_position AS INTEGER) AS en, " + flatSQL("content") + " AS c FROM extdb.ext_bm25 WHERE " + where
}

// extPassages is filePassagesCounted for GUFI's own tables: kn's rows
// (measured: distance d, path p, name n, text x, asset a, chunk ck, file
// f, order o), each file's nearest twice passages, sent whole with their
// place in their asset's text (extText).
func extPassages(measured, count string, tag, passages int) string {
	bw := "bw AS MATERIALIZED (" + extText(extChunks("asset_id IN (SELECT DISTINCT a FROM kn)"), "c") + ")"
	return fmt.Sprintf("INSERT INTO t WITH %s SELECT 'w', d, p, n, c, %d, 'm|' || coalesce(a, '') || '|' || pos || '|' || CASE WHEN pos > 1 THEN 1 WHEN pos = 0 AND ck > 0 THEN 2 ELSE 0 END || '|' || CASE WHEN pos > 1 THEN substr(W, pos - 1, length(x) + 1) ELSE x END "+
		"FROM (SELECT z.*, coalesce(instr(bw.W, z.x), 0) AS pos, bw.W FROM (SELECT d, p, n, x, a, ck, %s AS c, row_number() OVER (PARTITION BY f ORDER BY d, o) AS rn FROM (%s)) z "+
		"LEFT JOIN bw ON bw.a = z.a WHERE rn <= %d);", bw, tag, count, measured, 2*passages)
}

// The tables a walk with passages reads GUFI's tables through (extInit),
// each filled in every folder by a short statement. As parts of one
// statement they were cheap to run and dear to prepare: GUFI prepares every
// statement again in every folder, and SQLite works a WITH clause out again
// at each place that names it, which for the facts and stretches alone took
// 2.5 ms a folder, more than all else a small folder needs.
const (
	// foundTable is the files found in the folder by then (extFoundNow):
	// inode as text, mtime, path and name.
	foundTable = "fe"
	// textTable is the text of each asset of those files (extTextsView),
	// with its path and name, its length, the text with the words searched
	// marked, and where its last passage by meaning ends (le, NULL where
	// not known).
	textTable = "fx"
	// extTextsView is textTable's rows.
	extTextsView = "qw"
)

// extInit makes the tables and views of extFoundNow and extStretchesNow.
// The tables are in the walk's own database, which is in memory, as kn is:
// a TEMP table of whole texts may go to a file.
func extInit(words bool, passages int) string {
	return "CREATE TABLE " + foundTable + " (ie TEXT, mt INT64, p TEXT, n TEXT); " +
		"CREATE TABLE " + textTable + " (a TEXT, len INTEGER, marked TEXT, p TEXT, n TEXT, le INTEGER); " +
		"CREATE TEMP VIEW " + extTextsView + " AS " + extTexts(words) + "; " +
		"CREATE TEMP VIEW " + extFactsView + " AS " + extStretches(words, passages) + ";"
}

// extFoundNow fills foundTable with the files of the folder found so far
// that may yet be in the answer (trimNow).
func extFoundNow(entries string) string {
	return trimNow + " DELETE FROM " + foundTable + "; INSERT INTO " + foundTable + " SELECT " + inodeText("e.inode") + ", e.mtime, " + filePath + ", e.name FROM " + entries + " e WHERE " + foundHere + ";"
}

// extStretchesNow inserts the facts and stretches of foundTable's files.
const extStretchesNow = "DELETE FROM " + textTable + "; INSERT INTO " + textTable + " SELECT * FROM " + extTextsView + "; INSERT INTO t SELECT * FROM " + extFactsView + ";"

// extTexts is textTable's rows: each asset of each file found here, its
// text put together from its ext_bm25 chunks (extText), those of anyView
// with the words marked where the search has words.
func extTexts(words bool) string {
	inFound := "(" + inodeText("inode") + ", CAST(mtime AS INT64)) IN (SELECT ie, mt FROM " + foundTable + ")"
	bq := "bq AS MATERIALIZED (SELECT " + inodeText("inode") + " AS bi, CAST(mtime AS INT64) AS bt, " + extChunks(inFound)[len("SELECT "):] + ")"
	// lv is each asset's last passage by meaning in kn, where kn holds
	// them all and the passage is whole there (shorter than quoteChunk).
	// MATERIALIZED: each file found looks its own up here, and without it
	// SQLite sorted all of kn again for every file.
	lv := fmt.Sprintf("lv AS MATERIALIZED (SELECT a, x FROM (SELECT a, x, row_number() OVER (PARTITION BY a ORDER BY c DESC) AS rn FROM kn) WHERE rn = 1 AND length(x) < %d AND (SELECT count(*) FROM kn) < %d)", quoteChunk, knnMax)
	col, hb := "c", ""
	// rows: each chunk, with its text marked where hb has it. A join of
	// bq to hb found no index and read hb for each chunk: with long files
	// that is the square of their chunks. Both are put together by a sort.
	rows := "SELECT bq.* FROM bq"
	if words {
		col = "coalesce(h, c)"
		hb = "hb AS MATERIALIZED (SELECT asset_id AS ha, CAST(chunk_sequence AS INTEGER) AS hs, " + flatSQL("highlight(ext_bm25, 13, char(2), '')") + " AS h FROM extdb.ext_bm25 WHERE ext_bm25 MATCH (SELECT e FROM " + anyView + ") AND " + inFound + "), "
		rows = "SELECT a, cs, max(st) AS st, max(en) AS en, max(c) AS c, max(h) AS h FROM (SELECT a, cs, st, en, c, NULL AS h FROM bq UNION ALL SELECT ha, hs, NULL, NULL, NULL, h FROM hb) GROUP BY a, cs HAVING max(c) IS NOT NULL"
	}
	return "WITH " + bq + ", " + hb + lv +
		" SELECT a, len, marked, p, n, (SELECT instr(plain, lv.x) + length(lv.x) - 1 FROM lv WHERE lv.a = ft.a AND instr(plain, lv.x) > 0) FROM " +
		"(SELECT b.*, replace(m.W, char(2), '') AS plain, m.W AS marked FROM (SELECT bi, bt, a, max(en) AS len FROM bq GROUP BY bi, bt, a) b " +
		"JOIN (" + extText(rows, col) + ") m ON m.a = b.a) ft JOIN " + foundTable + " ON ie = bi AND mt = bt"
}

// extStretches is studioStretches for GUFI's own tables, each asset of
// each file found here (textTable) a space of its own: its facts (its
// meaning whole where its last vector's passage ends where its text
// does, known where kn, the nearest rows of the last model searched,
// holds every row of the folder's files), and where the search has words
// (any of them in anyView) the stretches of it that hold them, at most
// stretchesFor(passages) for each file, those that hold the most of
// the words weighed (termsView).
func extStretches(words bool, passages int) string {
	k := stretchesFor(passages)
	with, found := "", "0"
	if words {
		with = "WITH RECURSIVE " + stretchParts(textTable, "a", "marked", "p") +
			fmt.Sprintf(" SELECT 'w', 1000 + rn, p, n, 0, %d, 's|' || a || '|' || %s FROM pk JOIN %s ON a = pk.sk WHERE rn <= %d UNION ALL ", stretchTag, stretchText("marked"), textTable, k)
		found = "coalesce((SELECT max(qn) FROM pk WHERE pk.sf = p), 0)"
	}
	return fmt.Sprintf("%sSELECT 'w', 0, p, n, 0, %d, 'i|' || a || '|' || len || '|' || CASE WHEN le IS NULL THEN -1 ELSE le >= len END || '|' || %s || '|%d|0|' || coalesce(le, -1) FROM %s",
		with, infoTag, found, k, textTable)
}
