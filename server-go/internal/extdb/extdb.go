// Package extdb writes extracted text in GUFI's common external database
// schema (ext_assets and the fts5 table ext_bm25, with their views; see
// schema.sql), which GUFI's examples publish and the Studio's search
// already reads beside each directory's db.db.
//
// What it writes here is the extraction artifact: one SQLite file holding
// the text of a set of files, each keyed by inode, mtime and extra_info,
// with no paths in it, so it stays valid when files are renamed and can be
// loaded into any index of the same files. A loader puts its rows into the
// spread tree and from there into the index's permission shards, named as
// GUFI names them (ext_ur.db, ext_gr.db, ext_or.db, ext_<uid>_<gid>.db).
// Beside the schema's tables an artifact has
// studio_extract_files, one row per file looked at, with what came of it,
// so a run stopped part way, or a job of an array that ran again, goes on
// where it left off.
package extdb

import (
	"crypto/sha1"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
	_ "modernc.org/sqlite"
)

// Prefix is the prefix family the Studio writes: the first parameter of
// GUFI's --external-copy, and the start of every shard's name (ext_ur.db).
// Nothing in it is the Studio's own, so GUFI's queries read it as written.
const Prefix = "ext"

// LegacyPrefix is the prefix the Studio writes unless the GUFI common
// external database preview is on (studio_UR_501_20.db shards, a spread
// tree under studio/, an empty extra_info, LegacySchema). Everything here
// that writes takes a prefix, and LegacyPrefix gives exactly what the
// Studio wrote before the preview; any other prefix gives GUFI main's
// names and schema. A library written with Prefix is not written with
// LegacyPrefix again.
const LegacyPrefix = "studio"

// Legacy says whether a prefix is written in the Studio's earlier format.
func Legacy(prefix string) bool { return prefix == LegacyPrefix || prefix == "" }

// LegacySchema is the .sql of LegacyPrefix: the tables and views the
// Studio wrote before the preview, unchanged.
//
//go:embed schema_studio.sql
var LegacySchema string

// Schema is the prefix's .sql: the tables and views of each spread tree
// db and permission shard, but for ext_vectors (VectorsSchema).
//
//go:embed schema.sql
var Schema string

// VectorsSchema makes ext_vectors, a vec0 table, and its view. Only a
// SQLite with sqlite-vec runs it (gufi_sqlite3).
//
//go:embed vectors.sql
var VectorsSchema string

// VectorsMetric is the distance_metric ext_vectors is declared with, as
// GUFI's schema declares it (cosine before). On the unit vectors it holds,
// L2 and cosine rank alike, and search works each distance out again from
// the vectors, so shards declared either way are read together.
const VectorsMetric = "L2"

// vectorsDecl is the declaration in VectorsSchema that VecShards gives
// each shard's chunk size to.
var vectorsDecl = "distance_metric=" + VectorsMetric

// declaredMetric is, in SQL, the distance_metric a shard's ext_vectors
// was declared with (attached as d): vec0's default, L2, when it names
// none.
const declaredMetric = "(SELECT CASE WHEN lower(sql) LIKE '%distance_metric=cosine%' THEN 'cosine' WHEN lower(sql) LIKE '%distance_metric=l1%' THEN 'L1' ELSE 'L2' END " +
	"FROM d.sqlite_master WHERE name = 'ext_vectors')"

// PrefixTables are the tables of the prefix that carry records, as the
// prefixtables configuration lists them.
var PrefixTables = []string{"ext_assets", "ext_bm25", "ext_vectors"}

// prefixTables are a prefix's PrefixTables: LegacyPrefix has no vectors.
func prefixTables(prefix string) []string {
	if Legacy(prefix) {
		return []string{"ext_assets", "ext_bm25"}
	}
	return PrefixTables
}

// schemaOf is the .sql a prefix's dbs are written with.
func schemaOf(prefix string) string {
	if Legacy(prefix) {
		return LegacySchema
	}
	return Schema
}

