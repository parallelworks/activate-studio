package gufi

import (
	"database/sql"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestNearExprFor(t *testing.T) {
	for q, want := range map[string]string{
		"kiln drum roller squeal":    `NEAR("kiln" "drum" "roller" "squeal", 30)`,
		"kiln roll*":                 `NEAR("kiln" "roll"*, 30)`,
		`"drum roller"`:              `"drum roller"`,
		`"drum roller" kiln`:         `NEAR("drum roller" "kiln", 30)`,
		"kiln drum -brick":           `(NEAR("kiln" "drum", 30) NOT "brick")`,
		"kiln drum OR roller squeal": `NEAR("kiln" "drum", 30) OR NEAR("roller" "squeal", 30)`,
		"kiln":                       "",
		`"kiln"`:                     "",
		"kiln OR drum":               "",
	} {
		if got := NearExprFor(ParseSearchQuery(q)); got != want {
			t.Errorf("%q: %s, want %s", q, got, want)
		}
	}
}

// The words of a query stand together where they are within thirty
// tokens of each other, not where a long text holds them far apart.
func TestNearExprMatchesWordsThatStandTogether(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf)"); err != nil {
		t.Fatal(err)
	}
	filler := strings.Repeat("the fence line was walked again ", 10)
	for _, r := range [][2]string{
		{"together", filler + "at the kiln the drum roller gave a squeal " + filler},
		{"spread", "a kiln brick " + filler + "a drum of wire " + filler + "a roller blind " + filler + "a squeal"},
		{"brick", filler + "the kiln drum roller squeal by the brick"},
	} {
		if _, err := db.Exec("INSERT INTO words VALUES (?, '', ?)", r[0], r[1]); err != nil {
			t.Fatal(err)
		}
	}
	for q, want := range map[string]string{
		"kiln drum roller squeal":        "brick together",
		"kiln drum roller squeal -brick": "together",
		`"drum roller" squeal`:           "brick together",
	} {
		rows, err := db.Query("SELECT tinode FROM words WHERE words MATCH ? ORDER BY tinode", NearExprFor(ParseSearchQuery(q)))
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		var got []string
		for rows.Next() {
			var s string
			rows.Scan(&s)
			got = append(got, s)
		}
		rows.Close()
		if strings.Join(got, " ") != want {
			t.Errorf("%q: %v, want %s", q, got, want)
		}
	}
}

// A file found by words whose meaning is unknown counts its words rank as
// its rank by meaning where that is better; without the mark, or where no
// meaning was searched, the fusion is as before.
func TestFuseRowsCountsWordsForUnknownMeaning(t *testing.T) {
	rows := []WalkRow{
		{Kind: KindFTS, R: -9, Path: "long", Name: "long"},
		{Kind: KindFTS, R: -8, Path: "both", Name: "both"},
		{Kind: KindFTS, R: -7, Path: "near", Name: "near"},
		{Kind: KindVector, R: 0.1, Path: "short", Name: "short"},
		{Kind: KindVector, R: 0.2, Path: "both", Name: "both"},
		{Kind: KindVector, R: 0.3, Path: "near", Name: "near"},
	}
	order := func(rows []WalkRow) string {
		var p []string
		for _, h := range FuseRows(rows, map[string]int{"vector": 10}, 10) {
			p = append(p, h.Path)
		}
		return strings.Join(p, " ")
	}
	if got := order(rows); got != "both near long short" {
		t.Errorf("unmarked: %s", got)
	}
	marked := append(append([]WalkRow{}, rows...), WalkRow{Kind: KindMeaningUnknown, Path: "long", Name: "long"}, WalkRow{Kind: KindMeaningUnknown, Path: "both", Name: "both"})
	if got := order(marked); got != "long both near short" {
		t.Errorf("marked: %s", got)
	}
	words := []WalkRow{rows[0], rows[1], {Kind: KindMeaningUnknown, Path: "both", Name: "both"}}
	if got := FuseRows(words, nil, 10); len(got) != 2 || got[0].Score != 1.0/61 || got[1].Score != 1.0/62 {
		t.Errorf("no meaning searched: %+v", got)
	}
	for _, h := range FuseRows(marked, nil, 10) {
		for _, k := range h.Kinds {
			if k == KindMeaningUnknown {
				t.Errorf("%s: the mark is a kind", h.Path)
			}
		}
	}
}

