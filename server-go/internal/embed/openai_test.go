package embed

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestOpenAIEmbedTexts(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if r.URL.Path != "/v1/embeddings" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer k" {
			t.Errorf("authorization = %q", got)
		}
		var req struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		if req.Model != "m" {
			t.Errorf("model = %q", req.Model)
		}
		type d struct {
			Index     int       `json:"index"`
			Embedding []float64 `json:"embedding"`
		}
		out := struct {
			Data  []d `json:"data"`
			Usage struct {
				PromptTokens int `json:"prompt_tokens"`
				TotalTokens  int `json:"total_tokens"`
			} `json:"usage"`
		}{Usage: struct {
			PromptTokens int `json:"prompt_tokens"`
			TotalTokens  int `json:"total_tokens"`
		}{PromptTokens: 7 * len(req.Input), TotalTokens: 7 * len(req.Input)}}
		for i := range req.Input {
			// A different direction per input, not unit length: the client
			// must normalize.
			out.Data = append(out.Data, d{Index: i, Embedding: []float64{float64(i + 1), 1, 0}})
		}
		json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()

	o := &OpenAI{BaseURL: srv.URL + "/v1", APIKey: "k", Model: "m", Batch: 2}
	got, err := o.EmbedTexts(context.Background(), []string{"a", "b", "c"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Dims != 3 || len(got.Vectors) != 3 {
		t.Fatalf("dims=%d vectors=%d", got.Dims, len(got.Vectors))
	}
	if got.Calls != 2 {
		t.Errorf("calls = %d, want 2", got.Calls)
	}
	if got.Usage.PromptTokens != 21 {
		t.Errorf("prompt tokens = %d", got.Usage.PromptTokens)
	}
	for i, b := range got.Vectors {
		v := Floats(b)
		var sum float64
		for _, x := range v {
			sum += float64(x) * float64(x)
		}
		if math.Abs(sum-1) > 1e-5 {
			t.Errorf("vector %d is not unit length: %f", i, sum)
		}
		if v[0] <= 0 {
			t.Errorf("vector %d lost its direction: %v", i, v)
		}
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Errorf("server calls = %d", calls)
	}
}

func TestOpenAIEmbedTextsRetriesServerErrors(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.WriteHeader(http.StatusBadGateway)
			w.Write([]byte(`{"error":{"message":"upstream"}}`))
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"data":  []any{map[string]any{"index": 0, "embedding": []float64{1, 0}}},
			"usage": map[string]int{"prompt_tokens": 1, "total_tokens": 1},
		})
	}))
	defer srv.Close()
	o := &OpenAI{BaseURL: srv.URL, Model: "m", Client: srv.Client(), Retries: 1}
	got, err := o.EmbedTexts(context.Background(), []string{"x"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Dims != 2 || atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("dims=%d calls=%d", got.Dims, calls)
	}
}

func TestOpenAIEmbedTextsErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error":{"message":"bad key"}}`))
	}))
	defer srv.Close()
	o := &OpenAI{BaseURL: srv.URL, Model: "m", Client: srv.Client()}
	_, err := o.EmbedTexts(context.Background(), []string{"x"})
	if err == nil || err.Error() == "" {
		t.Fatal("expected an error")
	}
	if want := "bad key"; !contains(err.Error(), want) {
		t.Errorf("error = %v, want it to mention %q", err, want)
	}
}

func TestEmbeddingsURL(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"https://h/v1", "https://h/v1/embeddings"},
		{"https://h/v1/", "https://h/v1/embeddings"},
		{"https://h/v1/embeddings", "https://h/v1/embeddings"},
		{"http://127.0.0.1:8000", "http://127.0.0.1:8000/embeddings"},
	} {
		got, err := embeddingsURL(c.in)
		if err != nil || got != c.want {
			t.Errorf("embeddingsURL(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	if _, err := embeddingsURL("not a url"); err == nil {
		t.Error("expected an error for a bare name")
	}
}

func TestDefaultK(t *testing.T) {
	for name, want := range map[string]int{
		"BAAI/bge-small-en-v1.5":                 5,
		"sentence-transformers/all-MiniLM-L6-v2": 10,
		"BAAI/bge-base-en-v1.5":                  10,
		"thenlper/gte-base":                      10,
		"nomic-ai/nomic-embed-text-v1.5":         10,
		"some-new-model":                         10,
	} {
		if got := DefaultK(name); got != want {
			t.Errorf("DefaultK(%q) = %d; want %d", name, got, want)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