// vecRowsTable holds vectors where no sqlite-vec is, in an artifact and a
// spread tree db: each chunk's vector at its native dimensions, at unit
// length. A shard gets them in ext_vectors (VectorsSchema).
// chunk_content, when set, is the text the vector was made from, where
// that is not the ext_bm25 chunk of the same number (a folder library's
// vectors are of the passages its search by meaning cut).
const vecRowsTable = `CREATE TABLE IF NOT EXISTS studio_vectors (asset_id TEXT NOT NULL, outer_file_uuid TEXT NOT NULL, chunk_id INTEGER NOT NULL,
 passage INTEGER NOT NULL DEFAULT 0, vector_mechanism TEXT NOT NULL, vector_model_name TEXT NOT NULL, vector_native_dimensions INTEGER NOT NULL, embedding BLOB NOT NULL, chunk_content TEXT,
 PRIMARY KEY (asset_id, chunk_id, passage, vector_mechanism, vector_model_name)) WITHOUT ROWID;`

// oldViews are the views of the schema the Studio wrote before GUFI main's;
// a db that has ext_assets_by_file_flat_v has them, and they are dropped
// before Schema makes the new ones.
const oldViews = "DROP VIEW IF EXISTS ext_assets_by_file_flat_v; DROP VIEW IF EXISTS ext_assets_by_file_v; DROP VIEW IF EXISTS ext_bm25_v;"

// schemaFor is the SQL that brings a db's schema up to date: Schema, after
// dropping the old views where it has them; for LegacyPrefix,
// LegacySchema, as the Studio wrote it before.
func schemaFor(prefix string, q interface {
	QueryRow(string, ...any) *sql.Row
}) string {
	if Legacy(prefix) {
		return LegacySchema
	}
	var n int
	q.QueryRow("SELECT count(*) FROM sqlite_master WHERE type = 'view' AND name = 'ext_assets_by_file_flat_v'").Scan(&n)
	if n > 0 {
		return oldViews + "\n" + Schema
	}
	return Schema
}

// filesTable is the artifact's own table of outcomes.
const filesTable = `CREATE TABLE IF NOT EXISTS studio_extract_files (inode TEXT NOT NULL, mtime INTEGER NOT NULL, extra_info TEXT NOT NULL,
 size INTEGER, state TEXT NOT NULL, reader TEXT, chunks INTEGER NOT NULL DEFAULT 0, chars INTEGER NOT NULL DEFAULT 0, error TEXT, at INTEGER NOT NULL,
 PRIMARY KEY (inode, mtime, extra_info)) WITHOUT ROWID;`

// Key identifies one version of one file: its inode (unsigned, as the
// file system gives it), its mtime in seconds, and the extra_info string
// that makes the pair unique.
type Key struct {
	Inode     uint64
	Mtime     int64
	ExtraInfo string
}

// FileUUID is the file's outer_file_uuid: the same for the same key in
// every run, so a second extraction replaces the first and never adds to
// it. It has the form of a name-based (version 5) UUID.
func (k Key) FileUUID() string {
	h := sha1.Sum([]byte("studio\x00" + strconv.FormatUint(k.Inode, 10) + "\x00" + strconv.FormatInt(k.Mtime, 10) + "\x00" + k.ExtraInfo))
	h[6] = h[6]&0x0f | 0x50
	h[8] = h[8]&0x3f | 0x80
	s := hex.EncodeToString(h[:16])
	return s[0:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:32]
}

// The states of studio_extract_files.
const (
	StateText    = "text"    // read; its text is in ext_bm25
	StateEmpty   = "empty"   // read, and no text came of it
	StateSkipped = "skipped" // nothing here reads files of its kind
	StateChanged = "changed" // the file is not the version listed
	StateMissing = "missing" // the file could not be opened
	StateFailed  = "failed"  // a reader failed on it
)

// Final reports whether a state stands until the file changes. Only
// text does: a file left empty, skipped or failed may give text once a
// helper is installed or a reader is fixed, so a run with retry reads
// every file in another state again.
func Final(state string) bool { return state == StateText }

