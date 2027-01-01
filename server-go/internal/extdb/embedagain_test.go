package extdb

import (
	"context"
	"encoding/binary"
	"math"
	"path/filepath"
	"testing"
)

// EmbedArtifact with no passage left to embed reports the vectors the
// artifact holds of its model, as it does after embedding them: a write
// that embeds nothing new still moves them into the shards.
func TestEmbedArtifactWithNothingLeftCountsItsVectors(t *testing.T) {
	art := artifactWith(t, map[Key]string{
		{Inode: 101, Mtime: 10, ExtraInfo: "fs1"}: "campaign storage sits between the parallel file system and tape",
		{Inode: 102, Mtime: 20, ExtraInfo: "fs1"}: "a recipe for bread with flour water salt and yeast",
	})
	unit := func(ts []string) ([][]byte, error) {
		out := make([][]byte, len(ts))
		for i := range out {
			out[i] = make([]byte, 384*4)
			binary.LittleEndian.PutUint32(out[i], math.Float32bits(1))
		}
		return out, nil
	}
	if st, err := EmbedArtifactWith(context.Background(), art, DefaultModelName, 384, 0, unit); err != nil || st.Chunks != 2 {
		t.Fatalf("%+v %v", st, err)
	}
	// Nothing is left, so neither gufi_sqlite3 nor the model is run.
	missing := filepath.Join(t.TempDir(), "missing")
	e := Embedder{GufiSqlite3: filepath.Join(missing, "gufi_sqlite3"), Model: filepath.Join(missing, "model.gguf"), ModelName: DefaultModelName, Dims: 384}
	st, err := e.EmbedArtifact(context.Background(), art)
	if err != nil || st.Chunks != 2 {
		t.Fatalf("nothing left to embed: %+v %v, want the 2 vectors it holds", st, err)
	}
}
