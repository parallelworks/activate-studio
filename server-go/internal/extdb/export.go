package extdb

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"mime"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

// ExportOptions are ExportTree's.
type ExportOptions struct {
	// Fsid is every record's extra_info.
	Fsid string
	// Route is a file's asset_route by its name (text, image, document);
	// nil gives "document".
	Route func(name string) string
	// Stop, when it says so, ends the export between folders.
	Stop func() bool
	// Vectors exports the folders' own vectors (gvec) too; without it
	// the artifact holds text alone.
	Vectors bool
}

// ExportStats is what ExportTree did.
type ExportStats struct {
	// Dirs counts the folders looked at, Files the files with text, Put
	// those written to the artifact (new, changed, or with new vectors),
	// and Vectors the vectors they carried.
	Dirs    int `json:"dirs"`
	Files   int `json:"files"`
	Put     int `json:"put"`
	Vectors int `json:"vectors"`
	// Since is when the export started (Unix seconds): LoadSpreadSince
	// of it loads what the export put.
	Since int64 `json:"since"`
	// Left counts the files whose text or vectors a folder's own tables
	// hold but that the export could not put, since no record can key
	// them; Kept names the first LeftMax of them, with why. LeftDirs are
	// their folders (as WalkIndex names them): those must keep the
	// Studio's own tables, or the text goes.
	Left     int             `json:"left,omitempty"`
	Kept     []LeftFile      `json:"kept,omitempty"`
	LeftDirs map[string]bool `json:"-"`
	// PerDir counts each folder's files with text (as WalkIndex names
	// it): its shards must hold as many before its own tables go.
	PerDir map[string]int `json:"-"`
}

// LeftMax is how many files ExportStats.Kept names.
const LeftMax = 50

// LeftFile is a file an export left in its folder's own tables: its path
// in the index (slash separated) and why.
type LeftFile struct {
	Path string `json:"path"`
	Why  string `json:"why"`
}

func (st *ExportStats) perDir(dir string) {
	if st.PerDir == nil {
		st.PerDir = map[string]int{}
	}
	st.PerDir[dir]++
}

// Droppable are the folders of an index tree (absolute paths) whose own
// tables may be dropped once an export's records are in their shards: not
// one with text the export could not put (LeftDirs), nor one whose shards
// hold fewer files than it had text for. held says why of each folder
// kept for the second reason.
func Droppable(tree string, dirs []string, ex ExportStats) (drop []string, held map[string]string) {
	for _, d := range dirs {
		rel := IndexRel(tree, d)
		if ex.LeftDirs[rel] {
			continue
		}
		if want := ex.PerDir[rel]; want > 0 {
			if got := ShardFiles(d); got < want {
				if held == nil {
					held = map[string]string{}
				}
				held[d] = fmt.Sprintf("its shards hold %d of the %d files it has text for", got, want)
				continue
			}
		}
		drop = append(drop, d)
	}
	return drop, held
}

// leave notes a file the export could not put.
func (st *ExportStats) leave(dir, name, why string) {
	if st.LeftDirs == nil {
		st.LeftDirs = map[string]bool{}
	}
	st.LeftDirs[dir] = true
	st.Left++
	if len(st.Kept) < LeftMax {
		p := name
		if dir != "" {
			p = dir + "/" + name
		}
		st.Kept = append(st.Kept, LeftFile{Path: p, Why: why})
	}
}

// Why a file's text stays in its folder's own tables.
const (
	WhyInodeTooLarge = "its inode number is too large for GUFI's external databases (above 2^63-1, as a Samba share can give on macOS)"
	WhyInodeChanged  = "its inode is not the one its folder's index lists (it was replaced or renamed while it was indexed)"
)

// VectorModelName is the vector_model_name of a Studio index's vectors,
// by the model its gvecmodel names: the Studio's ONNX and GGUF builds of
// all-MiniLM-L6-v2 both carry DefaultModelName, so a query embedded by
// either finds them; any other model keeps its own name.
func VectorModelName(model string) string {
	if strings.Contains(strings.ToLower(model), "minilm") {
		return DefaultModelName
	}
	return model
}

