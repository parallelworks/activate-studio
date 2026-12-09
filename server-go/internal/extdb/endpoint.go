package extdb

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
)

// embedEndpoint fills an artifact's studio_vectors from an OpenAI-compatible
// embeddings endpoint: one vector per passage of each ext_bm25 chunk, the
// chunk cut at the model's window, at the endpoint model's own dimensions.
// It is the index-time half of the endpoint backend: the vectors it writes
// carry the model's name, so the search walk finds them with that model's
// query vector.
func (e Embedder) embedEndpoint(ctx context.Context, artifact string) (EmbedStats, error) {
	var st EmbedStats
	win := embed.WindowForChars(e.MaxChars)
	a, err := Create(artifact)
	if err != nil {
		return st, err
	}
	defer a.Close()
	// Force is a new endpoint under the same model name: its rows answer
	// different vectors, so all chunks are asked again and replace them.
	work, err := pendingParts(a.db, e.ModelName, win, e.Force)
	if err != nil {
		return st, err
	}
	if len(work) == 0 {
		return st, nil
	}
	batch := e.Endpoint.Batch
	if batch <= 0 {
		batch = 32
	}
	dims := 0
	for lo := 0; lo < len(work); lo += batch {
		if err := ctx.Err(); err != nil {
			return st, err
		}
		hi := min(lo+batch, len(work))
		part := work[lo:hi]
		texts := make([]string, len(part))
		for i, p := range part {
			texts[i] = p.text
		}
		res, err := e.Endpoint.EmbedTexts(ctx, texts)
		var done []embedPart
		var vecs [][]byte
		var refused []embedPart
		if err == nil && res != nil && len(res.Vectors) == len(part) && res.Dims > 0 {
			done, vecs = part, res.Vectors
			if dims == 0 {
				dims = res.Dims
			} else if res.Dims != dims {
				return st, fmt.Errorf("extdb: the endpoint answers %d dimensions, then %d", dims, res.Dims)
			}
		} else {
			// The endpoint refused the batch: find the passages it cannot
			// embed one at a time, so one of them does not cost the rest.
			// They are counted and the first is named; they keep their
			// text but no vector.
			for _, p := range part {
				if err := ctx.Err(); err != nil {
					return st, err
				}
				r, e2 := e.Endpoint.EmbedTexts(ctx, []string{p.text})
				if e2 != nil {
					refused = append(refused, p)
					st.Failed++
					if st.FirstError == "" {
						st.FirstError = e2.Error()
					}
					continue
				}
				if r == nil || r.Dims == 0 || len(r.Vectors) != 1 || len(r.Vectors[0]) != r.Dims*4 {
					refused = append(refused, p)
					st.Failed++
					if st.FirstError == "" {
						st.FirstError = "the endpoint answered no vector"
					}
					continue
				}
				if dims == 0 {
					dims = r.Dims
				} else if r.Dims != dims {
					return st, fmt.Errorf("extdb: the endpoint answers %d dimensions, then %d", dims, r.Dims)
				}
				done = append(done, p)
				vecs = append(vecs, r.Vectors[0])
			}
		}
		if len(done) == 0 {
			if len(refused) == 0 {
				continue
			}
			// Every passage was refused. There is no vector to check a
			// dimension against, but the refused passages' old rows must
			// still go; the run goes on and counts them.
			if err := writeEmbedded(a.db, e.ModelName, "", nil, refused, nil, 0); err != nil {
				return st, err
			}
			continue
		}
		if e.Dims != 0 && dims != e.Dims {
			return st, fmt.Errorf("extdb: the endpoint answers %d dimensions, not the %d configured", dims, e.Dims)
		}
		if dims <= 0 || dims > StoredDims {
			return st, fmt.Errorf("extdb: %d dimensions do not fit the %d stored", dims, StoredDims)
		}
		prov, _ := json.Marshal(map[string]any{
			"model_name":        e.ModelName,
			"native_dimensions": dims,
			"stored_dimensions": StoredDims,
			"normalized":        true,
			"distance_metric":   "cosine",
			"embedded_chars":    win.Cap,
			"passage_step":      win.Step,
			"endpoint":          true,
		})
		if err := writeEmbedded(a.db, e.ModelName, string(prov), done, refused, vecs, dims); err != nil {
			return st, err
		}
		st.Chunks += len(done)
	}
	return st, nil
}
