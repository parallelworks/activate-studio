package extdb

import (
	"os"
	"testing"
)

// The tests are of the tiling cut (the embedding endpoint preview);
// legacycut_test.go turns it off where it tests the cut before.
func TestMain(m *testing.M) {
	os.Setenv("STUDIO_EMBED_TILE", "1")
	os.Exit(m.Run())
}
