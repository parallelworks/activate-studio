package embed

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// endpointServer answers each input with a vector of three dimensions, a
// different direction per input and not unit length: the client must
// normalize, as it does for extdb's whole-chunk vectors.
func endpointServer(t *testing.T, calls *int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(calls, 1)
		var req struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		var data []map[string]any
		for i := range req.Input {
			data = append(data, map[string]any{"index": i, "embedding": []float64{float64(i + 1), 1, 0}})
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
}

func studioDB(t *testing.T, dir string, chunks ...string) string {
	t.Helper()
	file := filepath.Join(dir, "db.db")
	db, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(gchunksTable); err != nil {
		t.Fatal(err)
	}
	for i, c := range chunks {
		if _, err := db.Exec("INSERT INTO gchunks (cid, tinode, fname, seq, ctext, h) VALUES (?, '1', 'a.txt', ?, ?, ?)",
			i+1, i, c, "h"+string(rune('0'+i))); err != nil {
			t.Fatal(err)
		}
	}
	return file
}

// The pass writes a folder's passages with the library's endpoint model,
// into studio_vectors, named by the model at its own dimensions; a second
// pass reads the same vectors from the cache and calls the endpoint not at
// all.
func TestEndpointPassWritesStudioVectors(t *testing.T) {
	var calls int32
	srv := endpointServer(t, &calls)
	defer srv.Close()
	file := studioDB(t, t.TempDir(), "the first passage", "the second passage")
	cache := filepath.Join(t.TempDir(), "cache.db")
	o := PassOptions{EmbedModel: "BAAI/bge-small-en-v1.5", Endpoint: srv.URL, Jobs: 2, EndpointBatch: 2}
	n, errs, err := endpointPass(context.Background(), o, []string{file}, cache, map[string]bool{})
	if err != nil || len(errs) != 0 || n != 2 {
		t.Fatalf("n=%d errs=%v err=%v", n, errs, err)
	}
	db, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var cols []string
	rows, err := db.Query("SELECT name FROM pragma_table_info('studio_vectors')")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var c string
		rows.Scan(&c)
		cols = append(cols, c)
	}
	rows.Close()
	if strings.Join(cols, ",") != "cid,model,part,dims,v" {
		t.Errorf("studio_vectors columns = %v", cols)
	}
	type row struct {
		cid  int64
		mdl  string
		dims int
		size int
	}
	got, err := db.Query("SELECT cid, model, dims, length(v) FROM studio_vectors ORDER BY cid")
	if err != nil {
		t.Fatal(err)
	}
	defer got.Close()
	var list []row
	for got.Next() {
		var r row
		if err := got.Scan(&r.cid, &r.mdl, &r.dims, &r.size); err != nil {
			t.Fatal(err)
		}
		list = append(list, r)
	}
	if len(list) != 2 || list[0].cid != 1 || list[1].cid != 2 {
		t.Fatalf("rows = %+v", list)
	}
	for _, r := range list {
		if r.mdl != "BAAI/bge-small-en-v1.5" || r.dims != 3 || r.size != 12 {
			t.Errorf("row = %+v, want the model, 3 dimensions, 12 bytes", r)
		}
	}
	// The second pass finds every vector in the cache.
	atomic.StoreInt32(&calls, 0)
	if n, errs, err := endpointPass(context.Background(), o, []string{file}, cache, map[string]bool{}); err != nil || len(errs) != 0 || n != 2 {
		t.Fatalf("second pass: n=%d errs=%v err=%v", n, errs, err)
	}
	if c := atomic.LoadInt32(&calls); c != 0 {
		t.Errorf("the second pass called the endpoint %d times, want the cache", c)
	}
}

// A folder written with one model and then another holds only the second's
// rows: gchunks cids are assigned afresh on every write, so the first
// model's rows would name text they were not computed from.
func TestEndpointPassReplacesAnotherModelsRows(t *testing.T) {
	var calls int32
	srv := endpointServer(t, &calls)
	defer srv.Close()
	file := studioDB(t, t.TempDir(), "the first passage", "the second passage")
	cache := filepath.Join(t.TempDir(), "cache.db")
	for _, model := range []string{"first-model", "second-model"} {
		o := PassOptions{EmbedModel: model, Endpoint: srv.URL, Jobs: 1}
		if _, errs, err := endpointPass(context.Background(), o, []string{file}, cache, map[string]bool{}); err != nil || len(errs) != 0 {
			t.Fatalf("%s: errs=%v err=%v", model, errs, err)
		}
	}
	db, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query("SELECT DISTINCT model FROM studio_vectors")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var models []string
	for rows.Next() {
		var m string
		rows.Scan(&m)
		models = append(models, m)
	}
	if len(models) != 1 || models[0] != "second-model" {
		t.Errorf("models = %v, want the second alone", models)
	}
}

