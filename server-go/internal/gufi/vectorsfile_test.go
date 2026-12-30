package gufi

import (
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// A walk's query vectors can be read from a file: -I attaches it and
// copies its tables instead of writing each vector, every other argument
// stays as it was, and the rows are what -I wrote. With MiniLM and an
// endpoint model of up to 3,072 dimensions, both kinds and five passages,
// the walk then fits Windows' command line and each argument the 8 KB a
// GUFI built under Cygwin takes. A walk without a vector has none to move.
func TestAWalksVectorsCanBeReadFromAFile(t *testing.T) {
	hexOf := func(n, seed int) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "%02x", (i*7+seed)%251)
		}
		return b.String()
	}
	mini := hexOf(384*4, 3)
	ext := `\.db$`
	root := `C:\Users\someone\Documents\Studio\index\field-notes`
	prog := `C:\Users\someone\AppData\Local\Programs\Studio\gufi\gufi_query.exe`
	place := `C:/Users/someone/AppData/Local/Temp/studio-walk-0a1b2c3d4e5f/q-123.db`
	lim := WalkLimits{Names: 10, Paths: 10, Words: 45, WordsPerDir: 15, Vectors: 10, VectorsPerDir: 3,
		StudioText: true, StudioVectors: true, External: &ext, Guard: true, CommonOnly: true, Passages: 5, PassageFiles: 20}
	for _, dims := range []int{0, 1536, 3072} {
		vecs := []QueryVector{{Pattern: "minilm-l6-mean-int8", Hex: mini}, {Pattern: "minilm-l6-mean-int8-t%", Hex: mini}, {Pattern: "%all-MiniLM-L6-v2", Hex: mini}}
		endpoint := ""
		if dims > 0 {
			endpoint = hexOf(dims*4, 5)
			vecs = append(vecs, QueryVector{Pattern: "text-embedding-made-up", Hex: endpoint, K: 10})
		}
		args := OnePassStages("lynx survey tracks", lim, []string{root}, vecs, nil)
		out, qv, qm, ok := VectorsFromFile(args, place)
		if !ok {
			t.Fatalf("%d dimensions: no vector moved", dims)
		}
		var pats []string
		for _, r := range qv {
			pats = append(pats, r.Key)
			if hex.EncodeToString(r.Vec) != mini {
				t.Errorf("%d dimensions: qv %s holds another vector", dims, r.Key)
			}
		}
		if slices.Sort(pats); strings.Join(pats, " ") != "%all-MiniLM-L6-v2 minilm-l6-mean-int8 minilm-l6-mean-int8-t%" {
			t.Errorf("%d dimensions: qv %v", dims, pats)
		}
		if dims == 0 && len(qm) != 0 || dims > 0 && (len(qm) != 1 || qm[0].Key != "v1" || hex.EncodeToString(qm[0].Vec) != endpoint) {
			t.Errorf("%d dimensions: qm %+v", dims, qm)
		}
		if len(out) != len(args) {
			t.Fatalf("%d dimensions: %d arguments, were %d", dims, len(out), len(args))
		}
		longest := 0
		for i := range out {
			longest = max(longest, len(out[i]))
			if i > 0 && args[i-1] == "-I" {
				if strings.Contains(out[i], "X'") || !strings.Contains(out[i], "ATTACH '"+place+"' AS "+VectorsDB+"; INSERT INTO qv SELECT pat, qe FROM "+VectorsDB+".qv;") ||
					strings.Contains(out[i], "studio_v.qm") != (dims > 0) || !strings.Contains(out[i], "CREATE TABLE qv (pat TEXT, qe BLOB);") {
					t.Errorf("%d dimensions: -I %.600s", dims, out[i])
				}
			} else if out[i] != args[i] {
				t.Errorf("%d dimensions: argument %d changed", dims, i)
			}
		}
		l := windowsLine(prog, append([]string{"-n", "16"}, append(out, root)...))
		t.Logf("%d dimensions: %d characters, the longest argument %d, with the vectors in a file", dims, len(l), longest)
		if len(l) > windowsMax || longest > 8000 {
			t.Errorf("%d dimensions: %d characters, an argument of %d", dims, len(l), longest)
		}
	}
	plain := OnePassStages("lynx survey tracks", WalkLimits{Names: 10, Paths: 10, Words: 45, WordsPerDir: 15, StudioText: true}, []string{root}, nil, nil)
	if out, qv, qm, ok := VectorsFromFile(plain, place); ok || !slices.Equal(out, plain) || qv != nil || qm != nil {
		t.Errorf("a walk without a vector: %v %v %v", ok, qv, qm)
	}
}
