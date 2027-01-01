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
	batch := e.Endpoint.Batch
	if batch <= 0 {
		batch = 32
	}
	force := e.Force
	// sameAt is the cap at which a refusal that names the window itself was
	// answered by asking again at it, so the next one there cuts smaller.
	sameAt := 0
	for attempt := 0; ; attempt++ {
		// Force is a new endpoint under the same model name: its rows answer
		// different vectors, so all chunks are asked again and replace them.
		work, err := pendingParts(a.db, e.ModelName, win, force)
		if err != nil {
			return st, err
		}
		if len(work) == 0 {
			st.Window = win.Cap
			return st, nil
		}
		dims := 0
		retry := false
		for lo := 0; lo < len(work) && !retry; lo += batch {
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
			if err != nil {
				// Too long for the model: cut the chunks smaller and ask
				// again. The rows written so far are of the old cut, and a
				// smaller cut gives their characters to other passages, so
				// they go first; the window that fits is kept for the next
				// conversion.
				next, ok := embed.NarrowWindow(win, err)
				if ok && next.Cap == win.Cap {
					if sameAt == win.Cap {
						next = embed.WindowForChars(max(embed.MinEndpointChars, win.Cap*3/4))
						sameAt = 0
					} else {
						sameAt = win.Cap
					}
				} else if ok {
					sameAt = 0
				}
				if ok && attempt < maxEmbedRetries {
					win = next
					if e.WindowFile != "" {
						embed.WriteWindow(e.WindowFile, e.Endpoint.BaseURL, e.Endpoint.Model, win.Cap)
					}
					if _, derr := a.db.Exec("DELETE FROM studio_vectors WHERE vector_model_name = ? AND vector_mechanism = ?", e.ModelName, Mechanism); derr != nil {
						return st, derr
					}
					st = EmbedStats{}
					force = false
					retry = true
					break
				}
			}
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
				"distance_metric":   VectorsMetric,
				"embedded_chars":    win.Cap,
				"passage_step":      win.Step,
				"cut":               embed.CutVersion(win),
				"endpoint":          true,
			})
			if err := writeEmbedded(a.db, e.ModelName, string(prov), done, refused, vecs, dims); err != nil {
				return st, err
			}
			st.Chunks += len(done)
		}
		if retry {
			continue
		}
		st.Window = win.Cap
		return st, nil
	}
}

// maxEmbedRetries bounds how often one conversion is cut again after a
// refusal: each narrows the window to three quarters of the last, so from
// the default 800 characters eight reach 78. A server whose real limit is
// below that leaves the refused passages without vectors in the first
// conversion; the next one starts at the learned 78 and fits.
const maxEmbedRetries = 8