// File is what one file's extraction gave.
type File struct {
	Key
	Size  int64
	State string
	// Reader is the kind of reader that read it (text, downmark, native,
	// image, external), and the asset's route.
	Reader   string
	Mimetype string
	// Provenance is the asset's indexing_provenance, and Metadata its
	// file_metadata: JSON, or empty for NULL.
	Provenance string
	Metadata   string
	Chunks     []Chunk
	// Vectors are the file's vectors, made elsewhere (a folder library's
	// search by meaning); a legacy artifact keeps none.
	Vectors []Vector
	Err     string
}

// Vector is one chunk's vector: its native dimensions as little-endian
// float32 at unit length, the model that made it, and the text it was made
// from where that is not the ext_bm25 chunk numbered ChunkID.
type Vector struct {
	ChunkID int
	// Passage is the passage of the chunk this vector was made from: 0 up
	// when ChunkID names an ext_bm25 chunk. -1 when ChunkID is a folder
	// passage's own sequence, as a folder library's vectors are.
	Passage   int
	ModelName string
	Dims      int
	Embedding []byte
	Content   string
}

// Artifact is an extraction artifact open for writing. It is not safe
// for concurrent use: one writer puts every file.
type Artifact struct {
	db      *sql.DB
	tx      *sql.Tx
	pending int
	last    time.Time
	// CommitEvery is how many files go into one transaction, and
	// CommitAfter the longest a transaction stays open; whichever comes
	// first. A stopped run loses at most that much work.
	CommitEvery int
	CommitAfter time.Duration
	// legacy is an artifact of LegacyPrefix: no vectors, no
	// file_metadata, LegacySchema.
	legacy bool
}

// Create opens the artifact at path for Prefix, making it and its tables
// when missing, and bringing an earlier one's schema up to date.
func Create(path string) (*Artifact, error) { return CreateAs(path, Prefix) }

