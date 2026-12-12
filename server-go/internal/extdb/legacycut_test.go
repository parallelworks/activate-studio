package extdb

import (
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
)

// With the preview off, a GUFI-format chunk is embedded by its head alone,
// as before passages tiled, and a chunk embedded then counts as done.
func TestHeadWindowIsOnePassagePerChunk(t *testing.T) {
	text := make([]rune, 2000)
	for i := range text {
		text[i] = 'a' + rune(i%26)
	}
	ps := chunkPassages("a", "u", 1, string(text), headWindow(0))
	if len(ps) != 1 || len([]rune(ps[0].text)) != 800 || ps[0].text != string(text[:800]) {
		t.Fatalf("head window gave %d passages", len(ps))
	}
	if n := len(chunkPassages("a", "u", 1, string(text), embed.WindowForChars(0))); n < 3 {
		t.Fatalf("the tiling window gave %d passages", n)
	}
}
