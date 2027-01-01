package extdb

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
)

func TestEmbedEndpointWritesWholeChunks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		data := make([]map[string]any, len(req.Input))
		for i := range req.Input {
			// 4 dimensions, not unit length; the client normalizes.
			data[i] = map[string]any{"index": i, "embedding": []float64{1, 2, 3, 4}}
		}
		json.NewEncoder(w).Encode(map[string]any{
			"data":  data,
			"usage": map[string]int{"prompt_tokens": 10 * len(req.Input), "total_tokens": 10 * len(req.Input)},
		})
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "artifact.db")
	a, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("a passage of real text. ", 100) // > 800 characters
	stmts := []string{
		`INSERT INTO ext_assets(inode, mtime, extra_info, outer_file_uuid, asset_id, component_type, member_path_json)
		 VALUES (42, 100, '', 'u1', 'a1', 'file', '{}')`,
		`INSERT INTO ext_bm25(inode, mtime, extra_info, outer_file_uuid, asset_id, chunk_sequence, content)
		 VALUES (42, 100, '', 'u1', 'a1', 0, ?)`,
	}
	if _, err := a.db.Exec(stmts[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec(stmts[1], long); err != nil {
		t.Fatal(err)
	}
	a.Close()

	e := Embedder{ModelName: "BAAI/bge-small-en-v1.5", Endpoint: &embed.OpenAI{BaseURL: srv.URL, Model: "BAAI/bge-small-en-v1.5", Client: srv.Client()}}
	got, err := e.EmbedArtifact(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	// The chunk is longer than the model's window, so it is embedded as
	// several passages and every character gets a vector.
	want := len(embed.Passages(long, embed.WindowForChars(0)))
	if got.Chunks != want {
		t.Fatalf("chunks = %d, want %d", got.Chunks, want)
	}
	db, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var dims int
	var blob []byte
	var content string
	if err := db.db.QueryRow(`SELECT vector_native_dimensions, embedding, chunk_content FROM studio_vectors WHERE vector_model_name = ? AND passage = 0`, e.ModelName).Scan(&dims, &blob, &content); err != nil {
		t.Fatal(err)
	}
	if dims != 4 {
		t.Errorf("native dimensions = %d, want 4", dims)
	}
	if len(blob) != 4*4 {
		t.Errorf("embedding is %d bytes, want 16", len(blob))
	}
	if content != embed.Passages(long, embed.WindowForChars(0))[0] {
		t.Errorf("chunk_content = %q, want the first passage", content)
	}
	var prov string
	if err := db.db.QueryRow(`SELECT indexing_provenance FROM ext_assets WHERE asset_id = 'a1'`).Scan(&prov); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prov, e.ModelName) {
		t.Errorf("provenance %s does not name the model", prov)
	}
}

// It holds in a library folder whose name has % ? #, which a database
// opened as "file:" plus its path would cut at the "?".
func TestDropModelVectorsRemovesOnlyThatModel(t *testing.T) {
	for _, name := range []string{"lib", "a#b?c%d"} {
		t.Run(name, func(t *testing.T) { dropModelVectorsIn(t, filepath.Join(t.TempDir(), name)) })
	}
}

func dropModelVectorsIn(t *testing.T, dir string) {
	os.MkdirAll(dir, 0o755)
	artifact := filepath.Join(dir, "a.db")
	a, err := Create(artifact)
	if err != nil {
		t.Fatal(err)
	}
	ins := "INSERT INTO studio_vectors (" + vecRowCols + ") VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULL)"
	for _, m := range []string{"m1", "m2"} {
		if _, err := a.db.Exec(ins, "a", "u", 0, 0, Mechanism, m, 2, []byte{0, 0, 0, 0, 0, 0, 128, 63}); err != nil {
			t.Fatal(err)
		}
	}
	a.Close()
	s := Spread{Top: filepath.Join(dir, "spread"), Prefix: Prefix, Fsid: "f"}
	db, err := openShard(s.Path(1), true, false)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := begin(db, s.Path(1), Prefix, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"m1", "m2"} {
		if _, err := tx.Exec(ins, "a", "u", 0, 0, Mechanism, m, 2, []byte{0, 0, 0, 0, 0, 0, 128, 63}); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	db.Close()
	n, err := DropModelVectors(context.Background(), artifact, s, "m1")
	if err != nil || n != 2 {
		t.Fatalf("dropped %d %v, want 2", n, err)
	}
	a, err = Create(artifact)
	if err != nil {
		t.Fatal(err)
	}
	var models []string
	rows, err := a.db.Query("SELECT vector_model_name FROM studio_vectors ORDER BY vector_model_name")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var m string
		rows.Scan(&m)
		models = append(models, m)
	}
	rows.Close()
	a.Close()
	if len(models) != 1 || models[0] != "m2" {
		t.Errorf("artifact models after: %v", models)
	}
	db, err = openShard(s.Path(1), false, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var left int
	if err := db.QueryRow("SELECT count(*) FROM studio_vectors WHERE vector_model_name = 'm1'").Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Errorf("the spread tree keeps %d rows of m1", left)
	}
}

// EmbedChars 0 is the documented 800, the same cut the Studio's own model
// reads; every caller leaves it at 0.
func TestEmbedEndpointCutsAtTheDocumentedDefault(t *testing.T) {
	var saw, runes int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		data := make([]any, len(req.Input))
		for i, in := range req.Input {
			if len(in) > saw {
				saw = len(in)
			}
			if n := utf8.RuneCountInString(in); n > runes {
				runes = n
			}
			data[i] = map[string]any{"index": i, "embedding": []float64{1, 0}}
		}
		json.NewEncoder(w).Encode(map[string]any{
			"data":  data,
			"usage": map[string]int{"prompt_tokens": 1, "total_tokens": 1},
		})
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "a.db")
	a, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	// 900 characters, 1,800 bytes: the cut counts characters.
	long := strings.Repeat("é", 900)
	if _, err := a.db.Exec(`INSERT INTO ext_assets(inode, mtime, extra_info, outer_file_uuid, asset_id, component_type, member_path_json) VALUES (1, 2, '', 'u', 'a', 'file', '{}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec(`INSERT INTO ext_bm25(inode, mtime, extra_info, outer_file_uuid, asset_id, chunk_sequence, content) VALUES (1, 2, '', 'u', 'a', 0, ?)`, long); err != nil {
		t.Fatal(err)
	}
	a.Close()
	e := Embedder{ModelName: "m", Endpoint: &embed.OpenAI{BaseURL: srv.URL, Model: "m", Client: srv.Client()}}
	if _, err := e.EmbedArtifact(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	if saw != 1600 || runes != 800 {
		t.Errorf("the endpoint saw %d bytes, %d characters, want 1,600 bytes of the documented 800 characters", saw, runes)
	}
}

// An endpoint that refuses a passage longer than it reads is answered by a
// smaller cut: every passage of the chunk gets a vector, the window that
// fit is kept for the next conversion, and the provenance names it.
func TestEmbedEndpointRecutsWhatTheServerRefuses(t *testing.T) {
	var refused, longest int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		for _, in := range req.Input {
			if utf8.RuneCountInString(in) > 700 {
				atomic.AddInt32(&refused, 1)
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
					"message": "input is too long for this model, which reads at most 700 characters",
					"code":    "context_length_exceeded",
				}})
				return
			}
		}
		for _, in := range req.Input {
			for {
				old := atomic.LoadInt32(&longest)
				if n := int32(utf8.RuneCountInString(in)); n <= old || atomic.CompareAndSwapInt32(&longest, old, n) {
					break
				}
			}
		}
		data := make([]map[string]any, len(req.Input))
		for i := range req.Input {
			data[i] = map[string]any{"index": i, "embedding": []float64{1, 0}}
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "artifact.db")
	a, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("a passage of real text. ", 40) // 1,000 characters
	if _, err := a.db.Exec(`INSERT INTO ext_assets(inode, mtime, extra_info, outer_file_uuid, asset_id, component_type, member_path_json) VALUES (1, 2, '', 'u', 'a', 'file', '{}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec(`INSERT INTO ext_bm25(inode, mtime, extra_info, outer_file_uuid, asset_id, chunk_sequence, content) VALUES (1, 2, '', 'u', 'a', 0, ?)`, long); err != nil {
		t.Fatal(err)
	}
	a.Close()
	windowFile := filepath.Join(t.TempDir(), "embed-window.json")
	e := Embedder{ModelName: "m", Endpoint: &embed.OpenAI{BaseURL: srv.URL, Model: "m", Client: srv.Client()}, WindowFile: windowFile}
	got, err := e.EmbedArtifact(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Failed != 0 {
		t.Fatalf("%d passages were refused and left without a vector: %s", got.Failed, got.FirstError)
	}
	if got.Window != 700 {
		t.Errorf("the window is %d, want 700", got.Window)
	}
	if atomic.LoadInt32(&refused) == 0 {
		t.Error("the server refused nothing: the conversion never asked at the wider window")
	}
	if n := atomic.LoadInt32(&longest); n > 700 {
		t.Errorf("the endpoint saw %d characters, want at most 700", n)
	}
	want := len(embed.Passages(long, embed.WindowForChars(700)))
	db, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.db.QueryRow(`SELECT count(*) FROM studio_vectors WHERE vector_model_name = 'm'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != want {
		t.Errorf("%d vectors, want %d at the 700-character cut", n, want)
	}
	var prov string
	if err := db.db.QueryRow(`SELECT indexing_provenance FROM ext_assets WHERE asset_id = 'a'`).Scan(&prov); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prov, `"cut":"w700.`) {
		t.Errorf("provenance %s does not name the cut it was written at", prov)
	}
	if c := embed.ReadWindow(windowFile, srv.URL, "m"); c != 700 {
		t.Errorf("the window file says %d, want 700", c)
	}
}

// A server that counts a passage a little longer than its characters (or
// names a limit another folder has already narrowed to) still leaves no
// passage without a vector: the conversion asks again at the named window
// once, then cuts smaller than it.
func TestEmbedEndpointCutsSmallerWhenTheNamedLimitKeepsRefusing(t *testing.T) {
	var longest int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		for _, in := range req.Input {
			if utf8.RuneCountInString(in) > 690 {
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
					"message": "input is too long: this model reads at most 700 characters",
					"code":    "context_length_exceeded",
				}})
				return
			}
		}
		for _, in := range req.Input {
			for {
				old := atomic.LoadInt32(&longest)
				if n := int32(utf8.RuneCountInString(in)); n <= old || atomic.CompareAndSwapInt32(&longest, old, n) {
					break
				}
			}
		}
		data := make([]map[string]any, len(req.Input))
		for i := range req.Input {
			data[i] = map[string]any{"index": i, "embedding": []float64{1, 0}}
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "artifact.db")
	a, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("a passage of real text. ", 40) // 1,000 characters
	if _, err := a.db.Exec(`INSERT INTO ext_assets(inode, mtime, extra_info, outer_file_uuid, asset_id, component_type, member_path_json) VALUES (1, 2, '', 'u', 'a', 'file', '{}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec(`INSERT INTO ext_bm25(inode, mtime, extra_info, outer_file_uuid, asset_id, chunk_sequence, content) VALUES (1, 2, '', 'u', 'a', 0, ?)`, long); err != nil {
		t.Fatal(err)
	}
	a.Close()
	e := Embedder{ModelName: "m", Endpoint: &embed.OpenAI{BaseURL: srv.URL, Model: "m", Client: srv.Client()}}
	got, err := e.EmbedArtifact(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Failed != 0 {
		t.Fatalf("%d passages were refused and left without a vector: %s", got.Failed, got.FirstError)
	}
	if got.Window != 525 {
		t.Errorf("the window is %d, want 525", got.Window)
	}
	if n := atomic.LoadInt32(&longest); n > 690 {
		t.Errorf("the endpoint saw %d characters, want at most 690", n)
	}
	want := len(embed.Passages(long, embed.WindowForChars(525)))
	db, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.db.QueryRow(`SELECT count(*) FROM studio_vectors WHERE vector_model_name = 'm'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != want {
		t.Errorf("%d vectors, want %d at the 525-character cut", n, want)
	}
}