// CreateAs opens the artifact at path for a prefix: LegacyPrefix opens it
// as the Studio did before the preview, and changes nothing else in it.
func CreateAs(path, prefix string) (*Artifact, error) {
	db, err := sql.Open("sqlite", sqliteuri.File(path, "_pragma=busy_timeout(60000)&_pragma=synchronous(NORMAL)"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	legacy := Legacy(prefix)
	if err := upgradeInodes(db, schemaFor(prefix, db)); err != nil {
		db.Close()
		return nil, fmt.Errorf("extdb: %s: %w", path, err)
	}
	schema := schemaFor(prefix, db) + "\n" + filesTable
	if !legacy {
		schema += "\n" + vecRowsTable + "\n" + vecContentColumn(db) + "\n" + vecPassageColumn(db)
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("extdb: %s: %w", path, err)
	}
	return &Artifact{db: db, CommitEvery: 100, CommitAfter: 5 * time.Second, legacy: legacy}, nil
}

// upgradeInodes moves an artifact written with INTEGER inodes to text
// inodes (textInodes), in a transaction of its own.
func upgradeInodes(db *sql.DB, schema string) error {
	if inodeType(db, "ext_assets") != "INTEGER" && inodeType(db, "studio_extract_files") != "INTEGER" {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	if _, err := textInodes(tx, schema); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// vecContentColumn adds studio_vectors' chunk_content to a db made before
// it had one; "" where it has it or has no studio_vectors yet.
func vecContentColumn(q interface {
	QueryRow(string, ...any) *sql.Row
}) string {
	var has, col int
	q.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'studio_vectors'").Scan(&has)
	q.QueryRow("SELECT count(*) FROM pragma_table_info('studio_vectors') WHERE name = 'chunk_content'").Scan(&col)
	if has > 0 && col == 0 {
		return "ALTER TABLE studio_vectors ADD COLUMN chunk_content TEXT;"
	}
	return ""
}

// vecPassageColumn brings studio_vectors' key to the passage it holds, for
// a db made before a chunk was embedded as several passages: the rows it
// has become the first passage, and the next pass embeds the rest. A key
// cannot be altered, so the table is made again. "" where it has the
// column or no studio_vectors yet.
func vecPassageColumn(q interface {
	QueryRow(string, ...any) *sql.Row
}) string {
	var has, col int
	q.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'studio_vectors'").Scan(&has)
	q.QueryRow("SELECT count(*) FROM pragma_table_info('studio_vectors') WHERE name = 'passage'").Scan(&col)
	if has == 0 || col > 0 {
		return ""
	}
	return "ALTER TABLE studio_vectors RENAME TO studio_vectors_old;\n" + vecRowsTable + "\n" +
		"INSERT INTO studio_vectors (asset_id, outer_file_uuid, chunk_id, passage, vector_mechanism, vector_model_name, vector_native_dimensions, embedding, chunk_content) " +
		"SELECT asset_id, outer_file_uuid, chunk_id, 0, vector_mechanism, vector_model_name, vector_native_dimensions, embedding, chunk_content FROM studio_vectors_old;\n" +
		"DROP TABLE studio_vectors_old;"
}

// States are the files recorded so far, with their states.
func (a *Artifact) States() (map[Key]string, error) {
	rows, err := a.db.Query("SELECT inode, mtime, extra_info, state FROM studio_extract_files")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[Key]string{}
	for rows.Next() {
		var k Key
		var ino any
		var s string
		if err := rows.Scan(&ino, &k.Mtime, &k.ExtraInfo, &s); err != nil {
			return nil, err
		}
		n, ok := InodeOf(ino)
		if !ok {
			continue
		}
		k.Inode = n
		out[k] = s
	}
	return out, rows.Err()
}

// Chunks are the text chunks the artifact holds for a key, in order.
func (a *Artifact) Chunks(k Key) ([]Chunk, error) {
	q := "SELECT CAST(chunk_sequence AS INTEGER), CAST(start_position AS INTEGER), CAST(end_position AS INTEGER), content FROM ext_bm25 WHERE asset_id = ? ORDER BY 1"
	var rows *sql.Rows
	var err error
	if a.tx != nil {
		rows, err = a.tx.Query(q, k.FileUUID())
	} else {
		rows, err = a.db.Query(q, k.FileUUID())
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Chunk
	for rows.Next() {
		var c Chunk
		if err := rows.Scan(&c.Seq, &c.Start, &c.End, &c.Text); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (a *Artifact) begin() error {
	if a.tx != nil {
		return nil
	}
	tx, err := a.db.Begin()
	if err != nil {
		return err
	}
	a.tx, a.pending, a.last = tx, 0, time.Now()
	return nil
}

// Put records one file and, when it has text, its asset and chunks,
// replacing whatever the artifact held for its key.
func (a *Artifact) Put(f File) error {
	if f.State == "" {
		return errors.New("extdb: a file needs a state")
	}
	if err := a.begin(); err != nil {
		return err
	}
	tx := a.tx
	id := f.FileUUID()
	// A key put before (a retry) loses its old rows first. ext_bm25 is
	// matched by its asset, which the key alone decides. Its asset_id is
	// an fts5 column with no index, so each delete reads the whole table:
	// done for every file, an export took time with the square of the
	// files. A file's chunks are put only with its asset, and go with or
	// before it, so a file ext_assets does not hold has none to delete.
	var held int
	if err := tx.QueryRow("SELECT EXISTS (SELECT 1 FROM ext_assets WHERE asset_id = ?)", id).Scan(&held); err != nil {
		return err
	}
	if held == 1 {
		if _, err := tx.Exec("DELETE FROM ext_bm25 WHERE asset_id = ?", id); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM ext_assets WHERE asset_id = ?", id); err != nil {
			return err
		}
	}
	if !a.legacy {
		if _, err := tx.Exec("DELETE FROM studio_vectors WHERE asset_id = ?", id); err != nil {
			return err
		}
	}
	chars := 0
	if f.State == StateText {
		var prov any
		if f.Provenance != "" {
			prov = f.Provenance
		}
		var mime any
		if f.Mimetype != "" {
			mime = f.Mimetype
		}
		var meta any
		if f.Metadata != "" && !a.legacy {
			meta = f.Metadata
		}
		// One asset per file, the file itself: its asset_id is its
		// outer_file_uuid, as GUFI gives a file's own asset, and every
		// chunk and vector of the file joins to it.
		if _, err := tx.Exec("INSERT INTO ext_assets (inode, mtime, extra_info, outer_file_uuid, asset_id, component_type, member_path_json, file_metadata, indexing_provenance, mimetype, asset_route) VALUES (?, ?, ?, ?, ?, 'file', '[]', ?, ?, ?, ?)",
			InodeArg(f.Inode), f.Mtime, f.ExtraInfo, id, id, meta, prov, mime, f.Reader); err != nil {
			return err
		}
		st, err := tx.Prepare("INSERT INTO ext_bm25 (inode, mtime, extra_info, outer_file_uuid, asset_id, chunk_sequence, start_position, end_position, content) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)")
		if err != nil {
			return err
		}
		for _, c := range f.Chunks {
			if _, err := st.Exec(InodeArg(f.Inode), f.Mtime, f.ExtraInfo, id, id, c.Seq, c.Start, c.End, c.Text); err != nil {
				st.Close()
				return err
			}
			chars += c.End - c.Start
		}
		st.Close()
		if !a.legacy {
			for _, v := range f.Vectors {
				var content any
				if v.Content != "" {
					content = v.Content
				}
				if _, err := tx.Exec("INSERT OR REPLACE INTO studio_vectors ("+vecRowCols+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
					id, id, v.ChunkID, v.Passage, Mechanism, v.ModelName, v.Dims, v.Embedding, content); err != nil {
					return err
				}
			}
		}
	}
	var errText any
	if f.Err != "" {
		errText = f.Err
	}
	if _, err := tx.Exec("INSERT OR REPLACE INTO studio_extract_files (inode, mtime, extra_info, size, state, reader, chunks, chars, error, at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		InodeArg(f.Inode), f.Mtime, f.ExtraInfo, f.Size, f.State, f.Reader, len(f.Chunks), chars, errText, time.Now().Unix()); err != nil {
		return err
	}
	a.pending++
	if a.pending >= a.CommitEvery || time.Since(a.last) >= a.CommitAfter {
		return a.Commit()
	}
	return nil
}

// Commit writes the files put so far.
func (a *Artifact) Commit() error {
	if a.tx == nil {
		return nil
	}
	err := a.tx.Commit()
	a.tx = nil
	return err
}

// Close commits and closes the artifact.
func (a *Artifact) Close() error {
	err := a.Commit()
	if cerr := a.db.Close(); err == nil {
		err = cerr
	}
	return err
}

// PagesKeys adds to a file's file_metadata and indexing_provenance what
// its record says of a PDF whose pages were not all read (a long scanned
// document): its page count in file_metadata ("pages"), and in
// indexing_provenance ("text_pages") the pages not read, with why, as the
// record's comment gives them ("31-180 (page limit)"), and how many. A
// file read whole gets neither: its JSON is as it always was.
func PagesKeys(meta, prov map[string]any, rec pagesread.Record) {
	if !rec.Partial() {
		return
	}
	if meta != nil {
		meta["pages"] = rec.Pages
	}
	if prov != nil {
		prov["text_pages"] = map[string]any{"not_read": rec.NotReadSaid(), "unread": rec.Unread()}
	}
}

// SaysPages says whether the artifact's record of the file k says what rec
// does of the pages not read: a scanned document read in part that
// an earlier Studio wrote, with no record, is put again with it. A file
// read whole asks nothing.
func (a *Artifact) SaysPages(k Key, rec pagesread.Record) bool {
	if !rec.Partial() {
		return true
	}
	q := "SELECT coalesce(indexing_provenance, '') FROM ext_assets WHERE asset_id = ? LIMIT 1"
	var p string
	var err error
	if a.tx != nil {
		err = a.tx.QueryRow(q, k.FileUUID()).Scan(&p)
	} else {
		err = a.db.QueryRow(q, k.FileUUID()).Scan(&p)
	}
	if err != nil {
		return false
	}
	var v struct {
		TextPages *struct {
			NotRead string `json:"not_read"`
		} `json:"text_pages"`
	}
	json.Unmarshal([]byte(p), &v)
	return v.TextPages != nil && v.TextPages.NotRead == rec.NotReadSaid()
}
