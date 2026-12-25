package extdb

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"math/bits"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/dbstamp"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// A write stopped partway (a restart, a crash) leaves the shards it put in
// place; the next write keeps those it can prove are what it would write
// (ShardOptions.Keep), and writes every other again.

// shardRef is the schema of a shard written now, without ext_vectors: each
// object's type, name, table and SQL. It is read from one made once per
// fill.
type shardRef []string

func makeShardRef(prefix string, spread func(uint64) *sql.DB, extraInfo string) (shardRef, error) {
	dir, err := os.MkdirTemp("", "extdb-ref-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	ps, err := writeShard(filepath.Join(dir, "ref.db"), prefix, nil, spread, extraInfo, 0o600, false)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", sqliteuri.File(ps.tmp, "mode=ro"))
	if err != nil {
		return nil, err
	}
	defer db.Close()
	ref, _, err := shardSchema(db)
	return ref, err
}

// shardSchema is a shard's objects but ext_vectors' (each's type, name,
// table and SQL), and those, each's SQL by its name.
func shardSchema(db *sql.DB) (plain []string, vectors map[string]string, err error) {
	// sqlite_sequence is SQLite's own, made by a first row. The stamp
	// says which db.db a shard was written from, not what it holds.
	rows, err := db.Query("SELECT type, name, tbl_name, coalesce(sql, '') FROM sqlite_master WHERE name <> 'sqlite_sequence' AND tbl_name <> '" + dbstamp.Table + "' ORDER BY type, name")
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	vectors = map[string]string{}
	for rows.Next() {
		var typ, name, tbl, text string
		if err := rows.Scan(&typ, &name, &tbl, &text); err != nil {
			return nil, nil, err
		}
		if strings.HasPrefix(name, "ext_vectors") || strings.HasPrefix(tbl, "ext_vectors") {
			vectors[name] = text
			continue
		}
		plain = append(plain, strings.Join([]string{typ, name, tbl, text}, "\x00"))
	}
	return plain, vectors, rows.Err()
}

// shardsProven says whether dir's shards in place are what the fill would
// write now from want (each shard's files) and mode (each shard's mode),
// so they can be kept as they are: the same shards, no other; each whole
// (quick_check), of that mode and of its files' owner where this account
// may give it; its schema a shard's written now; each of its files'
// ext_assets row and ext_bm25 chunks those of the spread tree; and, with
// vec, as many vectors as gufi_sqlite3 would make of the spread tree's,
// declared with the chunk size their number gives. Its counts are the
// shards'.
func shardsProven(dir, prefix string, mine *regexp.Regexp, want map[string][]indexFile, mode map[string]os.FileMode, spread func(uint64) *sql.DB, extraInfo string, vec bool, ref shardRef) (ShardStats, bool) {
	var kept ShardStats
	entries, err := os.ReadDir(dir)
	if err != nil {
		return kept, false
	}
	have := map[string]bool{}
	for _, e := range entries {
		if mine.MatchString(e.Name()) || legacyShard.MatchString(e.Name()) || strings.HasSuffix(e.Name(), ".db.tmp") {
			have[e.Name()] = true
		}
	}
	if len(have) != len(want) || len(want) == 0 {
		return kept, false
	}
	for name, files := range want {
		if !have[name] {
			return kept, false
		}
		file := filepath.Join(dir, name)
		fi, err := os.Lstat(file)
		if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != mode[name].Perm() {
			return kept, false
		}
		if uid, gid, ok := ownerOf(fi); ok && len(files) > 0 && (uid != files[0].uid || gid != files[0].gid) && canChown(files[0].uid, files[0].gid) {
			return kept, false
		}
		n, vecs, ok := shardMatches(file, files, spread, extraInfo, vec, ref)
		if !ok {
			return kept, false
		}
		kept.Shards++
		kept.Files += n
		if vecs {
			kept.Vectors++
		}
	}
	return kept, true
}