// A folder whose passages are gone keeps no endpoint vectors: the table
// named passages that no longer exist. One that never had them is left
// alone, as an older index is.
func TestEndpointPassDropsStaleVectors(t *testing.T) {
	var calls int32
	srv := endpointServer(t, &calls)
	defer srv.Close()
	dir := t.TempDir()
	file := filepath.Join(dir, "db.db")
	db, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		studioVectorsTable,
		"INSERT INTO studio_vectors (cid, model, part, dims, v) VALUES (1, 'old', 0, 3, X'000000')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	o := PassOptions{EmbedModel: "m", Endpoint: srv.URL, Jobs: 1}
	if _, errs, err := endpointPass(context.Background(), o, []string{file}, filepath.Join(t.TempDir(), "cache.db"), map[string]bool{}); err != nil || len(errs) != 0 {
		t.Fatalf("errs=%v err=%v", errs, err)
	}
	db, err = sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var one int
	if db.QueryRow("SELECT 1 FROM sqlite_master WHERE name = 'studio_vectors'").Scan(&one) == nil {
		t.Error("a folder with no passages kept its studio_vectors")
	}
	// A folder that never had the table is passed over, not an error.
	old := filepath.Join(t.TempDir(), "db.db")
	db, err = sql.Open("sqlite", old)
	if err != nil {
		t.Fatal(err)
	}
	db.Exec("CREATE TABLE entries (inode TEXT)")
	db.Close()
	if _, errs, err := endpointPass(context.Background(), o, []string{old}, filepath.Join(t.TempDir(), "cache.db"), map[string]bool{}); err != nil || len(errs) != 0 {
		t.Fatalf("a folder without the table: errs=%v err=%v", errs, err)
	}
}

// A folder the endpoint model cannot be embedded into loses the vectors it
// had: its gchunks were rewritten since, so the old rows name other text,
// and the pass reports the folder as an error so the sync that asked for a
// model change does not record it as applied.
func TestEndpointPassDropsVectorsOnFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no such model", http.StatusBadRequest)
	}))
	defer srv.Close()
	file := studioDB(t, t.TempDir(), "the first passage", "the second passage")
	db, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		studioVectorsTable,
		"INSERT INTO studio_vectors (cid, model, part, dims, v) VALUES (1, 'old-model', 0, 3, X'000000000000000000000000')",
		"INSERT INTO studio_vectors (cid, model, part, dims, v) VALUES (2, 'old-model', 0, 3, X'000000000000000000000000')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	o := PassOptions{EmbedModel: "new-model", Endpoint: srv.URL, Jobs: 1}
	n, errs, err := endpointPass(context.Background(), o, []string{file}, filepath.Join(t.TempDir(), "cache.db"), map[string]bool{})
	if err != nil || len(errs) != 1 || n != 0 {
		t.Fatalf("n=%d errs=%v err=%v", n, errs, err)
	}
	db, err = sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var one int
	if db.QueryRow("SELECT 1 FROM sqlite_master WHERE name = 'studio_vectors'").Scan(&one) == nil {
		t.Error("a folder whose endpoint pass failed kept its studio_vectors")
	}
	if err := db.QueryRow("SELECT count(*) FROM gchunks").Scan(&one); err != nil || one != 2 {
		t.Errorf("gchunks = %d, %v, want the passages untouched", one, err)
	}
}

// A folder whose db cannot be probed is reported, not passed over: its
// vectors, if it has any, cannot be checked against its passages.
func TestEndpointPassReportsAProbeError(t *testing.T) {
	file := filepath.Join(t.TempDir(), "db.db")
	if err := os.WriteFile(file, []byte("not a database"), 0o644); err != nil {
		t.Fatal(err)
	}
	o := PassOptions{EmbedModel: "m", Endpoint: "http://127.0.0.1:1", Jobs: 1}
	n, errs, err := endpointPass(context.Background(), o, []string{file}, filepath.Join(t.TempDir(), "cache.db"), map[string]bool{})
	if err != nil || len(errs) != 1 || n != 0 {
		t.Fatalf("n=%d errs=%v err=%v", n, errs, err)
	}
	if !strings.Contains(errs[0], file) {
		t.Errorf("errs = %v, want the folder named", errs)
	}
}

