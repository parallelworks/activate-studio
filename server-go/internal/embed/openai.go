package embed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultK is the per-model vector limit a walk starts with for a model
// name. bench/results.md measures these on the retrieval set: bge-small-en
// reaches 98% of its recall at K=5, while the MiniLM, bge-base, gte-base
// and nomic-embed-text models measured need K=10. Unrecognized names get
// 10, the measured majority.
func DefaultK(name string) int {
	if strings.Contains(strings.ToLower(name), "bge-small") {
		return 5
	}
	return 10
}

// An OpenAI-compatible embeddings endpoint: POST <base>/embeddings with
// {"model": ..., "input": [...]} answers one vector per input, as JSON
// floats. This is the endpoint backend for search by meaning: a library
// can choose a model served there instead of the Studio's offline MiniLM,
// and the vectors it writes are named by that model (vector_model_name),
// at that model's own dimensions.
//
// The client does one thing: turns texts into unit-length little-endian
// float32 blobs in the order given, and reports the usage the endpoint
// charged. Whole chunks go over as they are: unlike the MiniLM path there
// is no 800-character cut, because an endpoint model's context is long
// enough for a passage (and the caller can still cut before asking).
type OpenAI struct {
	// BaseURL is the endpoint through its API root, as OpenAI clients take
	// it: https://host/v1. "/embeddings" is appended, unless the URL
	// already ends in /embeddings.
	BaseURL string
	// APIKey, when set, is the bearer token.
	APIKey string
	// Model is the model name the endpoint serves, e.g.
	// "text-embedding-3-small" or "BAAI/bge-small-en-v1.5".
	Model string
	// Dims, when set, is required of every vector; a mismatch is an error
	// rather than a silently wrong index.
	Dims int
	// Batch is how many texts go per request (default 32). Endpoints cap
	// the input count and total tokens per request; a caller with long
	// chunks should lower it.
	Batch int
	// Client is the HTTP client (a 2-minute timeout when nil).
	Client *http.Client
	// Retries is how many times a 429 or 5xx is tried again (default 2).
	// A negative value disables retries, as a caller on a request path with
	// no time to spend may want.
	Retries int
}

// EmbeddingUsage is the tokens an endpoint reported for a call.
type EmbeddingUsage struct {
	PromptTokens int `json:"prompt_tokens"`
	TotalTokens  int `json:"total_tokens"`
}

// Embeddings is the result of embedding a list of texts.
type Embeddings struct {
	// Vectors is one little-endian float32 blob per text, in input order,
	// L2-normalized.
	Vectors [][]byte
	// Dims is the vector length (all vectors agree).
	Dims int
	// Usage is summed over the requests.
	Usage EmbeddingUsage
	// Calls is how many HTTP requests it took.
	Calls int
}

// EmbedTexts embeds texts, in batches, and returns them in order.
func (o *OpenAI) EmbedTexts(ctx context.Context, texts []string) (*Embeddings, error) {
	if o.Model == "" {
		return nil, errors.New("embed: an OpenAI embeddings request needs a model")
	}
	base, err := embeddingsURL(o.BaseURL)
	if err != nil {
		return nil, err
	}
	batch := o.Batch
	if batch <= 0 {
		batch = 32
	}
	out := &Embeddings{Vectors: make([][]byte, len(texts))}
	for start := 0; start < len(texts); start += batch {
		end := min(start+batch, len(texts))
		vecs, dims, usage, err := o.call(ctx, base, texts[start:end])
		if err != nil {
			return nil, err
		}
		if out.Dims != 0 && dims != out.Dims {
			return nil, fmt.Errorf("embed: the endpoint answered %d dimensions, then %d", out.Dims, dims)
		}
		out.Dims = dims
		if o.Dims != 0 && dims != o.Dims {
			return nil, fmt.Errorf("embed: %s answers %d dimensions, not the %d this library expects", o.Model, dims, o.Dims)
		}
		copy(out.Vectors[start:end], vecs)
		out.Usage.PromptTokens += usage.PromptTokens
		out.Usage.TotalTokens += usage.TotalTokens
		out.Calls++
	}
	return out, nil
}

func embeddingsURL(base string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("embed: %q is not an endpoint URL", base)
	}
	if !strings.HasSuffix(strings.TrimRight(u.Path, "/"), "/embeddings") {
		u.Path = strings.TrimRight(u.Path, "/") + "/embeddings"
	}
	return u.String(), nil
}

type openaiRequest struct {
	Model          string   `json:"model"`
	Input          []string `json:"input"`
	EncodingFormat string   `json:"encoding_format"`
}