// shardMatches is shardsProven for one shard and its files. It compares
// a digest of each row on either side, read one row at a time, and of
// vec0's vectors one chunk at a time, so a folder of many vectors is
// proven in little memory.
func shardMatches(file string, files []indexFile, spread func(uint64) *sql.DB, extraInfo string, vec bool, ref shardRef) (int, bool, bool) {
	openedForTest(file)
	db, err := sql.Open("sqlite", sqliteuri.File(file, "mode=ro&_pragma=busy_timeout(30000)"))
	if err != nil {
		return 0, false, false
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var check string
	if db.QueryRow("PRAGMA quick_check").Scan(&check) != nil || check != "ok" {
		return 0, false, false
	}
	plain, vectors, err := shardSchema(db)
	if err != nil || !slices.Equal(plain, []string(ref)) {
		return 0, false, false
	}
	// Each file's records, as the spread tree has them now.
	var want, got []digest
	copied, made := 0, []madeRow(nil)
	for _, f := range files {
		src := spread(f.inode)
		if src == nil {
			return 0, false, false
		}
		assets, err := digestsOf(src, "SELECT "+assetCols+" FROM ext_assets WHERE inode = ? AND mtime = ? AND extra_info IS ?", InodeArg(f.inode), f.mtime, extraInfo)
		if err != nil || len(assets) == 0 {
			return 0, false, false
		}
		want = append(want, assets...)
		ids, err := rawColumn(src, "SELECT asset_id FROM ext_assets WHERE inode = ? AND mtime = ? AND extra_info IS ?", InodeArg(f.inode), f.mtime, extraInfo)
		if err != nil {
			return 0, false, false
		}
		for _, id := range ids {
			chunks, err := digestsOf(src, "SELECT "+bm25Cols+" FROM ext_bm25 WHERE asset_id = ?", id)
			if err != nil {
				return 0, false, false
			}
			want = append(want, chunks...)
			if vec {
				c, m, err := vectorRowsOf(src, id, extraInfo)
				if err != nil {
					return 0, false, false
				}
				copied += c
				made = append(made, m...)
			}
		}
	}
	assets, err := digestsOf(db, "SELECT "+assetCols+" FROM ext_assets")
	if err != nil {
		return 0, false, false
	}
	got = append(got, assets...)
	chunks, err := digestsOf(db, "SELECT "+bm25Cols+" FROM ext_bm25")
	if err != nil {
		return 0, false, false
	}
	got = append(got, chunks...)
	if !sameDigests(want, got) {
		return 0, false, false
	}
	// Its vectors: none where none would be made, else those made, in a
	// table and view as VecShards declares them for the number copied.
	if len(made) == 0 && copied == 0 {
		return len(assets), false, len(vectors) == 0
	}
	table, view := vectorsWant(vecChunkSize(copied))
	if table == "" || view == "" || vectors["ext_vectors"] != table || vectors["ext_vectors_v"] != view {
		return 0, false, false
	}
	have, err := shardVectors(db, table)
	if err != nil || !sameDigests(numbered(made), have) {
		return 0, false, false
	}
	return len(assets), true, true
}

// vectorsWant is the SQL SQLite keeps for ext_vectors and ext_vectors_v
// where VecShards makes them with a chunk size of chunk: VectorsSchema's
// statements, without IF NOT EXISTS (SQLite leaves out that and the
// attached schema's name).
func vectorsWant(chunk int) (table, view string) {
	stmt := func(start string) string {
		i := strings.Index(VectorsSchema, start)
		if i < 0 {
			return ""
		}
		rest := VectorsSchema[i:]
		j := strings.IndexByte(rest, ';')
		if j < 0 {
			return ""
		}
		return strings.Replace(rest[:j], " IF NOT EXISTS", "", 1)
	}
	table = stmt("CREATE VIRTUAL TABLE IF NOT EXISTS ext_vectors ")
	if strings.Count(table, vectorsDecl) != 1 {
		return "", ""
	}
	table = strings.Replace(table, vectorsDecl, fmt.Sprintf("%s, chunk_size=%d", vectorsDecl, chunk), 1)
	return table, stmt("CREATE VIEW IF NOT EXISTS ext_vectors_v ")
}

// digest is a row as compared: a SHA-256 of its values.
type digest [sha256.Size]byte

// rowHash makes a row's digest of its values, each with its length first,
// so that no two rows run together alike.
type rowHash struct{ h hash.Hash }

func newRowHash() rowHash { return rowHash{sha256.New()} }

func (r rowHash) add(s string) {
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(len(s)))
	r.h.Write(n[:])
	io.WriteString(r.h, s)
}

