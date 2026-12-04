package index

import "testing"

func TestEmbedModelSetting(t *testing.T) {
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
	// Naming the offline model explicitly clears the setting.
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
