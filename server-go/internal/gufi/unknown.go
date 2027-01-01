package gufi

import "fmt"

// A file found by its words may have no rank by meaning, or a weak one,
// for want of knowing: the index has the meaning of only its first
// passages (embed.MaxChunks, or 4 at the "documents" level), or its folder
// gave the meaning side its few nearest passages (WalkLimits.VectorsPerDir)
// before this file's were measured. Fused by reciprocal rank, such a file
// fell below short files with a weak meaning rank and none of the words.
//
// The walk marks it (kind 'u', KindMeaningUnknown) where its words stand
// together (NearExprFor): there is a place in it about what was searched,
// whose meaning the index does not hold. The fusion then counts its words
// rank as its rank by meaning where that is better (FuseRows, and the
// walk's own fused score). A file whose meaning is all in the index and
// was measured keeps what it has: it is far. A file with no passages at
// all (a type the library does not embed) is not marked, but by a search
// of one word.
//
// A search of single words (OneWordSearch) marks every file of a folder
// that it found by words. One word says nothing of a place, so its words
// cannot stand together; and a folder gives the meaning side its ten
// nearest passages, so the files near in meaning that do not hold the
// word took the ten ranks by meaning from files that do, which then fell
// below them. Marked, every file holding the word comes before the files
// found by meaning alone, and those still follow it.

// mark is what the walk marks by: near, the files whose words stand
// together and whose meaning is not known; every, all the files found by
// words.
type mark struct {
	near  string
	every bool
}

func (m mark) on() bool { return m.near != "" || m.every }

// fullPassage is a whole passage's characters (embed's chunkChars, in
// runes; a byte that is not UTF-8 is one, U+FFFD): the cut makes a file's
// last passage that long only where its text goes on past it, or ends
// there by chance, so the index has the meaning of its first part only.
// SQLite's length() counts the same characters. Vectors written straight
// into GUFI's tables carry an ext_bm25 chunk of up to 2,000 characters,
// so it is exactly this long, not at least, that tells.
const fullPassage = 1000

// inodeText is InodeText, shorter, for these statements: each is in every
// walk's command. Its value is the same for every value of col.
func inodeText(col string) string {
	return fmt.Sprintf("iif(typeof(%s) = 'integer' AND %s < 0, printf('%%u', %s), CAST(%s AS TEXT))", col, col, col, col)
}

// Each statement is an argument of its own and holds the expression whole:
// -I, which defines the walk's views once, is near the 8,000 characters an
// argument reaches GUFI with on Windows.

// studioUnknown inserts into t the files of the folder found by words
// whose meaning is not known, in the Studio's words and gchunks: of those
// with a words row in t, those whose words stand together (near, an fts5
// expression) and whose last passage is whole (their text goes on), or
// that have passages none of which was measured while the folder holds
// more than perDir, the most of a folder the meaning side reads; with
// mk.every, all of those with a words row. found: the walk defined
// foundView (with passages), which holds the files found here.
func studioUnknown(entries string, mk mark, perDir int, found bool) string {
	fu := "SELECT CAST(e.inode AS TEXT) AS ti, " + filePath + " AS p, e.name AS n FROM " + entries + " e WHERE " + filePath + " IN"
	if found {
		fu = "SELECT * FROM " + foundView + " WHERE p IN"
	}
	if mk.every {
		return "INSERT INTO t WITH fu AS MATERIALIZED (" + fu + " (SELECT p FROM t WHERE k = 'f') LIMIT -1) SELECT 'u', 0, p, n, 0, 0, '' FROM fu;"
	}
	near := mk.near
	return "INSERT INTO t WITH fu AS MATERIALIZED (" + fu + " (SELECT p FROM t WHERE k = 'f') LIMIT -1), " +
		"lc AS MATERIALIZED (SELECT tinode AS ti, max(seq), length(ctext) AS L FROM gchunks WHERE tinode IN (SELECT ti FROM fu) GROUP BY tinode) " +
		"SELECT 'u', 0, p, n, 0, 0, '' FROM fu WHERE ti IN (SELECT CAST(tinode AS TEXT) FROM words WHERE words MATCH " + q(near) + ") " +
		fmt.Sprintf("AND (ti IN (SELECT ti FROM lc WHERE L = %d) OR (ti IN (SELECT ti FROM lc) AND p NOT IN (SELECT p FROM t WHERE k GLOB 'v*') AND (SELECT count(*) FROM gchunks) > %d));", fullPassage, perDir)
}

// extUnknown is studioUnknown for GUFI's common tables: words standing
// together in a chunk of ext_bm25, the last vector of an asset of the
// file (of the models searched, model on c; the last chunk, and of its
// passages the last written) a whole passage, or vectors none of which
// was measured (measuredTable) while the folder holds more than perDir.
// With mk.every, all the files of the folder with a words row in t.
//
// The files whose words stand together come first, and of each vector of
// the folder only the inode is read (readOnce), the rest of those files'
// alone: in a folder of thousands of files few are marked, and the seven
// columns read of every vector took most of a search's time.
func extUnknown(entries string, model func(string) string, mk mark, perDir int) string {
	if mk.every {
		return "INSERT INTO t SELECT 'u', 0, " + filePath + ", e.name, 0, 0, '' FROM " + entries + " e WHERE " + filePath + " IN (SELECT p FROM t WHERE k = 'f');"
	}
	inode, of := readOnce("c.inode", inodeText), readOnce("c.vector_model_name", model)
	return "INSERT INTO t WITH fu AS MATERIALIZED (SELECT * FROM (SELECT " + inodeText("e.inode") + " AS ie, e.mtime AS mt, " + filePath + " AS p, e.name AS n FROM " + entries + " e WHERE " + filePath + " IN (SELECT p FROM t WHERE k = 'f') LIMIT -1) " +
		"WHERE (ie, mt) IN (SELECT " + inodeText("inode") + ", CAST(mtime AS INT64) FROM extdb.ext_bm25 WHERE ext_bm25 MATCH " + q(mk.near) + ")), " +
		"lv AS MATERIALIZED (SELECT " + inode + " AS i, CAST(c.mtime AS INT64) AS m, length(c.chunk_content) AS L, row_number() OVER (PARTITION BY c.asset_id ORDER BY c.chunk_id DESC, c.embedding_id DESC) AS rn FROM extdb.ext_vectors c WHERE i IN (SELECT ie FROM fu) AND " + of + ") " +
		"SELECT 'u', 0, p, n, 0, 0, '' FROM fu WHERE " +
		fmt.Sprintf("(ie, mt) IN (SELECT i, m FROM lv WHERE rn = 1 AND L = %d) OR ((ie, mt) IN (SELECT i, m FROM lv) AND (ie, mt) NOT IN (SELECT i, t FROM %s) AND EXISTS (SELECT 1 FROM extdb.ext_vectors c WHERE %s LIMIT 1 OFFSET %d));", fullPassage, measuredTable, of, perDir)
}