// A search of one word marks every file found by its words, with no
// NEAR: one word says nothing of a place. Two words keep the rule of
// words standing together. A word dropped as very common leaves one, so
// "the kiln" is one word; "the" alone is not marked, nor is a walk told
// to mark nothing (KnownOnly). -I holds neither: each statement holds its
// expression whole. In both formats.
func TestASearchOfOneWordMarksEveryFileFoundByWords(t *testing.T) {
	ext := `\.db$`
	vecs := []QueryVector{{Pattern: "m", Hex: "00"}}
	for _, lim := range []WalkLimits{
		{Names: 5, Paths: 5, Words: 30, WordsPerDir: 10, Vectors: 10, VectorsPerDir: 10, StudioText: true, StudioVectors: true},
		{Names: 5, Paths: 5, Words: 30, WordsPerDir: 10, Vectors: 10, VectorsPerDir: 10, External: &ext, CommonOnly: true},
	} {
		sent := func(q string, l WalkLimits) string {
			return strings.Join(OnePassStages(q, l, []string{"/ix"}, vecs, nil), "\n")
		}
		for _, q := range []string{"kiln", "the kiln", "kiln OR drum", "kiln -drum"} {
			if a := sent(q, lim); !strings.Contains(a, "SELECT 'u'") || strings.Contains(a, "NEAR(") {
				t.Errorf("external %v: %q does not mark every file found, or sends NEAR", lim.External != nil, q)
			}
		}
		if a := sent("kiln drum", lim); !strings.Contains(a, "SELECT 'u'") || !strings.Contains(a, "NEAR(") {
			t.Errorf("external %v: two words do not send the rule", lim.External != nil)
		}
		known := lim
		known.KnownOnly = true
		for _, a := range []string{sent("the", lim), sent("kiln", known)} {
			if strings.Contains(a, "'u'") {
				t.Errorf("external %v: marked: %.300s", lim.External != nil, a)
			}
		}
		for _, q := range []string{"kiln", "kiln drum"} {
			st := OnePassStages(q, lim, []string{"/ix"}, vecs, nil)
			for i, a := range st {
				if i > 0 && st[i-1] == "-I" && (strings.Contains(a, "NEAR(") || strings.Contains(a, "'u'")) {
					t.Errorf("-I holds the rule: %.300s", a)
				}
			}
		}
	}
}

func TestOneWordSearch(t *testing.T) {
	for q, want := range map[string]bool{
		"kiln": true, "the kiln": true, "kiln &": true, "kiln OR drum": true, "kiln -drum": true, `"kiln"`: true, "kiln*": true, "o-ring": true,
		"kiln drum": false, `"kiln drum"`: false, "kiln OR drum roller": false, "the": false, "&": false, "": false,
	} {
		if got := OneWordSearch(ParseSearchQuery(q)); got != want {
			t.Errorf("%q: %v", q, got)
		}
	}
}

// inodeText gives what InodeText gives, for an inode of any sign stored
// as an integer, as text, as a real, or missing.
func TestInodeTextIsInodeText(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, v := range []string{"5", "-5", "-9223372036854775808", "9223372036854775807", "'17'", "'-17'", "'18446744073709551611'", "-2.5", "2.5", "NULL", "''"} {
		var a, b sql.NullString
		if err := db.QueryRow("SELECT "+InodeText("x")+", "+inodeText("x")+" FROM (SELECT "+v+" AS x)").Scan(&a, &b); err != nil {
			t.Fatalf("%s: %v", v, err)
		}
		if a != b {
			t.Errorf("%s: %v, InodeText %v", v, b, a)
		}
	}
}
