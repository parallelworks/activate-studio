package gufi

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

// unlimitedWalks are walks with no label to keep to: by names, by names
// and words, and by meaning too, in the forms a library's tables take.
func unlimitedWalks() map[string][]string {
	ext := `^ext_(ur|gr|or|[0-9]+_[0-9]+)\.db$`
	vecs := []QueryVector{{Pattern: "minilm-l6-mean-int8", Hex: strings.Repeat("0a", 1536)}, {Pattern: "text-embedding-made-up", Hex: strings.Repeat("01", 64), K: 10}}
	base := WalkLimits{Names: 5, Paths: 5, Words: 45, WordsPerDir: 15, DirectEntries: true}
	words := base
	words.StudioText = true
	meaning := words
	meaning.Vectors, meaning.VectorsPerDir, meaning.StudioVectors = 10, 10, true
	mixed := meaning
	mixed.External, mixed.Guard, mixed.Passages, mixed.PassageFiles, mixed.DirectEntries = &ext, true, 5, 20, false
	out := map[string][]string{}
	for _, q := range []string{"kiln", "kiln drum", "kiln -drum"} {
		out["names, "+q] = OnePassStages(q, base, []string{"/r"}, nil, nil)
		out["names and text, "+q] = OnePassStages(q, words, []string{"/r"}, nil, nil)
		out["meaning, "+q] = OnePassStages(q, meaning, []string{"/r"}, vecs, nil)
		out["passages in shards, "+q] = OnePassStages(q, mixed, []string{"/r"}, vecs, nil)
	}
	out["refined"] = OnePassStages("", meaning, []string{"/r"}, vecs, &RefineSpec{Name: "*.md", Text: "kiln", Match: "all"})
	return out
}

// A search with no label sends gufi_query byte for byte what it sent
// before a walk could be limited to labels. The sums are of v1.240's
// statements; a change of the walk made on purpose changes them.
func TestAWalkWithNoLabelIsAsBefore(t *testing.T) {
	want := map[string]string{
		"meaning, kiln":                  "8bf6e7ab9529bc3c",
		"meaning, kiln -drum":            "27f8e0ab5ea205a2",
		"meaning, kiln drum":             "28a9b56f066f70cf",
		"names and text, kiln":           "d472cd4bf522f1f0",
		"names and text, kiln drum":      "432ac5ca3894f086",
		"names and text, kiln -drum":     "d1d704151ec20be0",
		"names, kiln -drum":              "60c2012caac676b9",
		"names, kiln drum":               "63cca9b2b78bd473",
		"names, kiln":                    "ec71812c93cb54e0",
		"passages in shards, kiln":       "a7f2dc23a314af03",
		"passages in shards, kiln -drum": "48da4a8855187c5d",
		"passages in shards, kiln drum":  "31fe76deeacf364f",
		"refined":                        "6731c710b6a7717e",
	}
	for name, s := range unlimitedWalks() {
		h := sha256.Sum256([]byte(strings.Join(s, "\x00")))
		if got := hex.EncodeToString(h[:8]); got != want[name] {
			t.Errorf("%q: %q, // was %s", name, got, want[name])
		}
	}
}
