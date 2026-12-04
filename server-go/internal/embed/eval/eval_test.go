package eval

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
)

// fakeVectorizer maps a text to a small deterministic vector: the count of
// each of a few keywords, so the ranking is known.
type fakeVectorizer struct {
	keys []string
}

func (f fakeVectorizer) Name() string { return "fake" }

func (f fakeVectorizer) EmbedTexts(_ context.Context, texts []string) (*embed.Embeddings, error) {
	out := &embed.Embeddings{Dims: len(f.keys)}
	for _, t := range texts {
		v := make([]float64, len(f.keys))
		low := strings.ToLower(t)
		for i, k := range f.keys {
			v[i] = float64(strings.Count(low, k))
		}
		out.Vectors = append(out.Vectors, embed.Blob(normalize(v)))
	}
	return out, nil
}

func normalize(v []float64) []float32 {
	var s float64
	for _, x := range v {
		s += x * x
	}
	if s == 0 {
		s = 1
	}
	n := math.Sqrt(s)
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = float32(x / n)
	}
	return out
}

func writeSet(t *testing.T) (base, corpus string) {
	t.Helper()
	base = t.TempDir()
	corpus = filepath.Join(base, "docs")
	if err := os.MkdirAll(corpus, 0o755); err != nil {
		t.Fatal(err)
	}
	docs := map[string]string{
		"apples.md": "An apple is a fruit. Apples grow on trees. Orchard apples.",
		"rocks.md":  "A rock is a hard mineral. Rocks form the ground. Granite rock.",
		"music.md":  "Music is sound in time. Musicians play instruments. Orchestra music.",
	}
	for name, text := range docs {
		if err := os.WriteFile(filepath.Join(corpus, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	manifest := `[{"id":"apples","path":"apples.md"},{"id":"rocks","path":"rocks.md"},{"id":"music","path":"music.md"}]`
	if err := os.WriteFile(filepath.Join(base, "manifest.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	queries := `{"id":"q1","query":"fruit that grows on trees","relevant":["apples"]}
{"id":"q2","query":"musicians and instruments","relevant":["music"]}
{"id":"q3","query":"hard mineral ground","relevant":["rocks"]}`
	if err := os.WriteFile(filepath.Join(base, "queries.jsonl"), []byte(queries+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return base, corpus
}

func TestLoadAndRun(t *testing.T) {
	base, corpus := writeSet(t)
	set, err := Load(base, corpus)
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Docs) != 3 || len(set.Queries) != 3 {
		t.Fatalf("docs=%d queries=%d", len(set.Docs), len(set.Queries))
	}
	v := fakeVectorizer{keys: []string{"apple", "rock", "music", "fruit", "instrument", "mineral"}}
	res, err := Run(context.Background(), set, v, DefaultChunking, []int{1, 3})
	if err != nil {
		t.Fatal(err)
	}
	if res.Recall[1] != 1 || res.Recall[3] != 1 {
		t.Errorf("recall@1=%.2f recall@3=%.2f, want 1", res.Recall[1], res.Recall[3])
	}
	if res.MRR != 1 || res.NDCG != 1 {
		t.Errorf("mrr=%.2f ndcg=%.2f", res.MRR, res.NDCG)
	}
	if res.RecommendedK < 3 || res.RecommendedK > 3 {
		t.Errorf("recommended K = %d", res.RecommendedK)
	}
}

func TestRecommendK(t *testing.T) {
	recall := map[int]float64{1: 0.60, 3: 0.90, 5: 0.95, 10: 1.0, 20: 1.0}
	if k, _ := RecommendK(recall, []int{1, 3, 5, 10, 20}, 0.95, 20); k != 5 {
		t.Errorf("K = %d, want 5", k)
	}
	// Never below 3: even a perfect recall@1 is not a default.
	perfect := map[int]float64{1: 1, 3: 1, 5: 1}
	if k, _ := RecommendK(perfect, []int{1, 3, 5}, 0.95, 5); k != 3 {
		t.Errorf("perfect K = %d, want 3", k)
	}
}

func TestRecallAndNDCG(t *testing.T) {
	rel := map[string]bool{"b": true, "d": true}
	order := []string{"a", "b", "c", "d"}
	if got := recallAt(order, rel, 2); got != 0.5 {
		t.Errorf("recall@2 = %v", got)
	}
	if got := recallAt(order, rel, 4); got != 1 {
		t.Errorf("recall@4 = %v", got)
	}
	if got := reciprocalRank(order, rel, 10); got != 0.5 {
		t.Errorf("rr = %v", got)
	}
	if got := ndcgAt(order, map[string]bool{"a": true}, 1); got != 1 {
		t.Errorf("ndcg@1 = %v", got)
	}
}

func TestChunking(t *testing.T) {
	c := Chunking{Chars: 10, Overlap: 3, Max: 3}
	got := c.chunks(strings.Repeat("x", 100))
	if len(got) != 3 {
		t.Fatalf("chunks = %d, want the cap 3", len(got))
	}
	if len(got[0]) != 10 {
		t.Errorf("first chunk length = %d", len(got[0]))
	}
}

func TestLoadRejectsUnknownRelevant(t *testing.T) {
	base, corpus := writeSet(t)
	q := fmt.Sprintf(`{"id":"q","query":"x","relevant":["nope"]}` + "\n")
	if err := os.WriteFile(filepath.Join(base, "queries.jsonl"), []byte(q), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(base, corpus); err == nil {
		t.Fatal("expected an error for a query naming an unknown document")
	}
}