type openaiResponse struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float64 `json:"embedding"`
	} `json:"data"`
	Usage EmbeddingUsage `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

func (o *OpenAI) call(ctx context.Context, endpoint string, texts []string) ([][]byte, int, EmbeddingUsage, error) {
	body, err := json.Marshal(openaiRequest{Model: o.Model, Input: texts, EncodingFormat: "float"})
	if err != nil {
		return nil, 0, EmbeddingUsage{}, err
	}
	client := o.Client
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Minute}
	}
	retries := o.Retries
	if retries == 0 {
		retries = 2
	} else if retries < 0 {
		retries = 0
	}
	var lastErr error
	for attempt := 0; attempt <= retries; attempt++ {
		if attempt > 0 {
			wait := time.Duration(1<<uint(attempt-1)) * time.Second
			select {
			case <-ctx.Done():
				return nil, 0, EmbeddingUsage{}, ctx.Err()
			case <-time.After(wait):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return nil, 0, EmbeddingUsage{}, err
		}
		req.Header.Set("Content-Type", "application/json")
		if o.APIKey != "" {
			req.Header.Set("Authorization", "Bearer "+o.APIKey)
		}
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		resp.Body.Close()
		if rerr != nil {
			lastErr = rerr
			continue
		}
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("embed: %s answered %d: %s", o.Model, resp.StatusCode, errorText(raw))
			if d, ok := retryAfter(resp.Header.Get("Retry-After")); ok {
				select {
				case <-ctx.Done():
					return nil, 0, EmbeddingUsage{}, ctx.Err()
				case <-time.After(d):
				}
			}
			continue
		}
		if resp.StatusCode != http.StatusOK {
			msg, code := errorInfo(raw)
			// A refusal of a passage longer than the model reads is
			// answered as a request error; the pass narrows its window and
			// asks again rather than leaving the text without a vector.
			if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusRequestEntityTooLarge || resp.StatusCode == http.StatusUnprocessableEntity {
				if chars, tokens, ok := TooLongFrom(msg, code); ok {
					return nil, 0, EmbeddingUsage{}, &TooLongError{Model: o.Model, Status: resp.StatusCode, Message: msg, Chars: chars, Tokens: tokens}
				}
			}
			return nil, 0, EmbeddingUsage{}, fmt.Errorf("embed: %s answered %d: %s", o.Model, resp.StatusCode, msg)
		}
		var parsed openaiResponse
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return nil, 0, EmbeddingUsage{}, fmt.Errorf("embed: %s answered with invalid JSON: %w", o.Model, err)
		}
		if parsed.Error != nil && parsed.Error.Message != "" {
			return nil, 0, EmbeddingUsage{}, fmt.Errorf("embed: %s: %s", o.Model, parsed.Error.Message)
		}
		if len(parsed.Data) != len(texts) {
			return nil, 0, EmbeddingUsage{}, fmt.Errorf("embed: %s answered %d vectors for %d texts", o.Model, len(parsed.Data), len(texts))
		}
		out := make([][]byte, len(texts))
		dims := 0
		for _, d := range parsed.Data {
			if d.Index < 0 || d.Index >= len(texts) {
				return nil, 0, EmbeddingUsage{}, fmt.Errorf("embed: %s answered index %d for %d texts", o.Model, d.Index, len(texts))
			}
			if dims == 0 {
				dims = len(d.Embedding)
			}
			if dims == 0 || len(d.Embedding) != dims {
				return nil, 0, EmbeddingUsage{}, fmt.Errorf("embed: %s answered vectors of different lengths", o.Model)
			}
			out[d.Index] = Blob(normalizeFloats(d.Embedding))
		}
		for _, v := range out {
			if v == nil {
				return nil, 0, EmbeddingUsage{}, fmt.Errorf("embed: %s did not answer every input", o.Model)
			}
		}
		return out, dims, parsed.Usage, nil
	}
	return nil, 0, EmbeddingUsage{}, lastErr
}

// normalizeFloats makes v unit length, in float64 then float32, so a
// cosine distance is its dot product (the ext vectors' scale).
func normalizeFloats(v []float64) []float32 {
	var sum float64
	for _, x := range v {
		sum += x * x
	}
	norm := math.Sqrt(sum)
	if norm == 0 {
		norm = 1
	}
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = float32(x / norm)
	}
	return out
}

func errorText(raw []byte) string {
	msg, _ := errorInfo(raw)
	return msg
}

// errorInfo is an error answer's message and code, as OpenAI-compatible
// servers send them ({"error": {"message": ..., "code": ...}}); a body
// that is not one is its own text, cut short.
func errorInfo(raw []byte) (string, string) {
	var parsed struct {
		Error struct {
			Message string `json:"message"`
			Code    any    `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &parsed) == nil && parsed.Error.Message != "" {
		code, _ := parsed.Error.Code.(string)
		return parsed.Error.Message, code
	}
	s := strings.TrimSpace(string(raw))
	if len(s) > 300 {
		s = s[:300]
	}
	return s, ""
}

func retryAfter(h string) (time.Duration, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(h))
	if err != nil || n < 0 {
		return 0, false
	}
	if n > 60 {
		n = 60
	}
	return time.Duration(n) * time.Second, true
}
