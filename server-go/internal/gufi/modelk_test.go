package gufi

import (
	"strings"
	"testing"
)

func TestOnePassStagesPerModelK(t *testing.T) {
	ext := `\.db$`
	lim := WalkLimits{
		Names: 5, Paths: 5, Words: 5, WordsPerDir: 5,
		Vectors: 10, VectorsPerDir: 10, StudioText: true, StudioVectors: true, External: &ext,
	}
	vecs := []QueryVector{
		{Pattern: "minilm-l6-mean-int8", Hex: "00000000"},
		{Pattern: "BAAI/bge-small-en-v1.5", Hex: strings.Repeat("ab", 8), K: 4},
	}
	stages := OnePassStages("hello world", lim, []string{"/ix/kb"}, vecs, nil)
	all := strings.Join(stages, " ")

	// The shared vector (K=0) keeps one combined statement, restricted to
	// its own patterns so the per-model vector is not counted twice.
	if !strings.Contains(all, "(c.vector_model_name LIKE 'minilm-l6-mean-int8') AND ") {
		t.Errorf("combined vector statement not restricted:\n%s", all)
	}
	// The per-model vector is its own rank, kind v1, with its own K.
	if !strings.Contains(all, "'v1'") {
		t.Errorf("no v1 kind:\n%s", all)
	}
	if !strings.Contains(all, "vector_model_name = 'BAAI/bge-small-en-v1.5'") {
		t.Errorf("no exact per-model vector statement:\n%s", all)
	}
	if !strings.Contains(all, "LIMIT 4;") {
		t.Errorf("per-model K 4 not used as a LIMIT:\n%s", all)
	}
	// The final fusion caps v1 at 4 and keeps each model's kind, so the
	// rows' ranks fuse in FuseRows.
	if !strings.Contains(all, "WHEN 'v1' THEN 4") {
		t.Errorf("v1 cap missing:\n%s", all)
	}
	if strings.Contains(all, "CASE WHEN k LIKE") {
		t.Errorf("the final select must keep per-model kinds:\n%s", all)
	}
	// The qv table holds only the shared vector: a model's own name never
	// becomes a LIKE pattern (the gvec query vector comes from qv too).
	if got := readQueryVectorRows(t, stages[1]); len(got) != 1 || got[0] != [2]string{vecs[0].Pattern, vecs[0].Hex} {
		t.Errorf("qv = %v, want only the shared vector", got)
	}
	// The shared 'v' cap is still there.
	if !strings.Contains(all, "WHEN 'v' THEN 10") {
		t.Errorf("shared vector cap missing:\n%s", all)
	}
}

func TestSplitVectors(t *testing.T) {
	combined, per := splitVectors([]QueryVector{
		{Pattern: "a"},
		{Pattern: "b", K: 3},
		{Pattern: "c", K: 7},
	})
	if len(combined) != 1 || combined[0].Pattern != "a" {
		t.Errorf("combined = %+v", combined)
	}
	if len(per) != 2 || per[0].kind != "v1" || per[0].k != 3 || per[1].kind != "v2" || per[1].k != 7 {
		t.Errorf("per = %+v", per)
	}
}
