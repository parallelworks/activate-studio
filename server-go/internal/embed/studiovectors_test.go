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
	"strconv"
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
		if r.Method == http.MethodGet {
			// The pass asks what the model reads; this server says nothing.
			http.NotFound(w, r)
			return
		}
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
	n, errs, err := endpointPass(context.Background(), o, []string{file}, cache, map[string]bool{}, nil)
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
	if n, errs, err := endpointPass(context.Background(), o, []string{file}, cache, map[string]bool{}, nil); err != nil || len(errs) != 0 || n != 2 {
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
		if _, errs, err := endpointPass(context.Background(), o, []string{file}, cache, map[string]bool{}, nil); err != nil || len(errs) != 0 {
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
	if _, errs, err := endpointPass(context.Background(), o, []string{file}, filepath.Join(t.TempDir(), "cache.db"), map[string]bool{}, nil); err != nil || len(errs) != 0 {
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
	if _, errs, err := endpointPass(context.Background(), o, []string{old}, filepath.Join(t.TempDir(), "cache.db"), map[string]bool{}, nil); err != nil || len(errs) != 0 {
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
	n, errs, err := endpointPass(context.Background(), o, []string{file}, filepath.Join(t.TempDir(), "cache.db"), map[string]bool{}, nil)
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
	n, errs, err := endpointPass(context.Background(), o, []string{file}, filepath.Join(t.TempDir(), "cache.db"), map[string]bool{}, nil)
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

// refusingServer answers vectors of two dimensions and refuses any input
// longer than max characters, as a model server with a smaller window
// does; it reports no limit.
func refusingServer(t *testing.T, max int, refused, longest *int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			http.NotFound(w, r)
			return
		}
		var req struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		for _, in := range req.Input {
			if len([]rune(in)) > max {
				atomic.AddInt32(refused, 1)
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
					"message": "input is " + strconv.Itoa(len([]rune(in))) + " characters; this model reads at most " + strconv.Itoa(max),
					"type":    "invalid_request_error",
					"code":    "context_length_exceeded",
				}})
				return
			}
		}
		for _, in := range req.Input {
			noteMax(longest, int32(len([]rune(in))))
		}
		data := make([]map[string]any, len(req.Input))
		for i := range req.Input {
			data[i] = map[string]any{"index": i, "embedding": []float64{1, 0}}
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
}

// noteMax raises *p to n, keeping concurrent handlers' larger values.
func noteMax(p *int32, n int32) {
	for {
		old := atomic.LoadInt32(p)
		if n <= old || atomic.CompareAndSwapInt32(p, old, n) {
			return
		}
	}
}

// passagesOf is a folder's chunks and how many passages each has at w.
func passagesOf(t *testing.T, file string, w Window) map[int64]int {
	t.Helper()
	db, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query("SELECT cid, ctext FROM gchunks")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var cid int64
		var text string
		if err := rows.Scan(&cid, &text); err != nil {
			t.Fatal(err)
		}
		out[cid] = len(Passages(text, w))
	}
	return out
}

// vectorsAt is a folder's studio_vectors rows of model, by chunk: their
// passages' count, and whether they are the ones cut at w.
func vectorsAt(t *testing.T, file, model string, w Window) (map[int64]int, bool) {
	t.Helper()
	db, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query("SELECT cid, part FROM studio_vectors WHERE model = ?", model)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64]int{}
	whole := true
	texts := passagesText(t, file, w)
	for rows.Next() {
		var cid int64
		var part int
		if err := rows.Scan(&cid, &part); err != nil {
			t.Fatal(err)
		}
		out[cid]++
		if part < 0 || part >= len(texts[cid]) {
			whole = false
		}
	}
	return out, whole
}

// passagesText is each chunk's passages at w, to compare the stored rows
// against the cut they should hold.
func passagesText(t *testing.T, file string, w Window) map[int64][]string {
	t.Helper()
	db, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query("SELECT cid, ctext FROM gchunks")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64][]string{}
	for rows.Next() {
		var cid int64
		var text string
		if err := rows.Scan(&cid, &text); err != nil {
			t.Fatal(err)
		}
		out[cid] = Passages(text, w)
	}
	return out
}

// An endpoint model that reads fewer characters than the default refuses
// the first cut: the pass narrows to what it reads, cuts the whole library
// again at that window, and every passage gets a vector. The window that
// worked is kept, so the next pass starts there and sees no refusal.
// A refusal that names the window itself is asked again at it once, and a
// second one there cuts smaller: a server counting a passage a little
// longer than its characters must not leave it unembedded.
func TestTheWindowCutsSmallerWhenTheNamedLimitKeepsRefusing(t *testing.T) {
	w := &endpointWindow{win: WindowForChars(700), start: 700}
	err := &TooLongError{Chars: 700}
	if from, to, ok := w.shrink(err); !ok || from != 700 || to != 700 {
		t.Fatalf("first refusal gave %d -> %d, %v; want 700 -> 700", from, to, ok)
	}
	if from, to, ok := w.shrink(err); !ok || from != 700 || to != 525 {
		t.Fatalf("second refusal gave %d -> %d, %v; want 700 -> 525", from, to, ok)
	}
}

