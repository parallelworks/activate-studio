package kb

import (
	"os"
	"path/filepath"
	"testing"
)

// A preview of an extract entry shows its text, never the stamp line the
// cache records for its source.
func TestAPreviewSkipsTheStampLine(t *testing.T) {
	cache := t.TempDir()
	put := func(rel, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(cache, rel+".txt"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stamp := StampPrefix + "12 34 56 9f" + StampEnd
	put("plain", stamp+"\nThe paper's text.\n")
	content, truncated, format, ok := CachedText("plain", cache)
	if !ok || content != "The paper's text.\n" || truncated || format != "text" {
		t.Fatalf("plain entry: %q, %v, %q, %v", content, truncated, format, ok)
	}
	put("paper", ProvenancePrefix+"by downmark 0.9 "+stamp+"\nThe paper's text.\n")
	content, truncated, format, ok = CachedText("paper", cache)
	if !ok || content != "The paper's text.\n" || truncated || format != "markdown" {
		t.Fatalf("downmark entry: %q, %v, %q, %v", content, truncated, format, ok)
	}
	// A stamp line with nothing after it holds no text.
	put("empty", stamp+"\n")
	if content, _, _, ok := CachedText("empty", cache); ok {
		t.Fatalf("a stamp-only entry read as %q", content)
	}
}
