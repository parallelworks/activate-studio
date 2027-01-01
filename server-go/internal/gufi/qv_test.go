package gufi

import (
	"database/sql"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestPatternsThatShareAVectorSendItOnce(t *testing.T) {
	h := floatsHex(384)
	other := floatsHex(2)
	vecs := []QueryVector{{Pattern: "minilm-l6-mean-int8", Hex: h}, {Pattern: "minilm-l6-mean-int8-t%", Hex: h}, {Pattern: "%all-MiniLM-L6-v2", Hex: h}, {Pattern: "other", Hex: other}}
	lim := WalkLimits{Names: 10, Paths: 10, Words: 60, WordsPerDir: 20, Vectors: 10, VectorsPerDir: 3, StudioText: true}
	stages := OnePassStages("budget", lim, []string{"/ix"}, vecs, nil)
	var init string
	for i, s := range stages {
		if s == "-I" && i+1 < len(stages) {
			init = stages[i+1]
		}
	}
	if n := strings.Count(init, h); n != 1 {
		t.Fatalf("the shared vector is sent %d times, want once", n)
	}

	rows := readQueryVectorRows(t, init)
	if len(rows) != len(vecs) {
		t.Fatalf("qv rows %q, want one per pattern", rows)
	}
	got := make(map[string]string, len(rows))
	for _, row := range rows {
		got[row[0]] = row[1]
	}
	for _, v := range vecs {
		if got[v.Pattern] != v.Hex {
			t.Errorf("pattern %q has the wrong vector", v.Pattern)
		}
	}
}

func readQueryVectorRows(t *testing.T, init string) [][2]string {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(t.Context(), init); err != nil {
		t.Fatal(err)
	}
	rows, err := db.QueryContext(t.Context(), "SELECT pat, hex(qe) FROM qv ORDER BY rowid")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got [][2]string
	for rows.Next() {
		var p, x string
		if err := rows.Scan(&p, &x); err != nil {
			t.Fatal(err)
		}
		got = append(got, [2]string{p, strings.ToLower(x)})
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return got
}
