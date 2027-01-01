package extdb

import "testing"

// vecChunkSize must be the rule embed.vec0ChunkSize applies to gvec: at
// least 8 rows, at most 1024, a multiple of 8. No GUFI needed.
func TestVecChunkSize(t *testing.T) {
	for _, c := range []struct{ n, want int }{
		{0, 8}, {1, 8}, {7, 8}, {8, 8}, {9, 16}, {1023, 1024}, {1024, 1024}, {1025, 1024}, {4096, 1024},
	} {
		if got := vecChunkSize(c.n); got != c.want {
			t.Errorf("vecChunkSize(%d) = %d, want %d", c.n, got, c.want)
		}
	}
}
