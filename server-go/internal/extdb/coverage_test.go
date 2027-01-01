package extdb

import (
	"fmt"
	"hash/fnv"
	"math"
	"os"
	"sort"
	"strings"
	"testing"
	"unicode"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
)

// A small retrieval test set for the coverage a library's meaning search
// has over its text. Each document says one distinctive fact, either early
// in its text or past the 800th character. Cut into 2,000-character chunks
// and embedded as the first 800 characters of each, a fact past 800 is not
// embedded at all; cut into the passages of the model's window, every fact
// is. The test ranks the chunks by cosine and asks for the document each
// query names, so it measures the coverage, not the model.
//
// lexiconEmbed is a deterministic stand-in for the Studio's model: a bag of
// hashed words, L2-normalized. A query shares its fact's words with the
// chunk that holds it and nothing with the other documents, so the ranking
// is decided by whether those words were embedded. The same set runs
// through all-MiniLM-L6-v2 in TestRetrievalWithTheStudiosEmbedder when its
// model is present.

// retrievalDoc is one document of the set and the fact it states.
type retrievalDoc struct {
	ID   string
	Fact string
	Text string
}

// retrievalQuery asks for one document's fact.
type retrievalQuery struct {
	Query string
	Doc   string
}

// factAt puts the fact at the given character offset of a document of
// about 4,000 characters, padded with text that shares no distinctive
// word with any query.
func factAt(id, fact string, at int) retrievalDoc {
	filler := "The archive records routine measurements of pressure and flow for the " + id + " study. " +
		"Nothing in this paragraph is unusual; it pads the report so the finding sits where the test needs it. "
	var b strings.Builder
	for b.Len() < at {
		b.WriteString(filler)
	}
	b.WriteString(fact + " ")
	b.WriteString("The rest of the report repeats the same routine measurements and closes with a signature. ")
	for b.Len() < 4000 {
		b.WriteString(filler)
	}
	return retrievalDoc{ID: id, Fact: fact, Text: b.String()}
}

// retrievalDocs is the set: six facts early in their document and six past
// the 800th character.
func retrievalDocs() []retrievalDoc {
	early := []string{
		"The Kestrel-7 calibration uses a zymurgy lattice at 41.7 kelvin.",
		"A quokka colony was found beside the vantablack spillway.",
		"The ninth chronosynclastic coupler weighs 3.14 kilograms.",
		"Operator Petrichor signed off on the obsidian checklist.",
		"The marzipan beacon flashes twice for every glockenspiel pulse.",
		"A single xylophonic valve controls the crimson manifold.",
	}
	deep := []string{
		"The Kestrel-9 calibration uses a solipsistic lattice at 57.2 kelvin.",
		"An axolotl colony was found beside the ultramarine spillway.",
		"The thirteenth hyperborean coupler weighs 6.28 kilograms.",
		"Operator Bellwether signed off on the tangerine checklist.",
		"The nougat beacon flashes twice for every theremin pulse.",
		"A single photonic valve controls the vermilion manifold.",
	}
	var out []retrievalDoc
	for i, f := range early {
		out = append(out, factAt(fmt.Sprintf("early-%02d", i), f, 240))
	}
	for i, f := range deep {
		// Past the 800th character of the 2,000-character first chunk.
		out = append(out, factAt(fmt.Sprintf("deep-%02d", i), f, 1200))
	}
	return out
}

// retrievalQueries asks for each fact with the distinctive words the fact
// uses.
func retrievalQueries(docs []retrievalDoc) []retrievalQuery {
	stop := map[string]bool{
		"The": true, "A": true, "An": true, "was": true, "uses": true, "at": true,
		"found": true, "beside": true, "weighs": true, "signed": true, "off": true, "the": true, "a": true, "an": true,
		"on": true, "flashes": true, "twice": true, "for": true, "every": true,
		"single": true, "controls": true, "Operator": true,
	}
	var out []retrievalQuery
	for _, d := range docs {
		words := []string{}
		for _, w := range strings.Fields(d.Fact) {
			w = strings.Trim(w, ".,")
			if w != "" && !stop[w] {
				words = append(words, w)
			}
		}
		out = append(out, retrievalQuery{Query: strings.Join(words, " "), Doc: d.ID})
	}
	return out
}