// Clearing drops each folder's table and nothing else, and a folder that
// never had one is not written to: a library that never selected an
// endpoint model keeps its indexes as they were.
func TestClearStudioVectors(t *testing.T) {
	with := studioDB(t, t.TempDir(), "the first passage")
	db, err := sql.Open("sqlite", with)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		studioVectorsTable,
		"INSERT INTO studio_vectors (cid, model, part, dims, v) VALUES (1, 'm', 0, 3, X'000000000000000000000000')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	plain := studioDB(t, t.TempDir(), "another passage")
	before, err := os.ReadFile(plain)
	if err != nil {
		t.Fatal(err)
	}
	cleared, errs := clearStudioVectors(context.Background(), []string{with, plain})
	if len(errs) != 0 || cleared != 1 {
		t.Fatalf("cleared=%d errs=%v", cleared, errs)
	}
	for _, file := range []string{with, plain} {
		db, err := sql.Open("sqlite", file)
		if err != nil {
			t.Fatal(err)
		}
		var one int
		if db.QueryRow("SELECT 1 FROM sqlite_master WHERE name = 'studio_vectors'").Scan(&one) == nil {
			t.Errorf("%s kept studio_vectors", file)
		}
		if err := db.QueryRow("SELECT count(*) FROM gchunks").Scan(&one); err != nil || one != 1 {
			t.Errorf("%s: gchunks = %d, %v, want the passage untouched", file, one, err)
		}
		db.Close()
	}
	after, err := os.ReadFile(plain)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("clearing wrote to a folder that never had endpoint vectors")
	}
}

// EndpointHash keeps every character of the text, where ChunkHash keeps
// only the first embedCap: two passages that differ past that cut must not
// share a cached vector. The endpoint is part of the key: the same model
// name at another endpoint answers different vectors.
func TestEndpointHashKeepsTheWholeChunk(t *testing.T) {
	a := strings.Repeat("a", embedCap) + " first"
	b := strings.Repeat("a", embedCap) + " second"
	if EndpointHash("https://one.example/v1", "m", a) == EndpointHash("https://one.example/v1", "m", b) {
		t.Fatal("two passages past the offline cut share a hash")
	}
	if EndpointHash("https://one.example/v1", "m", a) == EndpointHash("https://one.example/v1", "other", a) {
		t.Fatal("two models share a hash for one text")
	}
	if EndpointHash("https://one.example/v1", "m", a) == EndpointHash("https://two.example/v1", "m", a) {
		t.Fatal("two endpoints share a hash for one model and text")
	}
}

// A library's endpoint model that the deployment's search does not embed
// queries with is reported, and the offline pass runs alone: vectors
// nothing could match are not written.
func TestPassReportsAnUnlistedEndpointModel(t *testing.T) {
	idx := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(idx, "db.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.Exec("CREATE TABLE words (tinode TEXT, fname TEXT, wordf TEXT)")
	db.Close()
	var out, errb strings.Builder
	_, err = Pass(context.Background(), PassOptions{
		Index: idx, NoRecurse: true, Backend: "onnx", ONNX: "/nonexistent",
		Out: &out, Err: &errb, Scratch: t.TempDir(), Cache: filepath.Join(t.TempDir(), "cache.db"),
		EmbedModel: "BAAI/bge-small-en-v1.5", Endpoint: "http://127.0.0.1:1",
		EndpointModels: []string{"BAAI/bge-base-en-v1.5"},
	})
	if err == nil || !strings.Contains(err.Error(), "ONNX backend cannot run") {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(errb.String(), "not one of the deployment's embedding models") {
		t.Errorf("stderr = %q", errb.String())
	}
}

// Likewise with no endpoint configured.
func TestPassReportsAMissingEndpoint(t *testing.T) {
	var out, errb strings.Builder
	_, err := Pass(context.Background(), PassOptions{
		Index: t.TempDir(), NoRecurse: true, Backend: "onnx", ONNX: "/nonexistent",
		Out: &out, Err: &errb, Scratch: t.TempDir(), Cache: filepath.Join(t.TempDir(), "cache.db"),
		EmbedModel: "m",
	})
	if err == nil || !strings.Contains(err.Error(), "ONNX backend cannot run") {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(errb.String(), "no embeddings endpoint is configured") {
		t.Errorf("stderr = %q", errb.String())
	}
}
