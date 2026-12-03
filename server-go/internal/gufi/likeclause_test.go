package gufi

import (
	"database/sql"
	"slices"
	"testing"

	_ "modernc.org/sqlite"
)

// A term of three characters or fewer must start a word, including after an
// underscore, which LIKE would otherwise read as any one character.
func TestShortTermStartsAWord(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), "CREATE TABLE f (name TEXT, p TEXT)"); err != nil {
		t.Fatal(err)
	}
	rows := [][2]string{
		{"routine.md", "docs/routine"}, {"cotinga.png", "birds/cotinga"},
		{"TIN.pdf", "tax/TIN"}, {"my_tin.txt", "a/my_tin"}, {"a tin.doc", "b/a tin"},
		{"x-tin", "c/x-tin"}, {"(tin)", "d/(tin)"}, {"b.tin", "e/b.tin"},
		{"plain", "tin/plain"},
	}
	for _, r := range rows {
		if _, err := db.ExecContext(t.Context(), "INSERT INTO f VALUES (?, ?)", r[0], r[1]); err != nil {
			t.Fatal(err)
		}
	}
	match := func(where string) []string {
		t.Helper()
		rs, err := db.QueryContext(t.Context(), "SELECT name FROM f WHERE "+where+" ORDER BY name")
		if err != nil {
			t.Fatalf("%s: %v", where, err)
		}
		defer rs.Close()
		var got []string
		for rs.Next() {
			var n string
			if err := rs.Scan(&n); err != nil {
				t.Fatal(err)
			}
			got = append(got, n)
		}
		return got
	}
	if got, want := match(NameClause("tin")), []string{"(tin)", "TIN.pdf", "a tin.doc", "b.tin", "my_tin.txt", "x-tin"}; !slices.Equal(got, want) {
		t.Errorf("names: got %q, want %q", got, want)
	}
	if got, want := match(likeClause("p", "tin")), []string{"(tin)", "TIN.pdf", "a tin.doc", "b.tin", "my_tin.txt", "plain", "x-tin"}; !slices.Equal(got, want) {
		t.Errorf("paths: got %q, want %q", got, want)
	}
}
