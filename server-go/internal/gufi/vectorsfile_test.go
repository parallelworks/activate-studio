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
	ext := `^ext_(ur|gr|or|[0-9]+_[0-9]+)\.db$`
	root := `C:\Users\someone\Documents\Studio\index\field-notes`
	prog := `C:\Users\someone\AppData\Local\Programs\Studio\gufi\gufi_query.exe`
	place := `C:/Users/someone/AppData/Local/Temp/studio-walk-0a1b2c3d4e5f/q-123.db`
	// An argument as Windows passes it (escapeWindowsArg): longer by a
	// backslash for every double quote.
	argLen := func(s string) int { return len(windowsLine("x", []string{s})) - 2 }
	queries := []string{"lynx", "lynx survey tracks",
		"alpha bravo charlie delta echo foxtrot golf hotel india juliet kilo lima mike november oscar papa quebec romeo sierra tango uniform victor whiskey xray yankee zulu amber basil cedar dune",
		`"blue tank" kiln -rust OR valve stem`, "kiln -rust", `kiln valve -rust -scale -"blue tank"`}
	// Limited to labels too, their paths in a second such file.
	labels := &LabelSet{Roots: []LabeledRoot{{Root: root, Paths: []string{"surveys"}}}, File: strings.Replace(place, "q-123", "q-456", 1)}
	for i := 0; i < 2*len(queries); i++ {
		q, limited := queries[i/2], i%2 == 1
		for _, common := range []bool{false, true} {
			// The limits SearchScope sets for search_kb, with five passages.
			lim := WalkLimits{Names: 5, Paths: 5, Words: 45, WordsPerDir: 15, Vectors: 10, VectorsPerDir: 10,
				StudioText: true, StudioVectors: true, External: &ext, Guard: true, CommonOnly: common, Passages: 5, PassageFiles: 20}
			if limited {
				lim.Labels = labels
			}
			for _, dims := range []int{0, 1536, 3072} {
				name := fmt.Sprintf("%.12q common %v, labels %v, %d dimensions", q, common, limited, dims)
				vecs := []QueryVector{{Pattern: "minilm-l6-mean-int8", Hex: mini}, {Pattern: "minilm-l6-mean-int8-t%", Hex: mini}, {Pattern: "%all-MiniLM-L6-v2", Hex: mini}}
				endpoint := ""
				if dims > 0 {
					endpoint = hexOf(dims*4, 5)
					vecs = append(vecs, QueryVector{Pattern: "text-embedding-made-up", Hex: endpoint, K: 10})
				}
				args := OnePassStages(q, lim, []string{root}, vecs, nil)
				out, qv, qm, ok := VectorsFromFile(args, place)
				if !ok {
					t.Fatalf("%s: no vector moved", name)
				}
				var pats []string
				for _, r := range qv {
					pats = append(pats, r.Key)
					if hex.EncodeToString(r.Vec) != mini {
						t.Errorf("%s: qv %s holds another vector", name, r.Key)
					}
				}
				if slices.Sort(pats); strings.Join(pats, " ") != "%all-MiniLM-L6-v2 minilm-l6-mean-int8 minilm-l6-mean-int8-t%" {
					t.Errorf("%s: qv %v", name, pats)
				}
				if dims == 0 && len(qm) != 0 || dims > 0 && (len(qm) != 1 || qm[0].Key != "v1" || hex.EncodeToString(qm[0].Vec) != endpoint) {
					t.Errorf("%s: qm %+v", name, qm)
				}
				if len(out) != len(args) {
					t.Fatalf("%s: %d arguments, were %d", name, len(out), len(args))
				}
				longest, init := 0, 0
				for i := range out {
					longest = max(longest, argLen(out[i]))
					if i > 0 && args[i-1] == "-I" {
						init = argLen(out[i])
						if strings.Contains(out[i], "X'") || !strings.Contains(out[i], "ATTACH '"+place+"' AS "+VectorsDB+"; INSERT INTO qv SELECT pat, qe FROM "+VectorsDB+".qv;") ||
							strings.Contains(out[i], "studio_v.qm") != (dims > 0) || !strings.Contains(out[i], "CREATE TABLE qv (pat TEXT, qe BLOB);") {
							t.Errorf("%s: -I %.600s", name, out[i])
						}
					} else if out[i] != args[i] {
						t.Errorf("%s: argument %d changed", name, i)
					}
				}
				l := windowsLine(prog, append([]string{"-n", "16"}, append(out, root)...))
				t.Logf("%s: %d characters, -I %d, the longest argument %d, with the vectors in a file", name, len(l), init, longest)
				if init > 7400 && !limited || init > 7700 || longest > 8000 {
					t.Errorf("%s: -I %d, an argument of %d", name, init, longest)
				}
				if len(l) > windowsMax {
					// The search walks again without marking the files whose
					// meaning is not known (WalkSearch).
					known := lim
					known.KnownOnly = true
					out, _, _, _ := VectorsFromFile(OnePassStages(q, known, []string{root}, vecs, nil), place)
					k := windowsLine(prog, append([]string{"-n", "16"}, append(out, root)...))
					t.Logf("%s: %d characters without the marks", name, len(k))
					if len(k) > windowsMax {
						t.Errorf("%s: %d characters, %d without the marks", name, len(l), len(k))
					}
				}
			}
		}
	}
	plain := OnePassStages("lynx survey tracks", WalkLimits{Names: 10, Paths: 10, Words: 45, WordsPerDir: 15, StudioText: true}, []string{root}, nil, nil)
	if out, qv, qm, ok := VectorsFromFile(plain, place); ok || !slices.Equal(out, plain) || qv != nil || qm != nil {
		t.Errorf("a walk without a vector: %v %v %v", ok, qv, qm)
	}
}
