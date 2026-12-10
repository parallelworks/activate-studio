package index

import (
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/embedendpoint"
)

func TestEmbedModelSetting(t *testing.T) {
	t.Setenv("STUDIO_EMBED_MODELS", "BAAI/bge-small-en-v1.5, x")
	s := NewSettingsStore(t.TempDir())
	if got := s.Get("kb").EmbedModel; got != "" {
		t.Fatalf("default embedModel = %q, want the offline MiniLM", got)
	}
	if _, err := s.Save("kb", map[string]any{"embedModel": "BAAI/bge-small-en-v1.5"}); err != nil {
		t.Fatal(err)
	}
	if got := s.Get("kb").EmbedModel; got != "BAAI/bge-small-en-v1.5" {
		t.Errorf("embedModel = %q", got)
	}
	// A model the deployment's search does not embed queries with would be
	// written and never matched, so it is refused.
	if _, err := s.Save("kb", map[string]any{"embedModel": "BAAI/bge-base-en-v1.5"}); err == nil {
		t.Error("a model not in STUDIO_EMBED_MODELS was saved")
	}
	// Naming the offline model explicitly clears the setting, whatever the
	// deployment lists.
	if _, err := s.Save("kb", map[string]any{"embedModel": "minilm"}); err != nil {
		t.Fatal(err)
	}
	if got := s.Get("kb").EmbedModel; got != "" {
		t.Errorf("embedModel = %q after minilm, want empty", got)
	}
	if _, err := s.Save("kb", map[string]any{"embedModel": "x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save("kb", map[string]any{"embedModel": nil}); err != nil {
		t.Fatal(err)
	}
	if got := s.Get("kb").EmbedModel; got != "" {
		t.Errorf("embedModel = %q after null, want empty", got)
	}
}

// With no endpoint model configured, the offline MiniLM is the only
// choice: any endpoint name is refused.
func TestEmbedModelNeedsADeploymentModel(t *testing.T) {
	t.Setenv("STUDIO_EMBED_MODELS", "")
	s := NewSettingsStore(t.TempDir())
	if _, err := s.Save("kb", map[string]any{"embedModel": "BAAI/bge-small-en-v1.5"}); err == nil {
		t.Error("an endpoint model was saved with none configured")
	}
	if _, err := s.Save("kb", map[string]any{"embedModel": "minilm"}); err != nil {
		t.Errorf("the offline model was refused: %v", err)
	}
}

func TestCheckEmbedModel(t *testing.T) {
	got, err := CheckEmbedModel("  all-mpnet-base-v2  ")
	if err != nil || got != "all-mpnet-base-v2" {
		t.Errorf("CheckEmbedModel = %q, %v", got, err)
	}
	for _, bad := range []string{"a\nb", "a\tb", string(make([]byte, 201))} {
		if _, err := CheckEmbedModel(bad); err == nil {
			t.Errorf("CheckEmbedModel(%q) accepted it", bad[:min(len(bad), 12)])
		}
	}
	if got, err := CheckEmbedModel("MINILM"); err != nil || got != "" {
		t.Errorf("CheckEmbedModel(MINILM) = %q, %v", got, err)
	}
}

// A model the deployment no longer serves is left out of the record: the
// pass cannot write its vectors, so the index is not at it, and the record
// must not claim it or restoring the model would not re-embed.
func TestDepthRecordOfLeavesOutAnUnservedModel(t *testing.T) {
	s := Defaults()
	s.EmbedModel = "BAAI/bge-small-en-v1.5"
	t.Setenv("STUDIO_EMBED_MODELS", "BAAI/bge-small-en-v1.5")
	t.Setenv("STUDIO_EMBED_ENDPOINT", "http://127.0.0.1:8000/v1")
	if got := DepthRecordOf(s, t.TempDir()).EmbedModel; got != s.EmbedModel {
		t.Errorf("a served model: record %q, want %q", got, s.EmbedModel)
	}
	t.Setenv("STUDIO_EMBED_MODELS", "BAAI/bge-base-en-v1.5")
	if got := DepthRecordOf(s, t.TempDir()).EmbedModel; got != "" {
		t.Errorf("an unlisted model: record %q, want none", got)
	}
	t.Setenv("STUDIO_EMBED_MODELS", "BAAI/bge-small-en-v1.5")
	t.Setenv("STUDIO_EMBED_ENDPOINT", "")
	if got := DepthRecordOf(s, t.TempDir()).EmbedModel; got != "" {
		t.Errorf("no endpoint: record %q, want none", got)
	}
}

// The same model name at another endpoint is another vector space: the
// record carries the base URL, so changing it re-embeds.
func TestDepthRecordKeepsTheEndpoint(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("STUDIO_EMBED_MODELS", "m")
	t.Setenv("STUDIO_EMBED_ENDPOINT", "https://one.example/v1")
	s := Defaults()
	s.Depth = DepthMeaningDocuments
	s.EmbedModel = "m"
	was := DepthRecordOf(s, dir)
	if was.EmbedModel != "m" || was.EmbedEndpoint != "https://one.example/v1" {
		t.Fatalf("record %+v, want the model and its endpoint", was)
	}
	if ch := DepthChangeOf(was, DepthRecordOf(s, dir)); ch != nil {
		t.Errorf("the same endpoint and model changed the record: %+v", ch)
	}
	// The record read back keeps the endpoint, so the same settings are not
	// taken for a new endpoint at every sync.
	file := filepath.Join(dir, "depth.json")
	if err := WriteDepthRecord(file, was); err != nil {
		t.Fatal(err)
	}
	got := ReadDepthRecord(file)
	if got == nil || got.EmbedEndpoint != was.EmbedEndpoint {
		t.Fatalf("read back %+v, want the endpoint %q", got, was.EmbedEndpoint)
	}
	if ch := DepthChangeOf(*got, was); ch != nil {
		t.Errorf("the record read back differs from what was written: %+v", ch)
	}
	t.Setenv("STUDIO_EMBED_ENDPOINT", "https://two.example/v1")
	now := DepthRecordOf(s, dir)
	ch := DepthChangeOf(was, now)
	if ch == nil || !ch.Meaning {
		t.Errorf("another endpoint with the same model did not re-embed: %+v", ch)
	}
}

// An endpoint set up in Settings wins over the deployment's variables: its
// models are the ones a library may choose, and its key and base URL are
// what the search and the pass use.
func TestStoredEmbedEndpointWinsOverEnvironment(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("STUDIO_EMBED_ENDPOINT", "http://127.0.0.1:9/v1")
	t.Setenv("STUDIO_EMBED_API_KEY", "env-key")
	t.Setenv("STUDIO_EMBED_MODELS", "env-model")
	es := embedendpoint.Of(dir)
	if _, err := es.Save("https://openrouter.ai/api/v1", "sk-test-1234", []string{"baai/bge-base-en-v1.5"}, 0); err != nil {
		t.Fatal(err)
	}
	s := NewSettingsStore(dir)
	if _, err := s.Save("kb", map[string]any{"embedModel": "env-model"}); err == nil {
		t.Error("the environment's model was accepted while a stored endpoint is set")
	}
	if _, err := s.Save("kb", map[string]any{"embedModel": "baai/bge-base-en-v1.5"}); err != nil {
		t.Errorf("the stored endpoint's model was refused: %v", err)
	}
	if got := DepthRecordOf(s.Get("kb"), dir).EmbedModel; got != "baai/bge-base-en-v1.5" {
		t.Errorf("record model %q, want the stored endpoint's", got)
	}
	if got := es.Summary(); got.Last4 != "1234" || !got.HasKey || got.Source != embedendpoint.SourceStored {
		t.Errorf("summary %+v", got)
	}
	// Removing the endpoint puts the environment back in force and clears
	// the library's model, which it can no longer serve.
	if err := es.Clear(); err != nil {
		t.Fatal(err)
	}
	if n := s.ReconcileEmbedModels(es.Models()); n != 1 {
		t.Errorf("cleared %d libraries, want 1", n)
	}
	if got := s.Get("kb").EmbedModel; got != "" {
		t.Errorf("embedModel %q after the endpoint was removed, want the offline model", got)
	}
	if got := es.Resolve().Source; got != embedendpoint.SourceEnv {
		t.Errorf("source %q, want env", got)
	}
}
