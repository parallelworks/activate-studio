package extdb

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// embedEndpoint fills an artifact's studio_vectors from an OpenAI-compatible
// embeddings endpoint: one vector per ext_bm25 chunk, whole unless MaxChars
// cuts it, at the endpoint model's own dimensions. It is the index-time
// half of the endpoint backend: the vectors it writes carry the model's
// name, so the search walk finds them with that model's query vector.
func (e Embedder) embedEndpoint(ctx context.Context, artifact string) (EmbedStats, error) {
	var st EmbedStats
	max := e.MaxChars
	if max <= 0 {
		// The same 800 characters the offline model reads: ConvertOptions
		// documents 0 as 800, and every caller leaves it at 0.
		max = 800
	}
	a, err := Create(artifact)
	if err != nil {
		return st, err
	}
	defer a.Close()
	// Force is a new endpoint under the same model name: its rows answer
	// different vectors, so all chunks are asked again and replace them.
	sel := `SELECT b.asset_id, b.outer_file_uuid, b.chunk_sequence, b.content
		 FROM ext_bm25 b
		 WHERE NOT EXISTS (SELECT 1 FROM studio_vectors v
		   WHERE v.asset_id = b.asset_id AND v.chunk_id = b.chunk_sequence
		     AND v.vector_model_name = ? AND v.vector_mechanism = ?)`
	if e.Force {
		sel = `SELECT b.asset_id, b.outer_file_uuid, b.chunk_sequence, b.content
		 FROM ext_bm25 b`
	}
	qargs := []any{e.ModelName, Mechanism}
	if e.Force {
		qargs = nil
	}
	rows, err := a.db.QueryContext(ctx, sel, qargs...)
	if err != nil {
		return st, fmt.Errorf("extdb: %w", err)
	}
	type todo struct {
		asset, uuid, content string
		chunk                int
	}
	var work []todo
	for rows.Next() {
		var t todo
		if err := rows.Scan(&t.asset, &t.uuid, &t.chunk, &t.content); err != nil {
			rows.Close()
			return st, err
		}
		if t.content == "" {
			continue
		}
		// Characters, as the offline model reads them: a cut inside a
		// multi-byte rune would send broken text.
		if utf8.RuneCountInString(t.content) > max {
			t.content = string([]rune(t.content)[:max])
		}
		work = append(work, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return st, err
	}
	if len(work) == 0 {
		return st, nil
	}
	texts := make([]string, len(work))
	for i := range work {
		texts[i] = work[i].content
	}
	res, err := e.Endpoint.EmbedTexts(ctx, texts)
	if err != nil {
		return st, fmt.Errorf("extdb: %w", err)
	}
	if len(res.Vectors) != len(work) {
		return st, fmt.Errorf("extdb: the endpoint answered %d vectors for %d chunks", len(res.Vectors), len(work))
	}
	if e.Dims != 0 && res.Dims != e.Dims {
		return st, fmt.Errorf("extdb: the endpoint answers %d dimensions, not the %d configured", res.Dims, e.Dims)
	}
	if res.Dims <= 0 || res.Dims > StoredDims {
		return st, fmt.Errorf("extdb: %d dimensions do not fit the %d stored", res.Dims, StoredDims)
	}
	prov, _ := json.Marshal(map[string]any{
		"model_name":        e.ModelName,
		"native_dimensions": res.Dims,
		"stored_dimensions": StoredDims,
		"normalized":        true,
		"distance_metric":   "cosine",
		"embedded_chars":    max,
		"endpoint":          true,
	})
	assets := map[string]bool{}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return st, err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO studio_vectors
		(asset_id, outer_file_uuid, chunk_id, vector_mechanism, vector_model_name,
		 vector_native_dimensions, embedding, chunk_content)
		VALUES (?, ?, ?, ?, ?, ?, ?, NULL)`)
	if err != nil {
		tx.Rollback()
		return st, err
	}
	for i, t := range work {
		if _, err := stmt.ExecContext(ctx, t.asset, t.uuid, t.chunk, Mechanism, e.ModelName, res.Dims, res.Vectors[i]); err != nil {
			stmt.Close()
			tx.Rollback()
			return st, err
		}
		assets[t.asset] = true
	}
	stmt.Close()
	ids := make([]string, 0, len(assets))
	for id := range assets {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(ids)+1)
	args = append(args, string(prov))
	for _, id := range ids {
		args = append(args, id)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE ext_assets
		SET indexing_provenance = json_set(coalesce(indexing_provenance, '{}'), '$.semantic', json(?))
		WHERE asset_id IN (`+marks+`)`, args...); err != nil {
		tx.Rollback()
		return st, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE studio_extract_files SET at = unixepoch()
		WHERE EXISTS (SELECT 1 FROM ext_assets x WHERE x.asset_id IN (`+marks+`)
		  AND x.inode = studio_extract_files.inode AND x.mtime = studio_extract_files.mtime
		  AND x.extra_info IS studio_extract_files.extra_info)`, args[1:]...); err != nil {
		tx.Rollback()
		return st, err
	}
	if err := tx.Commit(); err != nil {
		return st, err
	}
	if err := a.db.QueryRowContext(ctx, `SELECT count(*) FROM studio_vectors WHERE vector_model_name = ?`, e.ModelName).Scan(&st.Chunks); err != nil {
		return st, err
	}
	return st, nil
}
