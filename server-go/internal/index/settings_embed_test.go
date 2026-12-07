package index

import "testing"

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
	if got := DepthRecordOf(s).EmbedModel; got != s.EmbedModel {
		t.Errorf("a served model: record %q, want %q", got, s.EmbedModel)
	}
	t.Setenv("STUDIO_EMBED_MODELS", "BAAI/bge-base-en-v1.5")
	if got := DepthRecordOf(s).EmbedModel; got != "" {
		t.Errorf("an unlisted model: record %q, want none", got)
	}
	t.Setenv("STUDIO_EMBED_MODELS", "BAAI/bge-small-en-v1.5")
	t.Setenv("STUDIO_EMBED_ENDPOINT", "")
	if got := DepthRecordOf(s).EmbedModel; got != "" {
		t.Errorf("no endpoint: record %q, want none", got)
	}
}
