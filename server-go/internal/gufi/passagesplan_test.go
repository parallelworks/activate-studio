package gufi

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updatePassagesOff = flag.Bool("update-passages-off", false, "write testdata/passages-off.golden.json")

// passagesOffCases are walks of every kind the Studio sends, here and to
// another computer: words and names, meaning, guarded, external
// databases, per-model vectors, a refined search and a listed walk's
// files. Each limit is JSON, so "passages" can be added to it.
var passagesOffCases = []struct {
	q, lim string
	vecs   []QueryVector
	refine *RefineSpec
}{
	{"budget", `{"names": 10, "paths": 10, "words": 60, "wordsPerDir": 20, "vectors": 0, "vectorsPerDir": 3, "studioText": true}`, nil, nil},
	{"heron colony", `{"names": 10, "paths": 10, "words": 60, "wordsPerDir": 20, "vectors": 10, "vectorsPerDir": 3, "studioText": true, "studioVectors": true}`, []QueryVector{{Pattern: "minilm-l6-mean-int8%", Hex: strings.Repeat("00", 1536)}}, nil},
	{"heron colony", `{"names": 10, "paths": 10, "words": 60, "wordsPerDir": 20, "vectors": 10, "vectorsPerDir": 3, "studioText": true, "studioVectors": true, "guard": true, "directEntries": true}`, []QueryVector{{Pattern: "minilm-l6-mean-int8%", Hex: strings.Repeat("00", 1536)}}, nil},
	{"heron colony", `{"names": 10, "paths": 10, "words": 60, "wordsPerDir": 20, "vectors": 10, "vectorsPerDir": 3, "studioText": true, "studioVectors": true, "external": "^ext_.*\\.db$"}`, []QueryVector{{Pattern: "minilm-l6-mean-int8%", Hex: strings.Repeat("00", 1536)}, {Pattern: "endpoint-model", Hex: strings.Repeat("01", 64), K: 4}}, nil},
	{"", `{"names": 10, "paths": 10, "words": 30, "wordsPerDir": 10, "vectors": 10, "vectorsPerDir": 3, "studioText": true, "studioVectors": true}`, []QueryVector{{Pattern: "minilm-l6-mean-int8%", Hex: strings.Repeat("00", 1536)}}, &RefineSpec{Name: "*.md", Text: "heron", Match: "all"}},
}

// Search with no passages asked for, or one, sends the statements it sent
// before passages were offered, here and to another computer alike:
// testdata/passages-off.golden.json is what the walk sent then.
func TestAWalkWithoutPassagesIsAsBefore(t *testing.T) {
	plan := func(extra string) [][]string {
		var out [][]string
		for _, c := range passagesOffCases {
			var lim WalkLimits
			if err := json.Unmarshal([]byte(strings.TrimSuffix(c.lim, "}")+extra+"}"), &lim); err != nil {
				t.Fatal(err)
			}
			out = append(out, OnePassStages(c.q, lim, []string{"/ix/kb"}, c.vecs, c.refine))
		}
		return out
	}
	golden := filepath.Join("testdata", "passages-off.golden.json")
	off := plan("")
	if *updatePassagesOff {
		b, _ := json.MarshalIndent(off, "", " ")
		if err := os.WriteFile(golden, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	var want [][]string
	b, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string][][]string{"left out": off, "0": plan(`, "passages": 0`), "1": plan(`, "passages": 1`)} {
		g, _ := json.Marshal(got)
		w, _ := json.Marshal(want)
		if string(g) != string(w) {
			t.Errorf("passages %s: the statements differ from before", name)
		}
	}
	// And five asks for more: the places with the words searched where
	// there is no meaning, and its chunks too where there is.
	five := plan(`, "passages": 5`)
	if j, _ := json.Marshal(five[0]); !strings.Contains(string(j), "SELECT 'q'") || !strings.Contains(string(j), "FROM "+stretchView) || strings.Contains(string(j), "gvec") {
		t.Errorf("passages 5 with no meaning sends no places with the words, or reads meaning")
	}
	if j, _ := json.Marshal(five[1]); !strings.Contains(string(j), "SELECT 'q'") || !strings.Contains(string(j), "FROM "+factsView) {
		t.Errorf("passages 5 with meaning sends no passages")
	}
}