func TestEndpointPassCutsToWhatTheServerReads(t *testing.T) {
	var refused, longest int32
	srv := refusingServer(t, 700, &refused, &longest)
	defer srv.Close()
	dir := t.TempDir()
	short := studioDB(t, t.TempDir(), "a short passage of text")
	long := studioDB(t, t.TempDir(), strings.Repeat("a passage of real text. ", 100))
	windowFile := filepath.Join(dir, "embed-window.json")
	var out, errb strings.Builder
	o := PassOptions{EmbedModel: "m", Endpoint: srv.URL, Jobs: 2, EndpointBatch: 4, WindowFile: windowFile, Out: &out, Err: &errb}
	ws := newEndpointWindow(context.Background(), o)
	if ws.cap() != DefaultEndpointChars {
		t.Fatalf("the window starts at %d, want the default %d", ws.cap(), DefaultEndpointChars)
	}
	if _, errs, err := endpointPass(context.Background(), o, []string{short, long}, filepath.Join(dir, "cache.db"), map[string]bool{}, ws); err != nil || len(errs) != 0 {
		t.Fatalf("errs=%v err=%v", errs, err)
	}
	if start, now := ws.narrowed(); start != DefaultEndpointChars || now != 700 {
		t.Fatalf("window %d -> %d, want %d -> 700", start, now, DefaultEndpointChars)
	}
	// The run's second pass, at the window that fits.
	used := map[string]bool{}
	if _, errs, err := endpointPass(context.Background(), o, []string{short, long}, filepath.Join(dir, "cache.db"), used, ws); err != nil || len(errs) != 0 {
		t.Fatalf("errs=%v err=%v", errs, err)
	}
	// Every passage the pass covered is the 700-character cut's, not the
	// wider one's: the keys name the cut, so the table was written from
	// them.
	prefix := CutVersion(WindowForChars(700)) + ":"
	wantKeys := 0
	for _, file := range []string{short, long} {
		for _, n := range passagesOf(t, file, WindowForChars(700)) {
			wantKeys += n
		}
	}
	if len(used) != wantKeys {
		t.Errorf("the pass covered %d passages, want %d at the 700-character cut", len(used), wantKeys)
	}
	for h := range used {
		if !strings.HasPrefix(h, prefix) {
			t.Errorf("a passage's key %q is not the 700-character cut's", h)
			break
		}
	}
	want := WindowForChars(700)
	for _, file := range []string{short, long} {
		rows, whole := vectorsAt(t, file, "m", want)
		if !whole {
			t.Errorf("%s holds a passage outside the cut", file)
		}
		ps := passagesOf(t, file, want)
		for cid, n := range ps {
			if rows[cid] != n {
				t.Errorf("%s: chunk %d has %d vectors, want %d", file, cid, rows[cid], n)
			}
		}
	}
	if atomic.LoadInt32(&refused) == 0 {
		t.Error("the server refused nothing: the pass never asked at the wider window")
	}
	if n := atomic.LoadInt32(&longest); n > 700 {
		t.Errorf("the endpoint saw %d characters, want at most 700", n)
	}
	if !strings.Contains(errb.String(), "refused a passage cut at 800 characters") {
		t.Errorf("the log does not say it was refused:\n%s", errb.String())
	}
	if n := ReadWindow(windowFile, srv.URL, "m"); n != 700 {
		t.Errorf("the window file says %d, want 700", n)
	}
	// A later pass starts at the window that worked: nothing is refused.
	before := atomic.LoadInt32(&refused)
	ws2 := newEndpointWindow(context.Background(), o)
	if ws2.cap() != 700 {
		t.Fatalf("the next pass starts at %d, want the recorded 700", ws2.cap())
	}
	if _, errs, err := endpointPass(context.Background(), o, []string{long}, filepath.Join(t.TempDir(), "cache.db"), map[string]bool{}, ws2); err != nil || len(errs) != 0 {
		t.Fatalf("errs=%v err=%v", errs, err)
	}
	if n := atomic.LoadInt32(&refused) - before; n != 0 {
		t.Errorf("the next pass was refused %d times, want none", n)
	}
}