// ExportTree puts the text and vectors a Studio index tree already holds
// in its own tables into an artifact for Prefix, with no file read: each
// folder's words (the text of each file, one row a file) become the
// file's asset and its ext_bm25 chunks, and its gchunks and gvec (the
// passages search by meaning cut and their vectors) the file's vectors,
// each with its own passage as chunk_content. A file the artifact already
// holds at the same inode, mtime and fsid, with as many vectors, is passed
// by, so an export after every pass costs little. A file whose text (or
// vectors) cannot be put, since no record can key it, is counted in Left
// with why, and its folder in LeftDirs: a caller must not drop that
// folder's own tables.
func ExportTree(ctx context.Context, tree, artifact string, o ExportOptions) (ExportStats, error) {
	st := ExportStats{Since: time.Now().Unix()}
	if o.Fsid == "" {
		return st, fmt.Errorf("extdb: an export needs the fsid of its files")
	}
	a, err := Create(artifact)
	if err != nil {
		return st, err
	}
	defer a.Close()
	have, err := a.States()
	if err != nil {
		return st, err
	}
	vecs := map[string]int{}
	rows, err := a.db.Query("SELECT asset_id, count(*) FROM studio_vectors GROUP BY asset_id")
	if err != nil {
		return st, err
	}
	for rows.Next() {
		var id string
		var n int
		if rows.Scan(&id, &n) == nil {
			vecs[id] = n
		}
	}
	rows.Close()
	route := o.Route
	if route == nil {
		route = func(string) string { return "document" }
	}
	err = walkIndex(tree, func(dir string, files []IndexEntry, unkeyed map[uint64]string) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if o.Stop != nil && o.Stop() {
			return context.Canceled
		}
		st.Dirs++
		dbFile := filepath.Join(tree, filepath.FromSlash(dir), "db.db")
		ft, err := readFolderText(dbFile)
		if err != nil {
			return fmt.Errorf("%s: %w", dbFile, err)
		}
		texts, fileVecs := ft.texts, ft.vecs
		// Text or vectors that no entry's record can carry stay where
		// they are.
		listed := make(map[uint64]bool, len(files))
		for _, f := range files {
			listed[uint64(f.Inode)] = true
		}
		for _, ino := range ft.order {
			if listed[ino] {
				continue
			}
			if _, ok := texts[ino]; !ok && (!o.Vectors || len(fileVecs[ino]) == 0) {
				continue
			}
			if name, ok := unkeyed[ino]; ok {
				st.leave(dir, name, WhyInodeTooLarge)
			} else {
				st.leave(dir, ft.names[ino], WhyInodeChanged)
			}
		}
		for _, f := range files {
			k := Key{Inode: f.Inode, Mtime: f.Mtime, ExtraInfo: o.Fsid}
			var fv []Vector
			if o.Vectors {
				fv = fileVecs[uint64(f.Inode)]
			}
			text, ok := texts[uint64(f.Inode)]
			var chunks []Chunk
			if !ok {
				// A folder whose text is in its shards alone (its words
				// dropped) may have vectors for it since: the file is put
				// again with the chunks the artifact holds and its vectors.
				if len(fv) == 0 || have[k] != StateText || vecs[k.FileUUID()] == len(fv) {
					continue
				}
				if chunks, err = a.Chunks(k); err != nil {
					return err
				}
				if len(chunks) == 0 {
					continue
				}
				for _, c := range chunks {
					text += c.Text
				}
			}
			st.Files++
			if have[k] == StateText && vecs[k.FileUUID()] == len(fv) {
				st.perDir(dir)
				continue
			}
			if chunks == nil {
				chunks = Split(text, ChunkChars)
			}
			if len(chunks) == 0 {
				continue
			}
			st.perDir(dir)
			r := route(f.Name)
			ext := strings.ToLower(filepath.Ext(f.Name))
			meta, _ := json.Marshal(map[string]any{"bytes": f.Size, "chars": len([]rune(text)), "chunks": len(chunks), "reader": r, "extension": ext})
			prov := map[string]any{"extractor": "studio-index", "source": "the Studio's own index tables (words, gchunks, gvec)",
				"bm25": map[string]any{"engine": "sqlite_fts5", "tokenize": "unicode61", "chunk_chars": ChunkChars}}
			if len(fv) > 0 {
				prov["semantic"] = map[string]any{"model_name": fv[0].ModelName, "native_dimensions": fv[0].Dims, "stored_dimensions": StoredDims,
					"normalized": true, "distance_metric": "cosine", "chunks": "the passages search by meaning cut"}
			}
			pj, _ := json.Marshal(prov)
			if err := a.Put(File{Key: k, Size: f.Size, State: StateText, Reader: r, Mimetype: mime.TypeByExtension(ext),
				Provenance: string(pj), Metadata: string(meta), Chunks: chunks, Vectors: fv}); err != nil {
				return err
			}
			st.Put++
			st.Vectors += len(fv)
		}
		return nil
	})
	return st, err
}