// lexiconEmbed is a deterministic bag-of-words vector: each word hashes to
// one of 384 dimensions, term counts are kept, and the vector is made unit
// length, as the Studio's model's are.
func lexiconEmbed(text string, dims int) []float64 {
	v := make([]float64, dims)
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		h := fnv.New32a()
		h.Write([]byte(w))
		v[int(h.Sum32())%dims]++
	}
	var n float64
	for _, x := range v {
		n += x * x
	}
	if n > 0 {
		n = math.Sqrt(n)
		for i := range v {
			v[i] /= n
		}
	}
	return v
}

type rankedChunk struct {
	doc   string
	score float64
}

// retrievalRecall chunks every document at chunkChars, then embeds either
// the first embedChars of each chunk (the old cut) or every passage of the
// model's window (the fix), and counts the queries whose top-ranked chunk
// belongs to the document asked for. coverage is the share of the
// documents' characters that a vector was made from.
func retrievalRecall(docs []retrievalDoc, queries []retrievalQuery, chunkChars int, whole bool, embedFn func([]string) [][]float64) (hits int, coverage float64, tops []string) {
	type chunk struct {
		doc  string
		text string
	}
	var chunks []chunk
	var total, covered float64
	for _, d := range docs {
		r := []rune(d.Text)
		total += float64(len(r))
		seen := make([]bool, len(r))
		for _, c := range Split(d.Text, chunkChars) {
			if whole {
				w := embed.OfflineWindow()
				cr := []rune(c.Text)
				for start := 0; start < len(cr); start += w.Step {
					end := min(start+w.Cap, len(cr))
					for i := start; i < end; i++ {
						seen[c.Start+i] = true
					}
					if end == len(cr) {
						break
					}
				}
				for _, p := range embed.Passages(c.Text, w) {
					chunks = append(chunks, chunk{doc: d.ID, text: p})
				}
				continue
			}
			// The old cut: the first 800 characters of the chunk.
			end := min(c.Start+800, c.End)
			for i := c.Start; i < end; i++ {
				seen[i] = true
			}
			chunks = append(chunks, chunk{doc: d.ID, text: string(r[c.Start:end])})
		}
		for _, ok := range seen {
			if ok {
				covered++
			}
		}
	}
	texts := make([]string, len(chunks))
	for i, c := range chunks {
		texts[i] = c.text
	}
	vectors := embedFn(texts)
	qtexts := make([]string, len(queries))
	for i, q := range queries {
		qtexts[i] = q.Query
	}
	qvecs := embedFn(qtexts)
	for i, q := range queries {
		ranked := make([]rankedChunk, len(chunks))
		for j := range chunks {
			ranked[j] = rankedChunk{doc: chunks[j].doc, score: dot(qvecs[i], vectors[j])}
		}
		sort.SliceStable(ranked, func(a, b int) bool { return ranked[a].score > ranked[b].score })
		if len(ranked) > 0 && ranked[0].doc == q.Doc {
			hits++
		}
		if len(ranked) > 0 {
			tops = append(tops, ranked[0].doc)
		} else {
			tops = append(tops, "")
		}
	}
	return hits, covered / total, tops
}

func dot(a, b []float64) float64 {
	var s float64
	for i := range a {
		s += a[i] * b[i]
	}
	return s
}

func lexiconAll(ts []string) [][]float64 {
	out := make([][]float64, len(ts))
	for i, s := range ts {
		out[i] = lexiconEmbed(s, 4096)
	}
	return out
}

