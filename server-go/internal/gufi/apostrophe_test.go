package gufi

import (
	"database/sql"
	"slices"
	"testing"

	_ "modernc.org/sqlite"
)

func TestApostropheWordsMatchTheIndexedText(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf)"); err != nil {
		t.Fatal(err)
	}
	for _, r := range [][2]string{
		{"1", "as O'Buckley showed"},
		{"2", "early Parkinson's disease"},
		{"3", "early Parkinson’s disease"},
		{"4", "OBuckley and Parkinsons"},
		{"5", "it's here"},
	} {
		if _, err := db.Exec("INSERT INTO words VALUES (?, '', ?)", r[0], r[1]); err != nil {
			t.Fatal(err)
		}
	}
	match := func(query string) []string {
		var got []string
		rows, err := db.Query("SELECT tinode FROM words WHERE wordf MATCH ? ORDER BY tinode", FtsExprFor(ParseSearchQuery(query)))
		if err != nil {
			t.Fatalf("%q: %v", query, err)
		}
		defer rows.Close()
		for rows.Next() {
			var s string
			rows.Scan(&s)
			got = append(got, s)
		}
		return got
	}
	for _, c := range []struct {
		q    string
		want []string
	}{
		{"O'Buckley", []string{"1"}},
		{"Parkinson's disease", []string{"2", "3"}},
		{"Parkinson’s", []string{"2", "3"}},
		{"'Parkinson's'", []string{"2", "3"}},
		{`"Parkinson's disease"`, []string{"2", "3"}},
		{"Parkinson's -O'Buckley", []string{"2", "3"}},
		{"OBuckley", []string{"4"}},
		{"it's", []string{"5"}},
	} {
		if got := match(c.q); !slices.Equal(got, c.want) {
			t.Errorf("%q matched %v, want %v", c.q, got, c.want)
		}
	}
}

func TestApostropheWordsLeaveNamesAsTheyWere(t *testing.T) {
	for q, was := range map[string]string{
		"O'Buckley notes": "OBuckley notes",
		"'quoted' it's":   "quoted its",
	} {
		if a, b := NameWhere(ParseSearchQuery(q)), NameWhere(ParseSearchQuery(was)); a != b {
			t.Errorf("names for %q changed:\n%s\nwant\n%s", q, a, b)
		}
	}
	if got := FtsExprFor(ParseSearchQuery("'quoted' O'Buckley* x'")); got != `("quoted" AND "O'Buckley"* AND "x")` {
		t.Errorf("fts %s", got)
	}
	if _, ok := FtsExprBare("O'Buckley"); ok {
		t.Error("a word with an apostrophe is not a bareword")
	}
}