// A library whose endpoint model reads fewer characters than the default
// is cut again at the window that fits: the endpoint's refusal is answered
// by a smaller passage, not by a folder left without vectors. The test
// names only what the pass had before this change, so it runs on the
// commit it starts from and fails there.
func TestPassRecutsWhatTheEndpointRefuses(t *testing.T) {
	// Every passage is in the cache, so the offline model embeds nothing;
	// the stub stands in for gufi_sqlite3, whose write of the offline
	// vectors is not what this test is about.
	stub := filepath.Join(t.TempDir(), "gufi_sqlite3")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var refused, longest int32
	srv := refusingServer(t, 700, &refused, &longest)
	defer srv.Close()
	docs := []doc{{ino: "1", name: "a.txt", text: paper("quokkas")}}
	root := folder(t, docs)
	cache := filepath.Join(t.TempDir(), "cache.db")
	fill(t, cache, docs)
	var out, errb strings.Builder
	res, err := Pass(context.Background(), PassOptions{
		Index: root, NoRecurse: true, Backend: "lembed", Model: "/nonexistent.gguf",
		GufiSqlite3: stub, Cache: cache, Scratch: t.TempDir(), Out: &out, Err: &errb, Jobs: 2, MaxChunks: 4,
		EmbedModel: "m", Endpoint: srv.URL, EndpointModels: []string{"m"}, EndpointBatch: 4,
	})
	if err != nil {
		t.Fatalf("%v\n%s\n%s", err, out.String(), errb.String())
	}
	if res.EndpointErrors != 0 {
		t.Fatalf("the pass failed %d folders: %s\n%s", res.EndpointErrors, errb.String(), out.String())
	}
	if res.Errors != 0 {
		t.Fatalf("the pass reported %d errors: %s", res.Errors, errb.String())
	}
	db := filepath.Join(root, "db.db")
	want := WindowForChars(700)
	rows, _ := vectorsAt(t, db, "m", want)
	ps := passagesOf(t, db, want)
	if len(ps) == 0 {
		t.Fatal("the pass left no chunks")
	}
	for cid, n := range ps {
		if rows[cid] != n {
			t.Errorf("chunk %d has %d vectors, want %d at the 700-character cut", cid, rows[cid], n)
		}
	}
	if atomic.LoadInt32(&refused) == 0 {
		t.Error("the server refused nothing: the pass never asked at the wider window")
	}
	if n := atomic.LoadInt32(&longest); n > 700 {
		t.Errorf("the endpoint saw %d characters, want at most 700", n)
	}
	if !strings.Contains(errb.String(), "cut at 700 characters") {
		t.Errorf("the log does not say the window it settled at:\n%s", errb.String())
	}
}

// A folder the pass embeds before another one narrows the window keeps its
// wider cut unless the whole library is cut again at the size that fits:
// the run does that, so both folders hold vectors of one window.
func TestTheWholeLibraryIsCutAgainAtTheWindowThatFits(t *testing.T) {
	stub := filepath.Join(t.TempDir(), "gufi_sqlite3")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var refused, longest int32
	srv := refusingServer(t, 700, &refused, &longest)
	defer srv.Close()
	root := t.TempDir()
	a := filepath.Join(root, "a")
	b := filepath.Join(root, "b")
	for _, dir := range []string{a, b} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		execAll(t, filepath.Join(dir, "db.db"), "CREATE TABLE words (tinode TEXT, fname TEXT, wordf TEXT)")
	}
	setWords(t, a, []doc{{ino: "1", name: "a.txt", text: "a short passage of text"}})
	setWords(t, b, []doc{{ino: "2", name: "b.txt", text: paper("quokkas")}})
	cache := filepath.Join(t.TempDir(), "cache.db")
	fill(t, cache, []doc{{ino: "1", name: "a.txt", text: "a short passage of text"}, {ino: "2", name: "b.txt", text: paper("quokkas")}})
	var out, errb strings.Builder
	res, err := Pass(context.Background(), PassOptions{
		Index: root, Backend: "lembed", Model: "/nonexistent.gguf",
		GufiSqlite3: stub, Cache: cache, Scratch: t.TempDir(), Out: &out, Err: &errb, Jobs: 1, MaxChunks: 4,
		EmbedModel: "m", Endpoint: srv.URL, EndpointModels: []string{"m"}, EndpointBatch: 4,
	})
	if err != nil {
		t.Fatalf("%v\n%s\n%s", err, out.String(), errb.String())
	}
	if res.EndpointErrors != 0 {
		t.Fatalf("the pass failed %d folders: %s\n%s", res.EndpointErrors, errb.String(), out.String())
	}
	want := WindowForChars(700)
	for _, dir := range []string{a, b} {
		rows, whole := vectorsAt(t, filepath.Join(dir, "db.db"), "m", want)
		ps := passagesOf(t, filepath.Join(dir, "db.db"), want)
		if len(ps) == 0 {
			t.Fatalf("%s has no chunks", dir)
		}
		if !whole {
			t.Errorf("%s holds a passage outside the 700-character cut", dir)
		}
		for cid, n := range ps {
			if rows[cid] != n {
				t.Errorf("%s: chunk %d has %d vectors, want %d at the 700-character cut", dir, cid, rows[cid], n)
			}
		}
	}
	if !strings.Contains(errb.String(), "cutting the whole library again at 700 characters") {
		t.Errorf("the log does not say the library was cut again:\n%s", errb.String())
	}
	if atomic.LoadInt32(&refused) == 0 {
		t.Error("the server refused nothing: the pass never asked at the wider window")
	}
	if n := atomic.LoadInt32(&longest); n > 700 {
		t.Errorf("the endpoint saw %d characters, want at most 700", n)
	}
}