// folderText is what a folder's own tables hold: its text and its
// vectors by inode, the names its rows give, and the inodes in the order
// read.
type folderText struct {
	texts map[uint64]string
	vecs  map[uint64][]Vector
	names map[uint64]string
	order []uint64
}

func (ft *folderText) saw(ino uint64, name string) {
	if _, ok := ft.names[ino]; !ok {
		ft.names[ino] = name
		ft.order = append(ft.order, ino)
	}
}

// readFolderText is a folder's text by inode, from its words table, and
// its vectors by inode, from gchunks and the shadow tables of its vec0
// gvec, which need no sqlite-vec to read. A folder with no words has no
// text there, and may have vectors.
func readFolderText(dbFile string) (folderText, error) {
	ft := folderText{texts: map[uint64]string{}, names: map[uint64]string{}}
	u := url.URL{Scheme: "file", Path: dbFile, RawQuery: "mode=ro&_pragma=busy_timeout(30000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return ft, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	names := map[string]bool{}
	rows, err := db.Query("SELECT name FROM sqlite_master WHERE type = 'table'")
	if err != nil {
		return ft, err
	}
	for rows.Next() {
		var n string
		rows.Scan(&n)
		names[n] = true
	}
	rows.Close()
	if names["words"] {
		rows, err = db.Query("SELECT tinode, fname, wordf FROM words")
		if err != nil {
			return ft, err
		}
		for rows.Next() {
			var ino, name, text sql.NullString
			if err := rows.Scan(&ino, &name, &text); err != nil {
				rows.Close()
				return ft, err
			}
			n, ok := ParseInode(ino.String)
			if !ok || strings.TrimSpace(text.String) == "" {
				continue
			}
			ft.texts[n] = text.String
			ft.saw(n, name.String)
		}
		rows.Close()
	}
	// Without words, its text is in its shards alone; its vectors may not
	// be yet.
	if !names["gchunks"] || !names["gvec_rowids"] || !names["gvec_vector_chunks00"] {
		return ft, nil
	}
	ft.vecs, err = readGvec(db, names, &ft)
	return ft, err
}

// gvecDims is the dimensions of a Studio index's vectors (fp384).
const gvecDims = 384

// readGvec reads each passage's vector from gvec's shadow tables, as
// semanticmap does: gvec_rowids says which chunk and offset hold a
// passage, gvec_vector_chunks00 holds the float32 vectors, and gvec_chunks
// marks the valid slots.
func readGvec(db *sql.DB, names map[string]bool, ft *folderText) (map[uint64][]Vector, error) {
	model := ""
	if names["gvecmodel"] {
		var m sql.NullString
		if db.QueryRow("SELECT model FROM gvecmodel LIMIT 1").Scan(&m) == nil {
			model = m.String
		}
	}
	if model == "" {
		model = "minilm384"
	}
	name := VectorModelName(model)
	valid := map[int64][]byte{}
	if names["gvec_chunks"] {
		if err := scan(db, "SELECT chunk_id, validity FROM gvec_chunks", func(r *sql.Rows) error {
			var id int64
			var b []byte
			if err := r.Scan(&id, &b); err != nil {
				return err
			}
			valid[id] = b
			return nil
		}); err != nil {
			return nil, err
		}
	}
	blobs := map[int64][]byte{}
	if err := scan(db, "SELECT rowid, vectors FROM gvec_vector_chunks00", func(r *sql.Rows) error {
		var id int64
		var b []byte
		if err := r.Scan(&id, &b); err != nil {
			return err
		}
		blobs[id] = b
		return nil
	}); err != nil {
		return nil, err
	}
	type passage struct {
		inode uint64
		seq   int
		text  string
	}
	passages := map[int64]passage{}
	if err := scan(db, "SELECT cid, tinode, fname, seq, ctext FROM gchunks", func(r *sql.Rows) error {
		var cid int64
		var ino, name, text sql.NullString
		var seq sql.NullInt64
		if err := r.Scan(&cid, &ino, &name, &seq, &text); err != nil {
			return err
		}
		if n, ok := ParseInode(ino.String); ok {
			passages[cid] = passage{n, int(seq.Int64), text.String}
			ft.saw(n, name.String)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	out := map[uint64][]Vector{}
	const width = gvecDims * 4
	err := scan(db, "SELECT rowid, chunk_id, chunk_offset FROM gvec_rowids ORDER BY rowid", func(r *sql.Rows) error {
		var rowid int64
		var chunk, off sql.NullInt64
		if err := r.Scan(&rowid, &chunk, &off); err != nil {
			return err
		}
		p, ok := passages[rowid]
		blob, okb := blobs[chunk.Int64]
		if !ok || !okb || !chunk.Valid || !off.Valid || off.Int64 < 0 {
			return nil
		}
		if bits, ok := valid[chunk.Int64]; ok {
			if int(off.Int64>>3) >= len(bits) || (bits[off.Int64>>3]>>(off.Int64&7))&1 == 0 {
				return nil
			}
		}
		start := off.Int64 * width
		if start+width > int64(len(blob)) {
			return nil
		}
		v := append([]byte(nil), blob[start:start+width]...)
		normalize(v)
		out[p.inode] = append(out[p.inode], Vector{ChunkID: p.seq, ModelName: name, Dims: gvecDims, Embedding: v, Content: p.text})
		return nil
	})
	return out, err
}

// normalize makes a little-endian float32 vector unit length in place,
// as GUFI's queries expect; the Studio's vectors already are, within
// rounding.
func normalize(b []byte) {
	var sum float64
	for i := 0; i+4 <= len(b); i += 4 {
		f := float64(math.Float32frombits(binary.LittleEndian.Uint32(b[i:])))
		sum += f * f
	}
	if sum == 0 {
		return
	}
	n := math.Sqrt(sum)
	for i := 0; i+4 <= len(b); i += 4 {
		f := float64(math.Float32frombits(binary.LittleEndian.Uint32(b[i:])))
		binary.LittleEndian.PutUint32(b[i:], math.Float32bits(float32(f/n)))
	}
}

func scan(db *sql.DB, q string, fn func(*sql.Rows) error) error {
	rows, err := db.Query(q)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// EmbedFunc embeds texts, one unit-length little-endian float32 vector
// each, in order.
type EmbedFunc func(texts []string) ([][]byte, error)

// EmbedArtifactWith gives each ext_bm25 chunk of an artifact with no
// vector of this model one, made by fn from its first maxChars
// characters, as EmbedArtifact does with gufi_sqlite3 and a GGUF model:
// here the Studio's own embedder makes them, so no sqlite-lembed is
// needed. The files it embedded are marked as recorded now, so a
// LoadSpreadSince of this run carries their vectors.
func EmbedArtifactWith(ctx context.Context, artifact, modelName string, dims, maxChars int, fn EmbedFunc) (EmbedStats, error) {
	var st EmbedStats
	if fn == nil || modelName == "" || dims <= 0 || dims > StoredDims {
		return st, fmt.Errorf("extdb: an embedder needs a function, a model name and its dimensions")
	}
	if maxChars <= 0 {
		maxChars = 800
	}
	a, err := Create(artifact)
	if err != nil {
		return st, err
	}
	defer a.Close()
	type todo struct {
		asset, uuid string
		chunk       int
		text        string
	}
	var work []todo
	rows, err := a.db.Query("SELECT b.asset_id, b.outer_file_uuid, CAST(b.chunk_sequence AS INT), b.content FROM ext_bm25 b "+
		"WHERE NOT EXISTS (SELECT 1 FROM studio_vectors v WHERE v.asset_id = b.asset_id AND v.chunk_id = b.chunk_sequence AND v.vector_model_name = ? AND v.vector_mechanism = ?)",
		modelName, Mechanism)
	if err != nil {
		return st, err
	}
	for rows.Next() {
		var t todo
		if err := rows.Scan(&t.asset, &t.uuid, &t.chunk, &t.text); err != nil {
			rows.Close()
			return st, err
		}
		if r := []rune(t.text); len(r) > maxChars {
			t.text = string(r[:maxChars])
		}
		work = append(work, t)
	}
	rows.Close()
	prov, _ := json.Marshal(map[string]any{"model_name": modelName, "native_dimensions": dims, "stored_dimensions": StoredDims,
		"normalized": true, "distance_metric": "cosine", "embedded_chars": maxChars})
	const batch = 32
	for i := 0; i < len(work); i += batch {
		if ctx.Err() != nil {
			return st, ctx.Err()
		}
		part := work[i:min(i+batch, len(work))]
		texts := make([]string, len(part))
		for j, t := range part {
			texts[j] = t.text
		}
		out, err := fn(texts)
		if err != nil {
			return st, err
		}
		if len(out) != len(part) {
			return st, fmt.Errorf("extdb: %d vectors for %d texts", len(out), len(part))
		}
		tx, err := a.db.Begin()
		if err != nil {
			return st, err
		}
		assets := map[string]bool{}
		for j, t := range part {
			if len(out[j]) != dims*4 {
				tx.Rollback()
				return st, fmt.Errorf("extdb: a vector of %d bytes, not %d", len(out[j]), dims*4)
			}
			v := append([]byte(nil), out[j]...)
			normalize(v)
			if _, err := tx.Exec("INSERT OR REPLACE INTO studio_vectors ("+vecRowCols+") VALUES (?, ?, ?, ?, ?, ?, ?, NULL)",
				t.asset, t.uuid, t.chunk, Mechanism, modelName, dims, v); err != nil {
				tx.Rollback()
				return st, err
			}
			assets[t.asset] = true
		}
		for id := range assets {
			if _, err := tx.Exec("UPDATE ext_assets SET indexing_provenance = json_set(coalesce(indexing_provenance, '{}'), '$.semantic', json(?)) WHERE asset_id = ?", string(prov), id); err != nil {
				tx.Rollback()
				return st, err
			}
			if _, err := tx.Exec("UPDATE studio_extract_files SET at = ? WHERE EXISTS (SELECT 1 FROM ext_assets x WHERE x.asset_id = ? "+
				"AND x.inode = studio_extract_files.inode AND x.mtime = studio_extract_files.mtime AND x.extra_info IS studio_extract_files.extra_info)", time.Now().Unix(), id); err != nil {
				tx.Rollback()
				return st, err
			}
		}
		if err := tx.Commit(); err != nil {
			return st, err
		}
		st.Chunks += len(part)
	}
	return st, nil
}