// TestRetrievalCoverage measures the set both ways. The 2,000-character
// chunks with their first 800 embedded miss the facts past 800; every
// passage of the model's window finds all twelve, at 2,000 and at 3,000
// characters a chunk.
func TestRetrievalCoverage(t *testing.T) {
	docs := retrievalDocs()
	queries := retrievalQueries(docs)
	if len(docs) != 12 || len(queries) != 12 {
		t.Fatalf("%d documents, %d queries", len(docs), len(queries))
	}
	oldHits, oldCover, _ := retrievalRecall(docs, queries, ChunkChars, false, lexiconAll)
	newHits, newCover, newTops := retrievalRecall(docs, queries, ChunkChars, true, lexiconAll)
	wideHits, wideCover, _ := retrievalRecall(docs, queries, 3000, true, lexiconAll)
	t.Logf("2,000-char chunks, first 800 embedded: recall@1 %d/%d, coverage %.1f%%", oldHits, len(queries), oldCover*100)
	t.Logf("2,000-char chunks, every passage:      recall@1 %d/%d, coverage %.1f%%", newHits, len(queries), newCover*100)
	t.Logf("3,000-char chunks, every passage:      recall@1 %d/%d, coverage %.1f%%", wideHits, len(queries), wideCover*100)
	for i, q := range queries {
		if newTops[i] != q.Doc {
			t.Logf("miss: %q wanted %s, top %s", q.Query, q.Doc, newTops[i])
		}
	}
	if oldHits != 6 {
		t.Errorf("the truncated chunks found %d of 12; the six early facts are all they can find", oldHits)
	}
	if oldCover > 0.5 {
		t.Errorf("truncated coverage %.1f%%, want about 40%%", oldCover*100)
	}
	if newHits != len(queries) {
		t.Errorf("the passages found %d of %d", newHits, len(queries))
	}
	if newCover < 0.999 {
		t.Errorf("passage coverage %.1f%%", newCover*100)
	}
	if wideHits != len(queries) || wideCover < 0.999 {
		t.Errorf("3,000-character chunks: %d of %d, coverage %.1f%%", wideHits, len(queries), wideCover*100)
	}
}

// TestRetrievalWithTheStudiosEmbedder runs the same set through the
// Studio's ONNX all-MiniLM-L6-v2, which is what searches with it embed
// queries. Needs EMBED_MODEL_DIR and a loadable ONNX Runtime.
func TestRetrievalWithTheStudiosEmbedder(t *testing.T) {
	dir := os.Getenv("EMBED_MODEL_DIR")
	if dir == "" {
		t.Skip("EMBED_MODEL_DIR not set")
	}
	e, err := embed.New(dir, embed.Options{Threads: 2})
	if err != nil {
		t.Skipf("ONNX embedder: %v", err)
	}
	defer e.Close()
	fn := func(texts []string) [][]float64 {
		blobs, err := e.Embed(texts)
		if err != nil {
			t.Fatalf("embed: %v", err)
		}
		out := make([][]float64, len(blobs))
		for i, b := range blobs {
			f := embed.Floats(b)
			v := make([]float64, len(f))
			for j := range f {
				v[j] = float64(f[j])
			}
			out[i] = v
		}
		return out
	}
	docs := retrievalDocs()
	queries := retrievalQueries(docs)
	oldHits, oldCover, _ := retrievalRecall(docs, queries, ChunkChars, false, fn)
	newHits, newCover, _ := retrievalRecall(docs, queries, ChunkChars, true, fn)
	t.Logf("MiniLM: 2,000-char chunks, first 800 embedded: recall@1 %d/%d, coverage %.1f%%", oldHits, len(queries), oldCover*100)
	t.Logf("MiniLM: 2,000-char chunks, every passage:      recall@1 %d/%d, coverage %.1f%%", newHits, len(queries), newCover*100)
	if newHits <= oldHits {
		t.Errorf("every passage found %d, the first 800 found %d", newHits, oldHits)
	}
}