// addPadded adds b as size bytes, zeros after it.
func (r rowHash) addPadded(b []byte, size int) {
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(size))
	r.h.Write(n[:])
	r.h.Write(b)
	for rest := size - len(b); rest > 0; rest -= len(zeros) {
		r.h.Write(zeros[:min(rest, len(zeros))])
	}
}

var zeros [4096]byte

func (r rowHash) sum() (d digest) {
	r.h.Sum(d[:0])
	return d
}

// textDigest is a long value's digest, which a vector's row holds in its
// place (vecInner), so a folder's passages need not be held at once.
func textDigest(s string) digest {
	return sha256.Sum256([]byte(s))
}

// sameDigests is whether two lists hold the same digests, as many times
// each, in any order. It sorts both.
func sameDigests(a, b []digest) bool {
	if len(a) != len(b) {
		return false
	}
	cmp := func(x, y digest) int { return bytes.Compare(x[:], y[:]) }
	slices.SortFunc(a, cmp)
	slices.SortFunc(b, cmp)
	return slices.Equal(a, b)
}

// vecInner is a vector row's digest but for its embedding_id (vecAux's
// columns but that one, as valueText gives them, the passage's text by its
// digest), with its embedding's bytes at StoredDims.
func vecInner(extraInfo, outer, asset, chunkID, page string, text digest, embedding []byte) digest {
	h := newRowHash()
	for _, v := range []string{extraInfo, outer, asset, chunkID, page, string(text[:])} {
		h.add(v)
	}
	h.addPadded(embedding, 4*StoredDims)
	return h.sum()
}

// vecRow is a vector row's digest with its embedding_id.
func vecRow(inner digest, embeddingID int64) digest {
	h := newRowHash()
	h.add(string(inner[:]))
	h.add(valueText(embeddingID))
	return h.sum()
}

// madeRow is a row gufi_sqlite3 would make (vectorRowsOf): what orders it
// and its digest but for its embedding_id.
type madeRow struct {
	asset            string
	chunkID, passage int64
	inner            digest
}

// numbered is the digests of the rows made, each with the embedding_id
// VecShards gives it: their number in its order.
func numbered(made []madeRow) []digest {
	sort.SliceStable(made, func(i, j int) bool {
		a, b := made[i], made[j]
		if a.asset != b.asset {
			return a.asset < b.asset
		}
		if a.chunkID != b.chunkID {
			return a.chunkID < b.chunkID
		}
		return a.passage < b.passage
	})
	out := make([]digest, len(made))
	for i, m := range made {
		out[i] = vecRow(m.inner, int64(i+1))
	}
	return out
}

// vecAux are the ext_vectors columns compared, as vec0 keeps them beside
// each vector (its + columns). The others (inode, mtime, the mechanism,
// model and dimensions) are in vec0's packed metadata: the file's
// ext_assets row gives the first two, and a shard is kept only while the
// library's model is the one its vectors were made with (Keep).
var vecAux = []string{"extra_info", "outer_file_uuid", "asset_id", "embedding_id", "chunk_id", "page_number", "chunk_content"}

