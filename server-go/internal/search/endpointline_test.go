package search

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// endpointOf answers /v1/embeddings with a made-up unit vector of dims
// floats for every input.
func endpointOf(t *testing.T, dims int) *embed.OpenAI {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		v := make([]float64, dims)
		for i := range v {
			v[i] = math.Sin(float64(i)*0.37+0.1) / math.Sqrt(float64(dims)/2)
		}
		var data []map[string]any
		for i := range req.Input {
			data = append(data, map[string]any{"index": i, "embedding": v})
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data, "usage": map[string]int{"prompt_tokens": 1, "total_tokens": 1}})
	}))
	t.Cleanup(srv.Close)
	return &embed.OpenAI{BaseURL: srv.URL + "/v1", Client: srv.Client(), Retries: -1}
}

// lineEngine is an engine over a main library of n files in ten folders,
// indexed by the GUFI in STUDIO_GUFI_BIN (default /opt/gufi/bin) with
// forward slashes, as the Studio hands a GUFI built under Cygwin its paths.
func lineEngine(t *testing.T, n int) *Engine {
	t.Helper()
	bin := os.Getenv("STUDIO_GUFI_BIN")
	if bin == "" {
		bin = realGufi
	}
	if _, err := exec.LookPath(filepath.Join(bin, "gufi_dir2index")); err != nil {
		t.Skip("GUFI not installed")
	}
	dir := t.TempDir()
	kb, ix := filepath.Join(dir, "kb"), filepath.Join(dir, "ix")
	for i := range n {
		write(t, filepath.Join(kb, fmt.Sprintf("d%d", i%10), fmt.Sprintf("f%05d.txt", i)), i+1)
	}
	os.MkdirAll(filepath.Join(ix, "gufi"), 0o755)
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", filepath.ToSlash(kb), filepath.ToSlash(filepath.Join(ix, "gufi"))).CombinedOutput(); err != nil {
		t.Fatalf("%s %v", out, err)
	}
	gufiIndex := filepath.Join(ix, "gufi", "kb")
	local := gufi.NewRunner(gufi.NewLocal(bin), nil, gufi.RunnerOptions{Threads: 4})
	getenv := func(string) string { return "" }
	reg := libraries.New(libraries.Options{KBRoot: kb, IndexBase: ix, GufiIndex: gufiIndex, GufiBin: bin, Getenv: getenv, Runner: local})
	reg.Probe(context.Background(), gufiIndex)
	t.Cleanup(reg.CountedForTests)
	return &Engine{Reg: reg, GufiBin: bin, GufiIndex: gufiIndex, KBRoot: kb, IndexBase: ix, Getenv: getenv, Local: local,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

// A search of a library on this computer with an endpoint model beside it
// runs whole, whatever the model's dimensions: its files are found by
// name and nothing is left out, as without the model. Windows starts
// gufi_query with a command line of at most 32,767 characters, which the
// model's vector, written out in the walk's statements, can pass.
func TestASearchWithAnEndpointModelRunsWhole(t *testing.T) {
	for _, dims := range []int{0, 384, 1536, 3072} {
		t.Run(fmt.Sprintf("%d dimensions", dims), func(t *testing.T) {
			e := lineEngine(t, 30)
			if dims > 0 {
				e.QueryModels = []QueryModel{{Name: "text-embedding-made-up", Client: endpointOf(t, dims)}}
			}
			single := libraries.ViewerOf("")
			libs, _, err := e.Reg.Scope(context.Background(), nil, single, "kb")
			if err != nil {
				t.Fatal(err)
			}
			om := &libraries.Omissions{}
			ctx, cmds := gufitrace.Start(context.Background(), "test")
			hits := e.SearchScope(ctx, libs, "f00007", 10, ScopeOpts{Semantic: true, Omitted: om, DeadlineMs: -1})
			for _, c := range cmds() {
				if strings.Contains(c.Command, " -E ") {
					exit := "none"
					if c.Exit != nil {
						exit = fmt.Sprint(*c.Exit)
					}
					t.Logf("the walk, %d characters as the trace quotes it: exit %s %s", len(c.Command), exit, c.Failed)
				}
			}
			for _, o := range om.Items() {
				t.Errorf("left out: %s: %s", o.Label, o.Reason)
			}
			found := false
			for _, h := range hits {
				found = found || strings.HasSuffix(h.Path, "f00007.txt")
			}
			if !found {
				t.Errorf("f00007.txt not found by name: %d hits", len(hits))
			}
		})
	}
}
