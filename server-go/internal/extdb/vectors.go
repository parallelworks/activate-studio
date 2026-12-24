package extdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
)

// StoredDims is how many floats ext_vectors stores per vector: a model's
// own dimensions first, then zeros.
const StoredDims = 4096

// Mechanism is the vector_mechanism of the vectors the Studio writes: one
// per chunk of text, as read.
const Mechanism = "semantic"

// Embedder makes vectors with gufi_sqlite3, which carries sqlite-vec and
// sqlite-lembed: a GGUF model's vector of each chunk, made unit length.
type Embedder struct {
	// GufiSqlite3 is the gufi_sqlite3 binary.
	GufiSqlite3 string
	// Model is the GGUF model file, ModelName the name its vectors carry
	// (vector_model_name; a query's model list names it the same) and
	// Dims its dimensions.
	Model, ModelName string
	Dims             int
	// MaxChars is the model's window: the most characters of a chunk one
	// passage reads. 0 is the offline model's 800. A chunk longer than the
	// window is embedded as several passages, so every character is seen.
	MaxChars int
	// Pooling is how token states become the vector, "mean" (the
	// default, how all-MiniLM-L6-v2 is trained) or "cls". sqlite-lembed
	// pools as the GGUF file declares, and with no declaration takes the
	// first token's state, so a model that declares none is loaded from a
	// copy that declares this; one that declares another is refused.
	Pooling string
	// Endpoint, when set, makes the vectors here with an OpenAI-compatible
	// embeddings endpoint instead of sqlite-lembed from a GGUF file. The
	// model's own dimensions are kept (up to StoredDims), a chunk longer
	// than MaxChars is embedded as several passages, and ModelName is the
	// vector_model_name the endpoint's model goes by. Model and Pooling are
	// then unused.
	Endpoint *embed.OpenAI
	// Force embeds every chunk again, replacing the rows of ModelName,
	// instead of only the chunks without one. A new endpoint under the same
	// model name answers different vectors, so its rows must be made
	// again; the rows it replaces are the same model's, not another's.
	Force bool
	// WindowFile, when set, is where the endpoint model's input window is
	// kept (embed.WindowFile): a refusal narrows it and writes the size
	// that worked, so the next conversion starts there.
	WindowFile string
}

// DefaultModelName is the name of the vectors of the Studio's GGUF model
// (all-MiniLM-L6-v2 at q8_0), as its source names it.
const DefaultModelName = "sentence-transformers/all-MiniLM-L6-v2"

func (e Embedder) check() error {
	if e.ModelName == "" {
		return errors.New("extdb: an embedder needs its model's name")
	}
	if e.Endpoint != nil {
		// The walk finds a model's vectors by the name the query's model
		// goes by, so the stored name and the endpoint's model are one.
		if e.Endpoint.Model == "" {
			return errors.New("extdb: an endpoint embedder needs the endpoint's model")
		}
		if e.ModelName != e.Endpoint.Model {
			return fmt.Errorf("extdb: the vectors' name %q is not the endpoint model %q", e.ModelName, e.Endpoint.Model)
		}
		if e.Dims < 0 || e.Dims > StoredDims {
			return fmt.Errorf("extdb: %d dimensions do not fit the %d stored", e.Dims, StoredDims)
		}
		return nil
	}
	if e.GufiSqlite3 == "" || e.Model == "" || e.Dims <= 0 || e.Dims > StoredDims {
		return errors.New("extdb: an embedder needs gufi_sqlite3, a model, its name and its dimensions")
	}
	if _, ok := PoolingTypes[e.pooling()]; !ok {
		return fmt.Errorf("extdb: pooling %q is not mean or cls", e.Pooling)
	}
	return nil
}

func (e Embedder) pooling() string {
	if e.Pooling == "" {
		return "mean"
	}
	return e.Pooling
}

