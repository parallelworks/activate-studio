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
// all (a type the library does not embed) is not marked.

// fullPassage is a whole passage's characters (embed's chunkChars): the
// cut makes a file's last passage that long only where its text goes on
// past it, so the index has the meaning of its first part only.
const fullPassage = 1000

// unknownView is the files of the folder found by words whose meaning is
// not known, in the Studio's tables (-I); togetherView holds NearExprFor.
const (
	unknownView  = "qu"
	togetherView = "wn"
)

// togetherInit makes togetherView with the expression e.
func togetherInit(e string) string {
	return "CREATE TEMP TABLE " + togetherView + " (e TEXT); INSERT INTO " + togetherView + " VALUES (" + q(e) + ");"
}

// studioUnknown is unknownView over the Studio's words and gchunks: of the
// folder's files with a words row in t, those whose words stand together
// and whose last passage is whole (their text goes on), or that have
// passages none of which was measured while the folder holds more than
// perDir, the most of a folder the meaning side reads.
func studioUnknown(entries string, perDir int) string {
	return "CREATE TEMP VIEW " + unknownView + " AS WITH fu AS MATERIALIZED (SELECT CAST(e.inode AS TEXT) AS ti, " + filePath + " AS p, e.name AS n FROM " + entries + " e WHERE " + filePath + " IN (SELECT p FROM t WHERE k = 'f') LIMIT -1), " +
		"lc AS MATERIALIZED (SELECT tinode AS ti, max(seq), length(ctext) AS L FROM gchunks WHERE tinode IN (SELECT ti FROM fu) GROUP BY tinode) " +
		"SELECT 'u', 0, p, n, 0, 0, '' FROM fu WHERE ti IN (SELECT CAST(tinode AS TEXT) FROM words WHERE words MATCH (SELECT e FROM " + togetherView + ")) " +
		fmt.Sprintf("AND (ti IN (SELECT ti FROM lc WHERE L >= %d) OR (ti IN (SELECT ti FROM lc) AND p NOT IN (SELECT p FROM t WHERE k GLOB 'v*') AND (SELECT count(*) FROM gchunks) > %d));", fullPassage, perDir)
}

// extUnknown is studioUnknown for GUFI's common tables: words standing
// together in a chunk of ext_bm25, the last vector of an asset of the
// file (of the models searched, model on c) a whole passage, or vectors
// none of which was measured while the folder holds more than perDir.
// Vectors the Studio writes in these tables cover every chunk, so their
// last is never whole but by chance.
func extUnknown(entries, model string, perDir int) string {
	keys := "(" + InodeText("c.inode") + ", CAST(c.mtime AS INT64))"
	return "INSERT INTO t WITH fu AS MATERIALIZED (SELECT " + InodeText("e.inode") + " AS ie, e.mtime AS mt, " + filePath + " AS p, e.name AS n FROM " + entries + " e WHERE " + filePath + " IN (SELECT p FROM t WHERE k = 'f') LIMIT -1), " +
		"lv AS MATERIALIZED (SELECT " + InodeText("c.inode") + " AS i, CAST(c.mtime AS INT64) AS m, max(c.chunk_id), length(c.chunk_content) AS L FROM extdb.ext_vectors c WHERE " + model + " AND " + keys + " IN (SELECT ie, mt FROM fu) GROUP BY c.asset_id) " +
		"SELECT 'u', 0, p, n, 0, 0, '' FROM fu WHERE (ie, mt) IN (SELECT " + InodeText("inode") + ", CAST(mtime AS INT64) FROM extdb.ext_bm25 WHERE ext_bm25 MATCH (SELECT e FROM " + togetherView + ")) " +
		fmt.Sprintf("AND ((ie, mt) IN (SELECT i, m FROM lv WHERE L >= %d) OR ((ie, mt) IN (SELECT i, m FROM lv) AND p NOT IN (SELECT p FROM t WHERE k GLOB 'v*') AND (SELECT count(*) FROM extdb.ext_vectors c WHERE %s) > %d));", fullPassage, model, perDir)
}
