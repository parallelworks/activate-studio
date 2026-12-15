package embed

import (
	"crypto/sha1"
	"encoding/hex"
	"strings"
	"testing"
)

// With the embedding endpoint preview off, the offline model cuts and
// hashes exactly as before passages tiled: 1,000-character passages every
// 880, each hashed by the model and its first 800 characters with no cut
// version, so an index made then needs no re-cut and no re-embed.
func TestOfflineCutWithoutThePreviewIsTheLegacyCut(t *testing.T) {
	was := Tiling
	t.Cleanup(func() { Tiling = was })
	Tiling = func() bool { return false }

	w := OfflineCut(0)
	if w != (Window{Cap: 800, Step: 880}) {
		t.Fatalf("window %+v, want 800 read every 880", w)
	}
	text := strings.Repeat("alpha beta gamma delta ", 200) // 4,600 characters
	got := ChunkStep(text, w.Step, 100)
	var want []string
	for i := 0; i < len(text); i += 880 { // main's Chunk
		want = append(want, text[i:min(i+1000, len(text))])
	}
	if len(got) != len(want) {
		t.Fatalf("%d passages, want %d", len(got), len(want))
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("passage %d differs", i)
		}
		h := sha1.Sum([]byte("m\x00" + want[i][:min(800, len(want[i]))]))
		if g := ChunkHash("m", w, got[i]); g != hex.EncodeToString(h[:]) {
			t.Fatalf("passage %d hash %s, want main's %x", i, g, h)
		}
	}
	// A hash made before is kept; a tiled one is cut again.
	if !cutMatches(ChunkHash("m", w, got[0]), w) || cutMatches(ChunkHash("m", WindowForTokens(0), got[0]), w) {
		t.Fatal("cutMatches does not tell the legacy hash from the tiled one")
	}

	Tiling = func() bool { return true }
	if w := OfflineCut(0); w != WindowForTokens(0) || w.Step != 680 {
		t.Fatalf("with the preview on the window is %+v", w)
	}
}
