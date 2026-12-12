package embedendpoint

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveResolveAndSeal(t *testing.T) {
	dir := t.TempDir()
	s := Of(dir)
	if got := s.Resolve().Source; got != SourceNone {
		t.Fatalf("fresh source %q", got)
	}
	if _, err := s.Save("https://openrouter.ai/api/v1/", "sk-secret-9876", []string{"baai/bge-base-en-v1.5", "baai/bge-base-en-v1.5", " "}, 0); err != nil {
		t.Fatal(err)
	}
	c := s.Resolve()
	if c.BaseURL != "https://openrouter.ai/api/v1" || c.Key != "sk-secret-9876" || c.Source != SourceStored {
		t.Fatalf("resolve %+v", c)
	}
	if len(c.Models) != 1 || c.Models[0] != "baai/bge-base-en-v1.5" {
		t.Fatalf("models %v", c.Models)
	}
	// The key is sealed on disk, never in plain text.
	b, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "sk-secret-9876") {
		t.Error("the key was written in plain text")
	}
	if st, err := os.Stat(filepath.Join(dir, FileName)); err == nil && st.Mode().Perm()&0o077 != 0 {
		t.Errorf("file mode %v, want owner-only", st.Mode().Perm())
	}
	// An empty key with the same base URL keeps the stored one.
	if _, err := s.Save("https://openrouter.ai/api/v1", "", []string{"openai/text-embedding-3-small"}, 0); err != nil {
		t.Fatal(err)
	}
	if got := s.Resolve().Key; got != "sk-secret-9876" {
		t.Errorf("key %q after a save without one", got)
	}
	// A non-local endpoint needs a key; a local one does not.
	if _, err := s.Save("https://example.org/v1", "", []string{"m"}, 0); err == nil {
		t.Error("a remote endpoint with no key was saved")
	}
	if _, err := s.Save("http://127.0.0.1:8000/v1", "", []string{"m"}, 0); err != nil {
		t.Errorf("a local endpoint with no key was refused: %v", err)
	}
}

func TestSummaryNeverCarriesTheKey(t *testing.T) {
	s := Of(t.TempDir())
	if _, err := s.Save("https://example.org/v1", "sk-abcdef1234", []string{"m"}, 0); err != nil {
		t.Fatal(err)
	}
	got := s.Summary()
	if got.Last4 != "1234" || !got.HasKey {
		t.Fatalf("summary %+v", got)
	}
	if strings.Contains(got.BaseURL, "sk-") {
		t.Error("summary carries the key")
	}
}

func TestShortKeyIsNotShown(t *testing.T) {
	s := Of(t.TempDir())
	if _, err := s.Save("http://127.0.0.1:8000/v1", "abc", []string{"m"}, 0); err != nil {
		t.Fatal(err)
	}
	if got := s.Summary().Last4; got != "" {
		t.Errorf("last4 %q for a three-character key, want none", got)
	}
}

func TestTestRefusesANonHTTPURL(t *testing.T) {
	s := Of(t.TempDir())
	if _, _, _, err := s.Test(context.Background(), "file:///etc/passwd", "", "m"); err == nil {
		t.Error("a non-http URL was tested")
	}
}

func TestStoredWinsOverEnvironment(t *testing.T) {
	t.Setenv("STUDIO_EMBED_ENDPOINT", "http://env.example/v1")
	t.Setenv("STUDIO_EMBED_API_KEY", "env-key")
	t.Setenv("STUDIO_EMBED_MODELS", "env-model")
	dir := t.TempDir()
	s := Of(dir)
	if c := s.Resolve(); c.Source != SourceEnv || c.Models[0] != "env-model" {
		t.Fatalf("env resolve %+v", c)
	}
	if _, err := s.Save("https://stored.example/v1", "stored-key", []string{"stored-model"}, 0); err != nil {
		t.Fatal(err)
	}
	if c := s.Resolve(); c.Source != SourceStored || c.Models[0] != "stored-model" {
		t.Fatalf("stored resolve %+v", c)
	}
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	if c := s.Resolve(); c.Source != SourceEnv {
		t.Fatalf("after clear %+v", c)
	}
}

// With the preview off, a saved endpoint is kept but answers as none, so
// every embedding and search uses the Studio's own model; on again, it is
// back as it was.
func TestPreviewOffHidesASavedEndpoint(t *testing.T) {
	s := Of(t.TempDir())
	if _, err := s.Save("https://openrouter.ai/api/v1", "sk-secret-9876", []string{"baai/bge-base-en-v1.5"}, 600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Enabled = func() bool { return true } })
	Enabled = func() bool { return false }
	if c := s.Resolve(); c.Source != SourceNone || c.BaseURL != "" || c.Key != "" || len(c.Models) != 0 {
		t.Fatalf("off: resolve %+v", c)
	}
	if sum := s.Summary(); sum.Preview || sum.Source != SourceNone || sum.BaseURL != "" || len(sum.Models) != 0 {
		t.Fatalf("off: summary %+v", sum)
	}
	if s.Listed("baai/bge-base-en-v1.5") {
		t.Fatal("off: the model is still listed")
	}
	Enabled = func() bool { return true }
	if c := s.Resolve(); c.Source != SourceStored || c.MaxChars != 600 || len(c.Models) != 1 {
		t.Fatalf("on again: resolve %+v", c)
	}
	if !s.Summary().Preview {
		t.Fatal("on again: summary says the preview is off")
	}
}
