// Package eval measures a sentence-embedding model on a retrieval set: real
// documents, natural questions about them, and which documents answer each.
//
// It is the groundwork for choosing embedding models per library (issue
// #1097 and the endpoint-model row). For each model it embeds the documents'
// passages and the queries, ranks documents by their best-matching passage,
// and reports recall@K, MRR and nDCG, what the run cost, and a K default:
// the smallest K that keeps nearly all of the recall the model can reach.
//
// It knows nothing of a particular backend. A Vectorizer turns texts into
// unit-length float32 vectors; the ONNX MiniLM the Studio ships and any
// OpenAI-compatible endpoint are the two the CLI wires up.
package eval

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
)

// Vectorizer is one embedding model.
type Vectorizer interface {
	// Name is the model's name in the report.
	Name() string
	// EmbedTexts returns one vector per text, in order.
	EmbedTexts(ctx context.Context, texts []string) (*embed.Embeddings, error)
}

// Doc is one document of the corpus.
type Doc struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

// Query is one retrieval question and the documents that answer it.
type Query struct {
	ID       string   `json:"id"`
	Query    string   `json:"query"`
	Relevant []string `json:"relevant"`
}

// Set is a loaded retrieval set.
type Set struct {
	Corpus  string
	Docs    []Doc
	Queries []Query
	Texts   map[string]string // doc id -> text
}

