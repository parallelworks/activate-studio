package embed

import (
	"slices"
	"strings"
	"testing"
)

// The offline model embeds only its window from a passage's start, so the
// passages must step by that window less the overlap for the heads to tile
// the text. A step longer than the window leaves a band no passage's vector
// covers: two texts that differ only there get the same vectors and the
// same ChunkHash, and the differing text cannot be found.
//
// This test uses only Chunk and ChunkHash, so a copy of it with the older
// two-argument ChunkHash fails on the code before the fix.
func TestTextBetweenTheHeadAndTheNextWindowIsEmbedded(t *testing.T) {
	// The band the old cut left unread: [embedCap, chunkChars-chunkOverlap).
	gap := chunkChars - chunkOverlap - embedCap
	base := strings.Repeat("the quiet text. ", 400) // prose, several windows long
	if len(base) < chunkChars+400 {
		t.Fatalf("base is %d characters, want more than a window", len(base))
	}
	heads := func(s string) []string {
		var out []string
		for _, c := range Chunk(s, 12) {
			out = append(out, ChunkHash("m", OfflineWindow(), c))
		}
		slices.Sort(out)
		return out
	}
	for start := embedCap; start+gap <= len(base); start += chunkChars - chunkOverlap {
		a, b := []byte(base), []byte(base)
		for i := start; i < start+gap; i++ {
			a[i], b[i] = 'x', 'y'
		}
		if slices.Equal(heads(string(a)), heads(string(b))) {
			t.Fatalf("texts differing only at %d..%d get the same vectors and ChunkHash", start, start+gap)
		}
	}
}