// pooledModel is the GGUF file to load: the model when it declares the
// pooling asked for, else a copy in dir that declares it.
func (e Embedder) pooledModel(dir string) (string, error) {
	want := PoolingTypes[e.pooling()]
	got, declared, err := GGUFPooling(e.Model)
	if err != nil {
		return "", fmt.Errorf("extdb: %w", err)
	}
	if declared {
		if got != want {
			return "", fmt.Errorf("extdb: %s declares pooling type %d, not %s (%d)", e.Model, got, e.pooling(), want)
		}
		return e.Model, nil
	}
	copied := filepath.Join(dir, "model-"+e.pooling()+".gguf")
	if err := WriteGGUFWithPooling(e.Model, copied, want); err != nil {
		return "", fmt.Errorf("extdb: %w", err)
	}
	return copied, nil
}

// run runs SQL strings in one gufi_sqlite3 on db, each as one exec.
func runSqlite3(ctx context.Context, bin, db string, stmts ...string) error {
	cmd := exec.CommandContext(ctx, bin, append([]string{db}, stmts...)...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	err := cmd.Run()
	msg := strings.TrimSpace(stderr.String())
	if err == nil && !strings.Contains(msg, "Error") {
		return nil
	}
	if len(msg) > 400 {
		msg = msg[len(msg)-400:]
	}
	if msg == "" && err != nil {
		msg = err.Error()
	}
	return fmt.Errorf("gufi_sqlite3: %s", msg)
}

// EmbedStats is what embedding an artifact did.
type EmbedStats struct {
	Chunks int `json:"chunks"`
	// Failed counts the passages the embedder could not embed, which keep
	// their text but no vector, and FirstError is why the first failed.
	Failed     int    `json:"failed,omitempty"`
	FirstError string `json:"firstError,omitempty"`
	// Window is the input window the passages were cut at, in characters.
	Window int `json:"window,omitempty"`
}

// embedPart is one passage of a chunk to embed: the chunk it belongs to,
// its index within the chunk, how many passages the chunk has, and its
// text.
type embedPart struct {
	asset, uuid    string
	chunk, passage int
	total          int
	text           string
}

// headStep is headWindow's step: past any chunk, so a chunk is one passage.
const headStep = 1 << 30

// headWindow embeds each chunk's first maxChars characters alone (0 is
// 800), the cut before passages tiled.
func headWindow(maxChars int) embed.Window {
	if maxChars <= 0 {
		maxChars = embed.OfflineWindow().Cap
	}
	return embed.Window{Cap: maxChars, Step: headStep}
}

// chunkPassages cuts a chunk's text at the model's window: every passage
// of it, so every character is embedded.
func chunkPassages(asset, uuid string, chunk int, text string, w embed.Window) []embedPart {
	ps := embed.Passages(text, w)
	out := make([]embedPart, len(ps))
	for i, p := range ps {
		out[i] = embedPart{asset: asset, uuid: uuid, chunk: chunk, passage: i, total: len(ps), text: p}
	}
	return out
}

// pendingParts is every passage of the artifact's chunks that has no
// vector of model yet: a chunk whose passages are all there is skipped,
// one with a passage missing (a failed one, or a cut before the window
// tiled it) is embedded whole again. force embeds every chunk.
func pendingParts(db *sql.DB, model string, win embed.Window, force bool) ([]embedPart, error) {
	sel := "SELECT b.asset_id, b.outer_file_uuid, b.chunk_sequence, b.content, " +
		"(SELECT count(*) FROM studio_vectors v WHERE v.asset_id = b.asset_id AND v.chunk_id = b.chunk_sequence AND v.vector_model_name = ? AND v.vector_mechanism = ?), " +
		"(SELECT coalesce(min(passage), -1) FROM studio_vectors v WHERE v.asset_id = b.asset_id AND v.chunk_id = b.chunk_sequence AND v.vector_model_name = ? AND v.vector_mechanism = ?), " +
		"(SELECT coalesce(max(passage), -1) FROM studio_vectors v WHERE v.asset_id = b.asset_id AND v.chunk_id = b.chunk_sequence AND v.vector_model_name = ? AND v.vector_mechanism = ?), " +
		"coalesce(json_extract(a.indexing_provenance, '$.semantic.cut'), ''), " +
		"coalesce(json_extract(a.indexing_provenance, '$.semantic.embedded_chars'), 0), " +
		"coalesce(json_extract(a.indexing_provenance, '$.semantic.passage_step'), 0) " +
		"FROM ext_bm25 b LEFT JOIN ext_assets a ON a.asset_id = b.asset_id"
	args := []any{model, Mechanism, model, Mechanism, model, Mechanism}
	if force {
		sel = "SELECT b.asset_id, b.outer_file_uuid, b.chunk_sequence, b.content, -1, -1, -1, '', 0, 0 FROM ext_bm25 b"
		args = nil
	}
	rows, err := db.Query(sel, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []embedPart
	for rows.Next() {
		var asset, uuid, text, cut string
		var chunk, n, lo, hi, chars, step int
		if err := rows.Scan(&asset, &uuid, &chunk, &text, &n, &lo, &hi, &cut, &chars, &step); err != nil {
			return nil, err
		}
		if text == "" {
			continue
		}
		ps := chunkPassages(asset, uuid, chunk, text, win)
		// The stored rows are this cut's when the chunk was cut at the
		// window in force: a count that happens to match a different
		// window is not enough, since its passages hold other text. Rows
		// written before the cut was recorded name the same window by its
		// characters and step.
		sameCut := cut == embed.CutVersion(win) || (cut == "" && chars == win.Cap && step == win.Step) ||
			(win.Step == headStep && cut == "" && chars == win.Cap && step == 0)
		if !force && n == len(ps) && lo == 0 && hi == len(ps)-1 && sameCut {
			continue
		}
		out = append(out, ps...)
	}
	return out, rows.Err()
}

// writeParts puts the passages to embed in studio_embed_parts, which the
// gufi_sqlite3 script reads; a part table a failed run left is cleared.
func writeParts(db *sql.DB, parts []embedPart) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	for _, q := range []string{
		"DROP TABLE IF EXISTS studio_embed_parts",
		"CREATE TABLE studio_embed_parts (asset_id TEXT, outer_file_uuid TEXT, chunk_id INTEGER, passage INTEGER, text TEXT)",
	} {
		if _, err := tx.Exec(q); err != nil {
			tx.Rollback()
			return err
		}
	}
	st, err := tx.Prepare("INSERT INTO studio_embed_parts VALUES (?, ?, ?, ?, ?)")
	if err != nil {
		tx.Rollback()
		return err
	}
	for _, p := range parts {
		if _, err := st.Exec(p.asset, p.uuid, p.chunk, p.passage, p.text); err != nil {
			st.Close()
			tx.Rollback()
			return err
		}
	}
	st.Close()
	return tx.Commit()
}

// writeEmbedded stores the passages embedded and marks their assets as
// recorded now. A passage past a chunk's cut (an older, longer window) is
// dropped; a passage the embedder refused loses the row it had, since the
// text around it is now cut differently and its old vector covers
// characters this cut gives to another passage.
func writeEmbedded(db *sql.DB, model, prov string, done, refused []embedPart, vecs [][]byte, dims int) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	cut := map[[2]any]bool{}
	for _, p := range done {
		k := [2]any{p.asset, p.chunk}
		if cut[k] {
			continue
		}
		cut[k] = true
		if _, err := tx.Exec("DELETE FROM studio_vectors WHERE asset_id = ? AND chunk_id = ? AND vector_model_name = ? AND vector_mechanism = ? AND passage >= ?",
			p.asset, p.chunk, model, Mechanism, p.total); err != nil {
			tx.Rollback()
			return err
		}
	}
	for _, p := range refused {
		// The refused passage's row goes, and so does any passage past the
		// chunk's new cut: a smaller window than before leaves rows the
		// chunk's text no longer reaches.
		if _, err := tx.Exec("DELETE FROM studio_vectors WHERE asset_id = ? AND chunk_id = ? AND vector_model_name = ? AND vector_mechanism = ? AND (passage = ? OR passage >= ?)",
			p.asset, p.chunk, model, Mechanism, p.passage, p.total); err != nil {
			tx.Rollback()
			return err
		}
	}
	if len(done) == 0 {
		return tx.Commit()
	}
	st, err := tx.Prepare("INSERT OR REPLACE INTO studio_vectors (" + vecRowCols + ") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)")
	if err != nil {
		tx.Rollback()
		return err
	}
	assets := map[string]bool{}
	for i, p := range done {
		if len(vecs[i]) != dims*4 {
			st.Close()
			tx.Rollback()
			return fmt.Errorf("extdb: a vector of %d bytes, not %d", len(vecs[i]), dims*4)
		}
		v := append([]byte(nil), vecs[i]...)
		normalize(v)
		if _, err := st.Exec(p.asset, p.uuid, p.chunk, p.passage, Mechanism, model, dims, v, p.text); err != nil {
			st.Close()
			tx.Rollback()
			return err
		}
		assets[p.asset] = true
	}
	st.Close()
	ids := make([]string, 0, len(assets))
	for id := range assets {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(ids)+1)
	args = append(args, prov)
	for _, id := range ids {
		args = append(args, id)
	}
	if _, err := tx.Exec("UPDATE ext_assets SET indexing_provenance = json_set(coalesce(indexing_provenance, '{}'), '$.semantic', json(?)) WHERE asset_id IN ("+marks+")", args...); err != nil {
		tx.Rollback()
		return err
	}
	if _, err := tx.Exec("UPDATE studio_extract_files SET at = unixepoch() WHERE EXISTS (SELECT 1 FROM ext_assets x WHERE x.asset_id IN ("+marks+") "+
		"AND x.inode = studio_extract_files.inode AND x.mtime = studio_extract_files.mtime AND x.extra_info IS studio_extract_files.extra_info)", args[1:]...); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// EmbedArtifact gives each passage of the artifact's chunks that has no
// vector of this model one, in studio_vectors: unit length at the model's
// own dimensions. A chunk is embedded as the passages the model's window
// cuts it into, so a chunk longer than the window is covered whole. The
// files it embedded are marked as recorded now, so a LoadSpreadSince of
// this run carries their vectors; each asset's indexing_provenance names
// the model.
func (e Embedder) EmbedArtifact(ctx context.Context, artifact string) (EmbedStats, error) {
	var st EmbedStats
	if err := e.check(); err != nil {
		return st, err
	}
	if e.Endpoint != nil {
		return e.embedEndpoint(ctx, artifact)
	}
	a, err := Create(artifact) // brings its schema up to date
	if err != nil {
		return st, err
	}
	win := embed.WindowForChars(e.MaxChars)
	head := !embed.Tiling()
	if head {
		// Passages do not tile (the preview is off): each chunk's head
		// alone, as before, so an artifact embedded then is kept.
		win = headWindow(e.MaxChars)
	}
	parts, err := pendingParts(a.db, e.ModelName, win, false)
	if err != nil {
		a.Close()
		return st, err
	}
	if len(parts) == 0 {
		a.db.QueryRow("SELECT count(*) FROM studio_vectors WHERE vector_model_name = ?", e.ModelName).Scan(&st.Chunks)
		a.Close()
		return st, nil
	}
	if err := writeParts(a.db, parts); err != nil {
		a.Close()
		return st, err
	}
	a.Close()
	tmp, err := os.MkdirTemp(filepath.Dir(artifact), ".pooled-model-")
	if err != nil {
		return st, err
	}
	defer os.RemoveAll(tmp)
	model, err := e.pooledModel(tmp)
	if err != nil {
		return st, err
	}
	name, mech := quote(e.ModelName), quote(Mechanism)
	prov := fmt.Sprintf("json_object('model_name', %s, 'native_dimensions', %d, 'stored_dimensions', %d, 'normalized', json('true'), 'distance_metric', '"+VectorsMetric+"', 'embedded_chars', %d, 'passage_step', %d, 'cut', %s, 'pooling', %s, 'model_file', %s)",
		name, e.Dims, StoredDims, win.Cap, win.Step, quote(embed.CutVersion(win)), quote(e.pooling()), quote(e.Model))
	if head {
		prov = fmt.Sprintf("json_object('model_name', %s, 'native_dimensions', %d, 'stored_dimensions', %d, 'normalized', json('true'), 'distance_metric', '"+VectorsMetric+"', 'embedded_chars', %d, 'pooling', %s, 'model_file', %s)",
			name, e.Dims, StoredDims, win.Cap, quote(e.pooling()), quote(e.Model))
	}
	err = runSqlite3(ctx, e.GufiSqlite3, artifact,
		"INSERT INTO temp.lembed_models (name, model) SELECT 'm', lembed_model_from_file("+quote(model)+");",
		"BEGIN; "+
			"DELETE FROM studio_vectors WHERE vector_model_name = "+name+" AND EXISTS (SELECT 1 FROM studio_embed_parts p WHERE p.asset_id = studio_vectors.asset_id AND p.chunk_id = studio_vectors.chunk_id); "+
			"INSERT OR REPLACE INTO studio_vectors ("+vecRowCols+") SELECT p.asset_id, p.outer_file_uuid, p.chunk_id, p.passage, "+mech+", "+name+", "+fmt.Sprint(e.Dims)+", "+
			"vec_normalize(lembed('m', p.text)), p.text FROM studio_embed_parts p; "+
			"UPDATE ext_assets SET indexing_provenance = json_set(coalesce(indexing_provenance, '{}'), '$.semantic', "+prov+") WHERE asset_id IN (SELECT asset_id FROM studio_embed_parts); "+
			"UPDATE studio_extract_files SET at = unixepoch() WHERE EXISTS (SELECT 1 FROM ext_assets x WHERE x.asset_id IN (SELECT asset_id FROM studio_embed_parts) "+
			"AND x.inode = studio_extract_files.inode AND x.mtime = studio_extract_files.mtime AND x.extra_info IS studio_extract_files.extra_info); "+
			"DROP TABLE studio_embed_parts; COMMIT;",
	)
	if err != nil {
		return st, err
	}
	db, err := Create(artifact)
	if err != nil {
		return st, err
	}
	defer db.Close()
	db.db.QueryRow("SELECT count(*) FROM studio_vectors WHERE vector_model_name = ?", e.ModelName).Scan(&st.Chunks)
	return st, nil
}

// ShardVectors is one shard for VecShards: its file and how many vectors
// its studio_vectors holds. The count sets ext_vectors' chunk size, so a
// shard with a few vectors does not reserve space for a thousand.
type ShardVectors struct {
	Path    string
	Vectors int
}

// vecChunkSize is ext_vectors' chunk_size for n vectors, as the Studio's
// own gvec sets it (embed.vec0ChunkSize): eight rows at least, a thousand
// at most, rounded up to a multiple of eight. vec0's default of 1024 rows
// reserves 4096 floats for each of them, about 16 MiB a shard, which most
// folders' shards never use.
func vecChunkSize(n int) int { return min(1024, max(8, (n+7)/8*8)) }

// VecShards makes ext_vectors in waiting shards written with their vectors
// in studio_vectors (FillShardsWith), and drops studio_vectors, leaving
// each with GUFI's schema alone, in one gufi_sqlite3 (bin). It writes them
// with no journal: a shard it fails in is to be written again, never put
// in place.
func VecShards(ctx context.Context, bin string, shards []ShardVectors) error {
	if len(shards) == 0 {
		return nil
	}
	// Each shard's chunk size is given in the declaration of its metric: a
	// schema without it (exactly once) would make every shard reserve
	// vec0's default, so no vectors are written.
	if n := strings.Count(VectorsSchema, vectorsDecl); n != 1 {
		return fmt.Errorf("extdb: ext_vectors' schema (vectors.sql) declares %q %d times, not once, so no shard's vectors are written", vectorsDecl, n)
	}
	var stmts []string
	for _, f := range shards {
		stmts = append(stmts, vecStatements(f)...)
	}
	return runSqlite3(ctx, bin, ":memory:", stmts...)
}

// vecStatements are the statements that give one waiting shard its
// ext_vectors, in VecShards' one gufi_sqlite3, each an argument of it.
func vecStatements(f ShardVectors) []string {
	// Each shard is attached as d; the schema's statements name it.
	schema := strings.Replace(VectorsSchema, "CREATE VIRTUAL TABLE IF NOT EXISTS ext_vectors ", "CREATE VIRTUAL TABLE IF NOT EXISTS d.ext_vectors ", 1)
	schema = strings.Replace(schema, "CREATE VIEW IF NOT EXISTS ext_vectors_v ", "CREATE VIEW IF NOT EXISTS d.ext_vectors_v ", 1)
	schema = strings.Replace(schema, vectorsDecl, fmt.Sprintf("%s, chunk_size=%d", vectorsDecl, vecChunkSize(f.Vectors)), 1)
	return []string{
		// A waiting shard nobody reads before its rename, which the
		// fill syncs first: no journal and no syncs of its own (ten
		// fsyncs a shard otherwise). A run that fails in it leaves it
		// to be written again (FillShardsWith).
		"ATTACH " + quote(f.Path) + " AS d; PRAGMA d.journal_mode = OFF; PRAGMA d.synchronous = OFF;",
		"BEGIN; " + schema +
			" CREATE TEMP TABLE c AS SELECT asset_id, chunk_sequence, page_start, content FROM d.ext_bm25;" +
			" CREATE INDEX temp.c_a ON c (asset_id, chunk_sequence);" +
			" INSERT INTO d.ext_vectors (inode, mtime, extra_info, outer_file_uuid, asset_id, embedding_id, chunk_id, vector_mechanism, vector_model_name," +
			" vector_native_dimensions, vector_stored_dimensions, page_number, chunk_content, embedding)" +
			" SELECT " + gufi.InodeText("a.inode") + ", a.mtime, a.extra_info, v.outer_file_uuid, v.asset_id, row_number() OVER (ORDER BY v.asset_id, v.chunk_id, v.passage), v.chunk_id," +
			fmt.Sprintf(" v.vector_mechanism, v.vector_model_name, v.vector_native_dimensions, %d, c.page_start, coalesce(v.chunk_content, c.content),", StoredDims) +
			// || makes text of blobs; hex and unhex keep the bytes.
			fmt.Sprintf(" vec_f32(unhex(hex(v.embedding) || hex(zeroblob(4 * (%d - v.vector_native_dimensions)))))", StoredDims) +
			" FROM d.studio_vectors v JOIN d.ext_assets a ON a.asset_id = v.asset_id AND a.outer_file_uuid = v.outer_file_uuid" +
			// passage -1 is a folder library's own passage, whose
			// chunk_id is its gchunk sequence, not an ext_bm25 chunk.
			" LEFT JOIN temp.c ON c.asset_id = v.asset_id AND c.chunk_sequence = v.chunk_id AND v.passage >= 0" +
			" WHERE v.chunk_content IS NOT NULL OR c.asset_id IS NOT NULL;" +
			// Each file's provenance says what this shard's vectors
			// were declared with, whatever its record said before.
			" UPDATE d.ext_assets SET indexing_provenance = json_set(indexing_provenance, '$.semantic.distance_metric', " + declaredMetric + ")" +
			" WHERE CASE WHEN json_valid(indexing_provenance) THEN json_type(indexing_provenance, '$.semantic') = 'object' END;" +
			" DROP TABLE d.studio_vectors; DROP TABLE temp.c; COMMIT;",
		// studio_vectors' pages are given back.
		"VACUUM d;",
		"DETACH d;",
	}
}