// vectorRowsOf is how many of an asset's vectors the spread tree holds
// (copied into a shard), and the rows gufi_sqlite3 makes of them
// (VecShards: each joined to the asset's record, with a passage of its
// own or of an ext_bm25 chunk), each by its digest but for embedding_id,
// which the shard's order gives (numbered). Its passages are held by
// their digests, read once.
func vectorRowsOf(src *sql.DB, assetID any, extraInfo string) (int, []madeRow, error) {
	var has int
	src.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'studio_vectors'").Scan(&has)
	if has == 0 {
		return 0, nil, nil
	}
	var col, pass int
	src.QueryRow("SELECT count(*) FROM pragma_table_info('studio_vectors') WHERE name = 'chunk_content'").Scan(&col)
	src.QueryRow("SELECT count(*) FROM pragma_table_info('studio_vectors') WHERE name = 'passage'").Scan(&pass)
	content, passage := "chunk_content", "passage"
	if col == 0 {
		content = "NULL"
	}
	if pass == 0 {
		passage = "0"
	}
	outers := map[string]bool{}
	ous, err := rawColumn(src, "SELECT outer_file_uuid FROM ext_assets WHERE asset_id = ? AND extra_info IS ?", assetID, extraInfo)
	if err != nil {
		return 0, nil, err
	}
	for _, o := range ous {
		outers[valueText(o)] = true
	}
	type chunk struct {
		page    string
		content digest
	}
	chunks := map[int64][]chunk{}
	crows, err := src.Query("SELECT chunk_sequence, page_start, content FROM ext_bm25 WHERE asset_id = ?", assetID)
	if err != nil {
		return 0, nil, err
	}
	for crows.Next() {
		var seq int64
		var page, text any
		if err := crows.Scan(&seq, &page, &text); err != nil {
			crows.Close()
			return 0, nil, err
		}
		chunks[seq] = append(chunks[seq], chunk{valueText(page), textDigest(valueText(text))})
	}
	crows.Close()
	if err := crows.Err(); err != nil {
		return 0, nil, err
	}
	rows, err := src.Query("SELECT asset_id, outer_file_uuid, chunk_id, "+passage+", embedding, "+content+" FROM studio_vectors WHERE asset_id = ?", assetID)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	copied := 0
	var made []madeRow
	ei := valueText(extraInfo)
	for rows.Next() {
		var asset, outer, own any
		var chunkID, p int64
		var emb []byte
		if err := rows.Scan(&asset, &outer, &chunkID, &p, &emb, &own); err != nil {
			return 0, nil, err
		}
		copied++
		if !outers[valueText(outer)] {
			continue
		}
		var of []chunk
		if p >= 0 {
			of = chunks[chunkID]
		}
		if len(of) == 0 {
			if own == nil {
				continue
			}
			of = []chunk{{page: valueText(nil)}}
		}
		if len(emb) > 4*StoredDims {
			return 0, nil, fmt.Errorf("a vector of %d bytes", len(emb))
		}
		at, ot, ct := valueText(asset), valueText(outer), valueText(chunkID)
		var ownText digest
		if own != nil {
			ownText = textDigest(valueText(own))
		}
		for _, c := range of {
			text := ownText
			if own == nil {
				text = c.content
			}
			made = append(made, madeRow{asset: at, chunkID: chunkID, passage: p, inner: vecInner(ei, ot, at, ct, c.page, text, emb)})
		}
	}
	return copied, made, rows.Err()
}

var auxCol = regexp.MustCompile(`(?m)^\s*\+(\w+)\s`)

