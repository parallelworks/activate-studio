package gufi

import (
	"strings"
	"testing"
)

func TestWalkRowsKeepModelKinds(t *testing.T) {
	for kind, want := range map[string]bool{"vector": true, "v1": true, "v2": true, "": false, "n": false, "v": false, "vx": false} {
		if got := IsVectorKind(kind); got != want {
			t.Errorf("IsVectorKind(%q) = %v, want %v", kind, got, want)
		}
	}
	row := func(kind, r, p string) string {
		return strings.Join([]string{kind, r, "/ix/kb/" + p, "f.md", "10", "20", "a passage"}, Delim) + "\n"
	}
	rows := WalkRows(row("v", "0.3", "a")+row("v1", "0.4", "a")+row("v2", "0.2", "b"), []string{"/ix/kb"}, []string{"kb"})
	if len(rows) != 3 || rows[1].Kind != "v1" || rows[2].Kind != "v2" {
		t.Fatalf("rows %+v", rows)
	}
	if rows[1].Snippet != "a passage" {
		t.Errorf("a model vector's snippet is a passage: %+v", rows[1])
	}
	if rows := WalkRows(row("v9x", "0.3", "a"), []string{"/ix/kb"}, []string{"kb"}); len(rows) != 0 {
		t.Errorf("an unknown kind is not a row: %+v", rows)
	}
}

func TestFuseRowsModelKinds(t *testing.T) {
	// Each model's list: a is MiniLM's first, b is bge's first and MiniLM's
	// second. Distances from the two models are never compared: b gathers a
	// rank from each and so outranks a, though a's distance is smaller.
	rows := []WalkRow{
		{Kind: KindVector, R: 0.10, Path: "a", Name: "a"},
		{Kind: KindVector, R: 0.20, Path: "b", Name: "b"},
		{Kind: "v1", R: 0.11, Path: "b", Name: "b"},
		{Kind: "v1", R: 0.12, Path: "c", Name: "c"},
	}
	hits := FuseRows(rows, map[string]int{"vector": 10}, 10)
	if len(hits) != 3 || hits[0].Path != "b" || hits[1].Path != "a" || hits[2].Path != "c" {
		t.Fatalf("hits %+v", hits)
	}
	for _, h := range hits {
		if h.Mode != KindVector {
			t.Errorf("%s mode = %q, want %q", h.Path, h.Mode, KindVector)
		}
	}
	if got := hits[0].Kinds; len(got) != 1 || got[0] != KindVector {
		t.Errorf("kinds = %v, want one %q", got, KindVector)
	}
}