// Load reads base/manifest.json (a JSON array of Doc) and
// base/queries.jsonl (one Query per line); corpus is the folder the docs'
// paths are under (base when empty).
func Load(base, corpus string) (*Set, error) {
	if corpus == "" {
		corpus = base
	}
	raw, err := os.ReadFile(filepath.Join(base, "manifest.json"))
	if err != nil {
		return nil, err
	}
	var docs []Doc
	if err := json.Unmarshal(raw, &docs); err != nil {
		return nil, fmt.Errorf("manifest.json: %w", err)
	}
	if len(docs) == 0 {
		return nil, errors.New("manifest.json names no documents")
	}
	f, err := os.Open(filepath.Join(base, "queries.jsonl"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var queries []Query
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var q Query
		if err := json.Unmarshal([]byte(line), &q); err != nil {
			return nil, fmt.Errorf("queries.jsonl: %w", err)
		}
		if q.ID == "" || q.Query == "" || len(q.Relevant) == 0 {
			return nil, fmt.Errorf("queries.jsonl: a query needs an id, a query and relevant docs: %s", line)
		}
		queries = append(queries, q)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(queries) == 0 {
		return nil, errors.New("queries.jsonl has no queries")
	}
	s := &Set{Corpus: corpus, Docs: docs, Queries: queries, Texts: map[string]string{}}
	ids := map[string]bool{}
	for _, d := range docs {
		if d.ID == "" || ids[d.ID] {
			return nil, fmt.Errorf("manifest.json: empty or repeated id %q", d.ID)
		}
		ids[d.ID] = true
		b, err := os.ReadFile(filepath.Join(corpus, d.Path))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", d.Path, err)
		}
		s.Texts[d.ID] = string(b)
	}
	for _, q := range queries {
		for _, r := range q.Relevant {
			if !ids[r] {
				return nil, fmt.Errorf("query %s names unknown document %q", q.ID, r)
			}
		}
	}
	return s, nil
}

// Chunking is how documents are cut before embedding, as the index cuts
// passages: Chars per passage, Overlap between neighbours, at most Max per
// document. Step, when set, is how far passages advance; the index derives
// it from the model's embedding window, so its heads tile the text. Cap,
// when set, is how many characters from each passage's start the model
// reads: the offline model's window. Both default to the passage cut
// (Step Chars-Overlap) and the whole passage (Cap 0).
type Chunking struct {
	Chars, Overlap, Step, Cap, Max int
}

// DefaultChunking is the Studio index's passages: 1,000 characters, 120
// overlap, 12 passages, embedded whole as the harness has measured them.
var DefaultChunking = Chunking{Chars: 1000, Overlap: 120, Max: 12}

func (c Chunking) chunks(text string) []string {
	if c.Chars <= 0 {
		c = DefaultChunking
	}
	step := c.Step
	if step <= 0 {
		step = c.Chars - c.Overlap
		if step <= 0 {
			step = c.Chars
		}
	}
	limit := c.Max
	if limit <= 0 {
		limit = 1 << 20
	}
	var out []string
	if c.Chars == 1000 {
		// The index's passage length: cut with its own rule (a passage that
		// is mostly not prose is passed by), at the step being measured.
		out = embed.ChunkStep(text, step, limit)
	} else {
		// A different size is cut here with the same rule (the tail of each
		// step overlaps the next).
		for start := 0; start < len(text); start += step {
			end := min(start+c.Chars, len(text))
			out = append(out, text[start:end])
			if end == len(text) {
				break
			}
		}
		if len(out) > limit {
			out = out[:limit]
		}
	}
	if c.Cap > 0 {
		for i, p := range out {
			out[i] = headRunes(p, c.Cap)
		}
	}
	return out
}

// headRunes is the first n runes of s.
func headRunes(s string, n int) string {
	i := 0
	for j := range s {
		if i == n {
			return s[:j]
		}
		i++
	}
	return s
}

// Passage is one embedded chunk.
type Passage struct {
	Doc   string
	Index int
	Text  string
	Vec   []float32
}

// Run embeds the set's passages and queries with v and ranks.
func Run(ctx context.Context, set *Set, v Vectorizer, c Chunking, ks []int) (*Result, error) {
	if len(ks) == 0 {
		ks = []int{1, 3, 5, 10}
	}
	start := time.Now()
	var passages []Passage
	var chars int
	for _, d := range set.Docs {
		for i, t := range c.chunks(set.Texts[d.ID]) {
			if strings.TrimSpace(t) == "" {
				continue
			}
			chars += len(t)
			passages = append(passages, Passage{Doc: d.ID, Index: i, Text: t})
		}
	}
	if len(passages) == 0 {
		return nil, errors.New("the corpus cut into no passages")
	}
	refs := make([]string, len(passages))
	for i := range passages {
		refs[i] = passages[i].Text
	}
	pt, err := v.EmbedTexts(ctx, refs)
	if err != nil {
		return nil, fmt.Errorf("embedding passages: %w", err)
	}
	if len(pt.Vectors) != len(passages) {
		return nil, fmt.Errorf("the model answered %d passage vectors for %d passages", len(pt.Vectors), len(passages))
	}
	for i := range passages {
		passages[i].Vec = embed.Floats(pt.Vectors[i])
	}
	qtexts := make([]string, len(set.Queries))
	for i := range set.Queries {
		qtexts[i] = set.Queries[i].Query
	}
	qt, err := v.EmbedTexts(ctx, qtexts)
	if err != nil {
		return nil, fmt.Errorf("embedding queries: %w", err)
	}
	if len(qt.Vectors) != len(qtexts) {
		return nil, fmt.Errorf("the model answered %d query vectors for %d queries", len(qt.Vectors), len(qtexts))
	}
	elapsed := time.Since(start)

	maxK := slices.Max(ks)
	res := &Result{
		Model: v.Name(), Dims: qt.Dims, Docs: len(set.Docs), Passages: len(passages),
		Queries: len(set.Queries), Recall: map[int]float64{}, Ks: ks,
		Cost: Cost{
			Calls: pt.Calls + qt.Calls, Tokens: pt.Usage.TotalTokens + qt.Usage.TotalTokens,
			Chars: chars, Duration: elapsed,
		},
	}
	var rr, ndcg float64
	perK := map[int]float64{}
	for qi, q := range set.Queries {
		qv := embed.Floats(qt.Vectors[qi])
		type scored struct {
			doc string
			sim float64
		}
		best := map[string]float64{}
		for i := range passages {
			s := cosine(qv, passages[i].Vec)
			if seen, ok := best[passages[i].Doc]; !ok || s > seen {
				best[passages[i].Doc] = s
			}
		}
		ranked := make([]scored, 0, len(best))
		for d, s := range best {
			ranked = append(ranked, scored{d, s})
		}
		sort.Slice(ranked, func(a, b int) bool {
			if ranked[a].sim != ranked[b].sim {
				return ranked[a].sim > ranked[b].sim
			}
			return ranked[a].doc < ranked[b].doc
		})
		order := make([]string, len(ranked))
		for i := range ranked {
			order[i] = ranked[i].doc
		}
		rel := map[string]bool{}
		for _, r := range q.Relevant {
			rel[r] = true
		}
		for _, k := range ks {
			perK[k] += recallAt(order, rel, k)
		}
		rr += reciprocalRank(order, rel, maxK)
		ndcg += ndcgAt(order, rel, min(10, maxK))
	}
	for _, k := range ks {
		res.Recall[k] = perK[k] / float64(len(set.Queries))
	}
	res.MRR = rr / float64(len(set.Queries))
	res.NDCG = ndcg / float64(len(set.Queries))
	res.MaxRecall = res.Recall[maxK]
	res.RecommendedK, res.KWhy = RecommendK(res.Recall, ks, 0.95, maxK)
	if res.Cost.PricePerMTok > 0 {
		res.Cost.Dollars = float64(res.Cost.Tokens) / 1e6 * res.Cost.PricePerMTok
	}
	return res, nil
}

// Result is one model's run.
type Result struct {
	Model        string          `json:"model"`
	Dims         int             `json:"dims"`
	Docs         int             `json:"docs"`
	Passages     int             `json:"passages"`
	Queries      int             `json:"queries"`
	Ks           []int           `json:"ks"`
	Recall       map[int]float64 `json:"recall"`
	MaxRecall    float64         `json:"maxRecall"`
	MRR          float64         `json:"mrr"`
	NDCG         float64         `json:"ndcg"`
	RecommendedK int             `json:"recommendedK"`
	KWhy         string          `json:"kWhy"`
	Cost         Cost            `json:"cost"`
}

// Cost is what a run used and, for a priced endpoint, what it cost.
type Cost struct {
	Calls        int           `json:"calls"`
	Tokens       int           `json:"tokens"`
	Chars        int           `json:"chars"`
	Duration     time.Duration `json:"durationNs"`
	PricePerMTok float64       `json:"pricePerMTok,omitempty"`
	Dollars      float64       `json:"dollars,omitempty"`
}

// RecommendK is the smallest K whose recall reaches target of the recall
// at maxK, never below 3 (a single rank is too few to hand a walk) and
// never above maxK. It also says why in a word.
func RecommendK(recall map[int]float64, ks []int, target float64, maxK int) (int, string) {
	top := recall[maxK]
	if top <= 0 {
		return min(5, maxK), "no recall at any K"
	}
	sorted := slices.Clone(ks)
	sort.Ints(sorted)
	for _, k := range sorted {
		if k >= 3 && recall[k] >= target*top {
			if k == maxK {
				return k, fmt.Sprintf("only recall@%d reaches the target", maxK)
			}
			return k, fmt.Sprintf("recall@%d keeps %.0f%% of the best", k, 100*recall[k]/top)
		}
	}
	return maxK, fmt.Sprintf("only recall@%d reaches the target", maxK)
}

func cosine(a, b []float32) float64 {
	n := min(len(a), len(b))
	var s float64
	for i := 0; i < n; i++ {
		s += float64(a[i]) * float64(b[i])
	}
	return s
}

// recallAt is the share of the relevant documents found in the first k.
func recallAt(order []string, rel map[string]bool, k int) float64 {
	if len(rel) == 0 {
		return 0
	}
	found := 0
	for _, d := range order[:min(k, len(order))] {
		if rel[d] {
			found++
		}
	}
	return float64(found) / float64(len(rel))
}

// reciprocalRank is 1/rank of the first relevant document within k, 0 if
// none is.
func reciprocalRank(order []string, rel map[string]bool, k int) float64 {
	for i, d := range order[:min(k, len(order))] {
		if rel[d] {
			return 1 / float64(i+1)
		}
	}
	return 0
}

// ndcgAt is nDCG over binary gains.
func ndcgAt(order []string, rel map[string]bool, k int) float64 {
	var dcg, idcg float64
	for i, d := range order[:min(k, len(order))] {
		if rel[d] {
			dcg += 1 / math.Log2(float64(i)+2)
		}
	}
	n := min(k, len(rel))
	for i := 0; i < n; i++ {
		idcg += 1 / math.Log2(float64(i)+2)
	}
	if idcg == 0 {
		return 0
	}
	return dcg / idcg
}

// Markdown is the results as a table for a terminal or a note: the K
// columns are the ones run, so a model's table shows its own K set.
func Markdown(results []*Result) string {
	if len(results) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("| model | dims |")
	for _, k := range results[0].Ks {
		fmt.Fprintf(&b, " recall@%d |", k)
	}
	b.WriteString(" MRR | nDCG | K default | tokens | chars | time | $ |\n")
	b.WriteString("|---|---|")
	for range results[0].Ks {
		b.WriteString("---|")
	}
	b.WriteString("---|---|---|---|---|---|---|\n")
	for _, r := range results {
		fmt.Fprintf(&b, "| %s | %d |", r.Model, r.Dims)
		for _, k := range r.Ks {
			fmt.Fprintf(&b, " %s |", pct(r.Recall, k))
		}
		fmt.Fprintf(&b, " %.3f | %.3f | %d | %d | %d | %s | %s |\n",
			r.MRR, r.NDCG, r.RecommendedK, r.Cost.Tokens, r.Cost.Chars, r.Cost.Duration.Round(time.Millisecond), dollars(r.Cost))
	}
	return b.String()
}

func pct(m map[int]float64, k int) string {
	v, ok := m[k]
	if !ok {
		return "-"
	}
	return fmt.Sprintf("%.1f%%", 100*v)
}

func dollars(c Cost) string {
	if c.PricePerMTok <= 0 {
		return "-"
	}
	return fmt.Sprintf("%.4f", c.Dollars)
}