// shardVectors is the digests of a shard's ext_vectors rows (vecRow),
// read from the tables vec0 keeps them in (decl is its declaration): each
// live row's + columns and its vector's bytes in its chunk, one chunk held
// at a time. Any other shape is an error, as are vectors marked live that
// no row names.
func shardVectors(db *sql.DB, decl string) ([]digest, error) {
	aux := map[string]string{}
	for i, m := range auxCol.FindAllStringSubmatch(decl, -1) {
		aux[m[1]] = fmt.Sprintf("x.value%02d", i)
	}
	var sel []string
	for _, c := range vecAux {
		a, ok := aux[c]
		if !ok {
			return nil, fmt.Errorf("no column %s", c)
		}
		sel = append(sel, a)
	}
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	// Every vector marked live in a chunk is a row's.
	live := 0
	vrows, err := conn.QueryContext(ctx, "SELECT validity FROM ext_vectors_chunks")
	if err != nil {
		return nil, err
	}
	for vrows.Next() {
		var v []byte
		if err := vrows.Scan(&v); err != nil {
			vrows.Close()
			return nil, err
		}
		for _, b := range v {
			live += bits.OnesCount8(b)
		}
	}
	vrows.Close()
	if err := vrows.Err(); err != nil {
		return nil, err
	}
	const size = 4 * StoredDims
	// The rows in rowid order, which is their chunks' order as vec0
	// writes them: a chunk is read when the rows come to it.
	rows, err := conn.QueryContext(ctx, "SELECT r.id IS NULL, r.chunk_id, r.chunk_offset, "+strings.Join(sel, ", ")+" FROM ext_vectors_rowids r LEFT JOIN ext_vectors_auxiliary x ON x.rowid = r.rowid ORDER BY r.rowid")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	at := int64(-1)
	var vectors, validity []byte
	var out []digest
	for rows.Next() {
		var plain bool
		var chunkID, off int64
		vals := make([]any, len(vecAux))
		ptrs := []any{&plain, &chunkID, &off}
		for i := range vals {
			ptrs = append(ptrs, &vals[i])
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		if chunkID != at || vectors == nil {
			vectors, validity = nil, nil
			err := conn.QueryRowContext(ctx, "SELECT c.validity, v.vectors FROM ext_vectors_chunks c JOIN ext_vectors_vector_chunks00 v ON v.rowid = c.chunk_id WHERE c.chunk_id = ?", chunkID).Scan(&validity, &vectors)
			if err != nil {
				return nil, fmt.Errorf("vector row in chunk %d at %d: %v", chunkID, off, err)
			}
			at = chunkID
		}
		if !plain || off < 0 || (off+1)*size > int64(len(vectors)) || off/8 >= int64(len(validity)) || validity[off/8]&(1<<(off%8)) == 0 {
			return nil, fmt.Errorf("vector row in chunk %d at %d", chunkID, off)
		}
		var t [7]string
		for i, v := range vals {
			if vecAux[i] != "chunk_content" {
				t[i] = valueText(v)
			}
		}
		var embeddingID int64
		switch v := vals[3].(type) {
		case int64:
			embeddingID = v
		default:
			return nil, fmt.Errorf("embedding_id %s", valueText(v))
		}
		inner := vecInner(t[0], t[1], t[2], t[4], t[5], textDigest(valueText(vals[6])), vectors[off*size:(off+1)*size])
		out = append(out, vecRow(inner, embeddingID))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if live != len(out) {
		return nil, fmt.Errorf("%d vectors live in chunks, %d rows", live, len(out))
	}
	return out, nil
}

// valueText is a value as compared: its type and text, bytes as text.
func valueText(v any) string {
	if b, ok := v.([]byte); ok {
		v = string(b)
	}
	return fmt.Sprintf("%T:%v", v, v)
}

// rawColumn is a query's one column, as SQLite gives it.
func rawColumn(db *sql.DB, q string, args ...any) ([]any, error) {
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []any
	for rows.Next() {
		var v any
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// digestsOf is a digest of each of a query's rows (one row held at a
// time), its values as text: an inode as GUFI's format keeps it, and a
// file's provenance without the distance metric its shard's vectors set
// (VecShards).
func digestsOf(db *sql.DB, q string, args ...any) ([]digest, error) {
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	var out []digest
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		h := newRowHash()
		for i, v := range vals {
			switch {
			case cols[i] == "inode":
				v = inodeValue(v)
			case cols[i] == "indexing_provenance":
				v = withoutMetric(v)
			}
			if b, ok := v.([]byte); ok {
				v = string(b)
			}
			h.add(fmt.Sprintf("%T:%v", v, v))
		}
		out = append(out, h.sum())
	}
	return out, rows.Err()
}

// withoutMetric is a provenance without $.semantic.distance_metric.
func withoutMetric(v any) any {
	var s string
	switch x := v.(type) {
	case string:
		s = x
	case []byte:
		s = string(x)
	default:
		return v
	}
	var m map[string]any
	if json.Unmarshal([]byte(s), &m) != nil {
		return s
	}
	if sem, ok := m["semantic"].(map[string]any); ok {
		delete(sem, "distance_metric")
	}
	b, _ := json.Marshal(m)
	return string(b)
}
