// Command emb-eval measures embedding models on a retrieval set: real
// documents, questions about them, and the documents that answer each.
//
//	emb-eval -corpus testdata/embed-eval -docs testdata/embed-eval/docs \
//	  -model 'name=minilm;kind=onnx;dir=/models/minilm-l6' \
//	  -model 'name=bge-small;kind=openai;base=http://127.0.0.1:8000/v1;model=BAAI/bge-small-en-v1.5' \
//	  -md results.md -out results.json
//
// A model spec is semicolon-separated key=value pairs:
//
//	kind=onnx   dir=/path/to/model.onnx+folder   [threads=N]
//	kind=openai base=http://host/v1 model=NAME   [keyenv=VAR] [price=USD-per-MTok]
//	                                            [dims=N] [batch=N]
//
// It embeds the set's passages and queries, ranks documents by their best
// passage, and prints recall@K, MRR, nDCG, cost and a K default per model.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
	"github.com/parallelworks/activate-studio/server-go/internal/embed/eval"
)

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int {
	fs := flag.NewFlagSet("emb-eval", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	base := fs.String("corpus", "testdata/embed-eval", "folder with manifest.json and queries.jsonl")
	corpus := fs.String("docs", "", "folder the manifest's paths are under (the corpus folder when empty)")
	chunk := fs.Int("chunk", 1000, "characters per passage")
	overlap := fs.Int("overlap", 120, "characters shared by neighbouring passages")
	step := fs.Int("step", 0, "characters between passage starts (default chunk-overlap)")
	embedCap := fs.Int("cap", 0, "characters from each passage's start the model reads (default whole passage)")
	maxChunks := fs.Int("maxchunks", 12, "passages embedded per document")
	ks := fs.String("k", "1,3,5,10", "K values to report (keep the largest below the corpus's document count)")
	recallTarget := fs.Float64("recall-target", 0.95, "share of the best recall a K default must keep")
	timeout := fs.Duration("timeout", 30*time.Minute, "time per model")
	out := fs.String("out", "", "write the results as JSON here")
	md := fs.String("md", "", "write the results as a Markdown table here")
	var specs specList
	fs.Var(&specs, "model", "a model spec (repeatable); see the package comment")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if len(specs) == 0 {
		fmt.Fprintln(os.Stderr, "emb-eval: give at least one -model")
		return 2
	}
	ksParsed, err := parseKs(*ks)
	if err != nil {
		fmt.Fprintln(os.Stderr, "emb-eval:", err)
		return 2
	}
	set, err := eval.Load(*base, *corpus)
	if err != nil {
		fmt.Fprintln(os.Stderr, "emb-eval:", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	c := eval.Chunking{Chars: *chunk, Overlap: *overlap, Step: *step, Cap: *embedCap, Max: *maxChunks}
	var results []*eval.Result
	for _, spec := range specs {
		v, price, err := vectorizer(spec)
		if err != nil {
			fmt.Fprintln(os.Stderr, "emb-eval:", err)
			return 2
		}
		fmt.Fprintf(os.Stderr, "emb-eval: %s over %d documents, %d queries\n", v.Name(), len(set.Docs), len(set.Queries))
		runCtx, cancel := context.WithTimeout(ctx, *timeout)
		res, err := eval.Run(runCtx, set, v, c, ksParsed)
		cancel()
		if err != nil {
			fmt.Fprintf(os.Stderr, "emb-eval: %s: %v\n", spec["name"], err)
			return 1
		}
		res.Cost.PricePerMTok = price
		if price > 0 {
			res.Cost.Dollars = float64(res.Cost.Tokens) / 1e6 * price
		}
		// The recall target is the CLI's: recompute the recommendation with it.
		res.RecommendedK, res.KWhy = eval.RecommendK(res.Recall, res.Ks, *recallTarget, res.Ks[len(res.Ks)-1])
		results = append(results, res)
	}
	table := eval.Markdown(results)
	fmt.Print(table)
	fmt.Fprintln(os.Stderr)
	for _, r := range results {
		fmt.Fprintf(os.Stderr, "%s: K default %d (%s)\n", r.Model, r.RecommendedK, r.KWhy)
	}
	if *md != "" {
		if err := os.WriteFile(*md, []byte(table), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "emb-eval:", err)
			return 1
		}
	}
	if *out != "" {
		b, _ := json.MarshalIndent(results, "", "  ")
		if err := os.WriteFile(*out, append(b, '\n'), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "emb-eval:", err)
			return 1
		}
	}
	return 0
}

type specList []map[string]string

func (s *specList) String() string { return fmt.Sprint([]map[string]string(*s)) }

func (s *specList) Set(v string) error {
	m := map[string]string{}
	for _, part := range strings.Split(v, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, val, ok := strings.Cut(part, "=")
		if !ok {
			return fmt.Errorf("model spec: %q is not key=value", part)
		}
		m[strings.TrimSpace(k)] = strings.TrimSpace(val)
	}
	if m["name"] == "" {
		m["name"] = m["model"]
	}
	if m["name"] == "" {
		return fmt.Errorf("model spec needs a name")
	}
	*s = append(*s, m)
	return nil
}

func vectorizer(spec map[string]string) (eval.Vectorizer, float64, error) {
	switch spec["kind"] {
	case "onnx":
		dir := spec["dir"]
		if dir == "" {
			return nil, 0, fmt.Errorf("%s: kind=onnx needs dir=", spec["name"])
		}
		threads, _ := strconv.Atoi(spec["threads"])
		e, err := embed.New(dir, embed.Options{Threads: threads})
		if err != nil {
			return nil, 0, fmt.Errorf("%s: %w", spec["name"], err)
		}
		return &onnxVectorizer{name: spec["name"], e: e}, 0, nil
	case "openai":
		if spec["base"] == "" || spec["model"] == "" {
			return nil, 0, fmt.Errorf("%s: kind=openai needs base= and model=", spec["name"])
		}
		key := spec["key"]
		if env := spec["keyenv"]; env != "" {
			key = os.Getenv(env)
		}
		dims, _ := strconv.Atoi(spec["dims"])
		batch, _ := strconv.Atoi(spec["batch"])
		price, _ := strconv.ParseFloat(spec["price"], 64)
		o := &embed.OpenAI{BaseURL: spec["base"], APIKey: key, Model: spec["model"], Dims: dims, Batch: batch}
		return &openaiVectorizer{name: spec["name"], o: o}, price, nil
	default:
		return nil, 0, fmt.Errorf("%s: kind must be onnx or openai", spec["name"])
	}
}

type onnxVectorizer struct {
	name string
	e    *embed.Embedder
}

func (v *onnxVectorizer) Name() string { return v.name + " (onnx)" }

func (v *onnxVectorizer) EmbedTexts(_ context.Context, texts []string) (*embed.Embeddings, error) {
	blobs, err := v.e.Embed(texts)
	if err != nil {
		return nil, err
	}
	dims := 0
	if len(blobs) > 0 {
		dims = len(blobs[0]) / 4
	}
	return &embed.Embeddings{Vectors: blobs, Dims: dims, Calls: 1}, nil
}

type openaiVectorizer struct {
	name string
	o    *embed.OpenAI
}

func (v *openaiVectorizer) Name() string { return v.name + " (" + v.o.Model + ")" }

func (v *openaiVectorizer) EmbedTexts(ctx context.Context, texts []string) (*embed.Embeddings, error) {
	return v.o.EmbedTexts(ctx, texts)
}

func parseKs(s string) ([]int, error) {
	var out []int
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 1 || n > 1000 {
			return nil, fmt.Errorf("-k: %q is not a K from 1 to 1000", part)
		}
		out = append(out, n)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("-k names no K")
	}
	// Sorted and unique, so the recommendation and table are ordered.
	sortInts(out)
	var uniq []int
	for _, n := range out {
		if len(uniq) == 0 || uniq[len(uniq)-1] != n {
			uniq = append(uniq, n)
		}
	}
	return uniq, nil
}

func sortInts(a []int) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}