// A window change re-cuts the chunk even where the passage count happens
// to be the same: the stored rows' cut is not the one in force, so their
// text is another cut's and they are embedded again.
func TestEmbedEndpointCutsAgainWhenTheWindowChanges(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		data := make([]map[string]any, len(req.Input))
		for i := range req.Input {
			data[i] = map[string]any{"index": i, "embedding": []float64{1, 0}}
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "artifact.db")
	a, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	// 1,000 characters: two passages at 800 and two at 700, so only the cut
	// tells the stored rows apart.
	text := strings.Repeat("x", 1000)
	if _, err := a.db.Exec(`INSERT INTO ext_assets(inode, mtime, extra_info, outer_file_uuid, asset_id, component_type, member_path_json) VALUES (1, 2, '', 'u', 'a', 'file', '{}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec(`INSERT INTO ext_bm25(inode, mtime, extra_info, outer_file_uuid, asset_id, chunk_sequence, content) VALUES (1, 2, '', 'u', 'a', 0, ?)`, text); err != nil {
		t.Fatal(err)
	}
	a.Close()
	client := &embed.OpenAI{BaseURL: srv.URL, Model: "m", Client: srv.Client()}
	first, err := Embedder{ModelName: "m", Endpoint: client}.EmbedArtifact(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if first.Chunks != 2 {
		t.Fatalf("first conversion embedded %d passages, want 2", first.Chunks)
	}
	second, err := Embedder{ModelName: "m", MaxChars: 700, Endpoint: client}.EmbedArtifact(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if second.Chunks != 2 {
		t.Fatalf("second conversion embedded %d passages, want the 2 of the 700-character cut", second.Chunks)
	}
	db, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var content string
	if err := db.db.QueryRow(`SELECT chunk_content FROM studio_vectors WHERE vector_model_name = 'm' AND passage = 0`).Scan(&content); err != nil {
		t.Fatal(err)
	}
	if want := embed.Passages(text, embed.WindowForChars(700))[0]; content != want {
		t.Errorf("passage 0 is %d characters, want the 700-character cut's %d", len(content), len(want))
	}
}
