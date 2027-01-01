package gufi

import (
	"database/sql"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// A symbol on its own is no word of any file's text: joined to the words
// searched with AND it made fts5 match nothing, so "supply & demand" found
// no file by its words. It is left out, and the words decide.
func TestASymbolOnItsOwnIsNoSearchedWord(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf);
		INSERT INTO words VALUES ('both', '', 'Supply and demand of wool in the valley'), ('one', '', 'The supply of hay'), ('sum', '', 'C++ in 3 days')`); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ query, expr, found string }{
		{"supply & demand", `("supply" AND "demand")`, "both"},
		{"supply / demand", `("supply" AND "demand")`, "both"},
		{"supply - demand", `("supply" AND "demand")`, "both"},
		{"supply & dem*", `("supply" AND "dem"*)`, "both"},
		{`"&" supply`, `"supply"`, "both one"},
		{"supply + -demand", `("supply" NOT "demand")`, "one"},
		{"wool OR & OR hay", `"wool" OR "hay"`, "both one"},
		{"C++ days", `("C++" AND "days")`, "sum"},
		{"3 & days", `("3" AND "days")`, "sum"},
		{"& / +", "", ""},
	} {
		p := ParseSearchQuery(c.query)
		got := FtsExprFor(p)
		if got != c.expr {
			t.Errorf("%q: %s, want %s", c.query, got, c.expr)
		}
		if any := AnyWordsExpr(p); (any == "") != (c.expr == "") || strings.Contains(any, `"&"`) || strings.Contains(any, `"/"`) {
			t.Errorf("%q: any of the words is %s", c.query, any)
		}
		if got == "" {
			continue
		}
		rows, err := db.Query("SELECT tinode FROM words WHERE wordf MATCH ? ORDER BY tinode", got)
		if err != nil {
			t.Errorf("%q: %v", c.query, err)
			continue
		}
		var ids []string
		for rows.Next() {
			var id string
			rows.Scan(&id)
			ids = append(ids, id)
		}
		rows.Close()
		if s := strings.Join(ids, " "); s != c.found {
			t.Errorf("%q found %s, want %s", c.query, s, c.found)
		}
	}
}
