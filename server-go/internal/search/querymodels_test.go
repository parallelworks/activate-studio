package search

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
)

// embeddingServer answers /v1/embeddings with a 4-dimension vector that
// names the model, after 0 (ok) or the given status.
func embeddingServer(t *testing.T, status int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status != http.StatusOK {
			http.Error(w, "nope", status)
			return
		}
		var req struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		var data []map[string]any
		for i := range req.Input {
			data = append(data, map[string]any{"index": i, "embedding": []float64{1, 0, 0, 0}})
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data, "usage": map[string]int{"prompt_tokens": 1, "total_tokens": 1}})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestQueryVectorsEndpointModels(t *testing.T) {
	srv := embeddingServer(t, http.StatusOK)
	client := &embed.OpenAI{BaseURL: srv.URL + "/v1", Client: srv.Client(), Retries: -1}
	e := &Engine{
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		QueryModels: []QueryModel{
			{Name: "bge-small", Client: client, K: 3},
			{Name: "nomic-embed", Client: client},
		},
	}
	out := e.QueryVectors(context.Background(), "hello")
	if len(out) != 2 {
		t.Fatalf("vectors %+v", out)
	}
	if out[0].Pattern != "bge-small" || out[0].K != 3 {
		t.Errorf("first vector %+v", out[0])
	}
	if out[1].Pattern != "nomic-embed" || out[1].K != 10 {
		t.Errorf("second vector %+v (want the default K)", out[1])
	}
	for _, v := range out {
		if len(v.Hex) != 4*4*2 || strings.Trim(v.Hex, "0123456789abcdef") != "" {
			t.Errorf("%s hex %q is not four floats", v.Pattern, v.Hex)
		}
	}
}

func TestQueryVectorsSkipsAFailingModel(t *testing.T) {
	bad := embeddingServer(t, http.StatusInternalServerError)
	failing := &embed.OpenAI{BaseURL: bad.URL + "/v1", Client: bad.Client(), Retries: -1}
	good := embeddingServer(t, http.StatusOK)
	ok := &embed.OpenAI{BaseURL: good.URL + "/v1", Client: good.Client(), Retries: -1}
	e := &Engine{
		Log:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		QueryModels: []QueryModel{{Name: "down", Client: failing}, {Name: "up", Client: ok}},
	}
	out := e.QueryVectors(context.Background(), "hello")
	if len(out) != 1 || out[0].Pattern != "up" {
		t.Errorf("vectors %+v, want only the model that answered", out)
	}
}
