package extdb

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
)

// angleVec is a unit vector of n floats at angle a in its first two
// dimensions, as bytes.
func angleVec(n int, a float64) []byte {
	b := make([]byte, 4*n)
	binary.LittleEndian.PutUint32(b, math.Float32bits(float32(math.Cos(a))))
	binary.LittleEndian.PutUint32(b[4:], math.Float32bits(float32(math.Sin(a))))
	return b
}

// withMetric makes VecShards declare ext_vectors with metric until the
// test ends, as a Studio before L2 did with cosine.
func withMetric(t *testing.T, metric string) {
	schema, decl := VectorsSchema, vectorsDecl
	VectorsSchema = strings.Replace(schema, "distance_metric="+VectorsMetric, "distance_metric="+metric, 1)
	vectorsDecl = "distance_metric=" + metric
	t.Cleanup(func() { VectorsSchema, vectorsDecl = schema, decl })
}

// A library whose shards are declared cosine (an earlier Studio's) and L2
// (this one's), together, is searched by meaning as one declared either
// way alone: the same rows, in the same order, at the same distances, for
// the Studio's offline model (384 dimensions) and an endpoint model (2),
// through vec0's MATCH and, for tables at another size, the plain path.
// Each shard's provenance says what its ext_vectors was declared with.
func TestMixedMetricsSearchAlike(t *testing.T) {
	bin := convertBin(t)
	files, vecs := map[string]string{}, map[string][]byte{}
	for i, f := range []string{"a/a1.txt", "a/a2.txt", "a/a3.txt", "a/a4.txt", "b/b1.txt", "b/b2.txt", "b/b3.txt", "b/b4.txt"} {
		// Angles 0.13 apart, a's and b's interleaved, with no two alike.
		files[f] = fmt.Sprintf("passage %d about the estuary", i)
		vecs[f] = angleVec(384, 0.13*float64(i)+0.05*float64(i%3))
	}
	src, tree := studioTreeVecs(t, bin, files, nil, vecs)
	// The endpoint's meaning: the passage's number as an angle.
	num := regexp.MustCompile(`passage (\d+)`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		data := make([]map[string]any, len(req.Input))
		for i, in := range req.Input {
			n := 0
			if m := num.FindStringSubmatch(in); m != nil {
				n, _ = strconv.Atoi(m[1])
			}
			a := 0.21*float64(n) + 0.04*float64(n%2)
			data[i] = map[string]any{"index": i, "embedding": []float64{math.Cos(a), math.Sin(a)}}
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data, "usage": map[string]int{"prompt_tokens": len(req.Input), "total_tokens": len(req.Input)}})
	}))
	defer srv.Close()
	const model = "test/endpoint-2d"
	opts := ConvertOptions{Dir: filepath.Join(t.TempDir(), ".extdb"), Source: src, GufiBin: bin, Vectors: true,
		Endpoint: &embed.OpenAI{BaseURL: srv.URL, Model: model, Client: srv.Client()}, EmbedModel: model}

	sqlite := func(db, sql string) string {
		out, err := exec.Command(filepath.Join(bin, "gufi_sqlite3"), db, sql).CombinedOutput()
		if err != nil || strings.Contains(string(out), "Error") {
			t.Fatalf("%s: %s: %v %s", db, sql, err, out)
		}
		return strings.ReplaceAll(strings.TrimSpace(string(out)), "\x1e", "|")
	}
	shards := func(dir string) []string {
		got, _ := filepath.Glob(filepath.Join(tree, dir, "ext_*.db"))
		if len(got) == 0 {
			t.Fatalf("no shards in %s", dir)
		}
		return got
	}
	// declared is each shard's metric as its ext_vectors declares it and
	// as its files' provenance says, which must agree.
	declared := func(dir string) string {
		var out []string
		for _, s := range shards(dir) {
			got := sqlite(s, "SELECT (SELECT CASE WHEN sql LIKE '%distance_metric=cosine%' THEN 'cosine' WHEN sql LIKE '%distance_metric=L2%' THEN 'L2' ELSE sql END FROM sqlite_master WHERE name = 'ext_vectors') "+
				"|| ' ' || (SELECT group_concat(DISTINCT json_extract(indexing_provenance, '$.semantic.distance_metric')) FROM ext_assets);")
			f := strings.Fields(got)
			if len(f) != 2 || f[0] != f[1] {
				t.Errorf("%s: declared and provenance differ: %q", s, got)
			}
			out = append(out, f[0])
		}
		slices.Sort(out)
		return strings.Join(slices.Compact(out), ",")
	}
	ext := `\.db$`
	lim := gufi.WalkLimits{Vectors: 6, VectorsPerDir: 2, External: &ext, CommonOnly: true}
	var queries [][]gufi.QueryVector
	for _, a := range []float64{0.1, 0.47, 0.9} {
		queries = append(queries, []gufi.QueryVector{
			{Pattern: "%all-MiniLM-L6-v2", Hex: strings.ToUpper(hex.EncodeToString(angleVec(384, a)))},
			{Pattern: model, Hex: strings.ToUpper(hex.EncodeToString(angleVec(2, a+0.3))), K: 3},
		})
	}
	// search is each query's vector rows, as the walk orders them; with
	// passages, which do not change them.
	search := func(passages ...int) string {
		var out []string
		l := lim
		if len(passages) > 0 {
			l.Passages, l.PassageFiles = passages[0], 8
		}
		for i, q := range queries {
			stages := gufi.OnePassStages("nothing-by-name", l, []string{tree}, q, nil)
			args := append([]string{"-n", "2", "-d", "\x1e", "-a", "1", "--no-print-sql-on-err"}, stages...)
			res, err := exec.Command(filepath.Join(bin, "gufi_query"), append(args, tree)...).Output()
			if err != nil {
				t.Fatalf("gufi_query: %v", err)
			}
			n := 0
			for _, r := range gufi.WalkRows(string(res), []string{tree}, []string{tree}) {
				if gufi.IsVectorKind(r.Kind) {
					out = append(out, fmt.Sprintf("q%d %s %s %v", i, r.Kind, strings.TrimPrefix(r.Path, tree+"/"), r.R))
					n++
				}
			}
			if n < 4 {
				t.Fatalf("query %d found %d passages", i, n)
			}
		}
		return strings.Join(out, "\n")
	}

	// As an earlier Studio wrote it: every shard cosine.
	withMetric(t, "cosine")
	if rep, err := ConvertTree(context.Background(), tree, opts); err != nil || rep.Vectors == 0 || rep.EmbedModel != model {
		t.Fatalf("cosine: %+v %v", rep, err)
	}
	if got := declared("a") + " " + declared("b"); got != "cosine cosine" {
		t.Fatalf("declared %s", got)
	}
	before := search()
	if got := search(5); got != before {
		t.Errorf("cosine shards with passages search otherwise:\n%s\nwant\n%s", got, before)
	}
	t.Logf("the search, all shards cosine:\n%s", before)
	saved := map[string][]byte{}
	for _, s := range shards("b") {
		saved[s], _ = os.ReadFile(s)
	}

	// This Studio: every shard L2.
	VectorsSchema, vectorsDecl = strings.Replace(VectorsSchema, "distance_metric=cosine", "distance_metric="+VectorsMetric, 1), "distance_metric="+VectorsMetric
	if rep, err := ConvertTree(context.Background(), tree, opts); err != nil || rep.Vectors == 0 {
		t.Fatalf("L2: %+v %v", rep, err)
	}
	if got := declared("a") + " " + declared("b"); got != "L2 L2" {
		t.Fatalf("declared %s", got)
	}
	if got := search(); got != before {
		t.Errorf("L2 shards search otherwise:\n%s\nwant\n%s", got, before)
	}
	if got := search(5); got != before {
		t.Errorf("L2 shards with passages search otherwise:\n%s\nwant\n%s", got, before)
	}

	// Both: b's shards as the earlier Studio wrote them.
	for s, b := range saved {
		if err := os.WriteFile(s, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := declared("a") + " " + declared("b"); got != "L2 cosine" {
		t.Fatalf("declared %s", got)
	}
	if got := search(); got != before {
		t.Errorf("mixed shards search otherwise:\n%s\nwant\n%s", got, before)
	}
	if got := search(5); got != before {
		t.Errorf("mixed shards with passages search otherwise:\n%s\nwant\n%s", got, before)
	}

	// The plain path: ext_vectors at 384 floats, which MATCH cannot search
	// at the query's padding, a's declared L2 and b's cosine.
	for dir, metric := range map[string]string{"a": "L2", "b": "cosine"} {
		schema := strings.Replace(VectorsSchema, "FLOAT32[4096] distance_metric="+VectorsMetric, "FLOAT32[384] distance_metric="+metric, 1)
		cols := "inode, mtime, extra_info, outer_file_uuid, asset_id, embedding_id, chunk_id, vector_mechanism, vector_model_name, vector_native_dimensions, page_number, chunk_content"
		for _, s := range shards(dir) {
			sqlite(s, "CREATE TABLE temp.k AS SELECT "+cols+", substr(embedding, 1, 1536) AS e FROM ext_vectors; DROP VIEW ext_vectors_v; DROP TABLE ext_vectors; "+schema+
				" INSERT INTO ext_vectors ("+cols+", vector_stored_dimensions, embedding) SELECT "+cols+", 384, vec_f32(e) FROM temp.k;")
		}
	}
	if got := sqlite(shards("a")[0], "SELECT sql LIKE '%FLOAT32[384] distance_metric=L2%' FROM sqlite_master WHERE name = 'ext_vectors';"); got != "1" {
		t.Fatalf("a's table: %s", got)
	}
	if got := search(); got != before {
		t.Errorf("the plain path searches otherwise:\n%s\nwant\n%s", got, before)
	}
	if got := search(5); got != before {
		t.Errorf("the plain path with passages searches otherwise:\n%s\nwant\n%s", got, before)
	}
}

// VecShards refuses a schema whose declaration it cannot give a chunk
// size to, before it writes anything.
func TestVecShardsRefusesASchemaWithoutItsDeclaration(t *testing.T) {
	schema := VectorsSchema
	t.Cleanup(func() { VectorsSchema = schema })
	VectorsSchema = strings.Replace(schema, vectorsDecl, "distance_metric=cosine", 1)
	err := VecShards(context.Background(), "/nonexistent/gufi_sqlite3", []ShardVectors{{Path: filepath.Join(t.TempDir(), "ext_ur.db"), Vectors: 2}})
	if err == nil || !strings.Contains(err.Error(), `declares "distance_metric=L2" 0 times, not once, so no shard's vectors are written`) {
		t.Fatalf("got %v", err)
	}
}
