package gufi

import (
	"database/sql"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// The words embedded for a search by meaning leave out the excluded ones,
// which would pull the query vector towards them; a query without one is
// embedded as it was written.
func TestTheWordsEmbeddedLeaveOutTheExcludedOnes(t *testing.T) {
	for q, want := range map[string]string{
		"compressor -alarm":                    "compressor",
		"compressor NOT alarm":                 "compressor",
		`compressor -"temperature alarm"`:      "compressor",
		`compressor NOT "temperature alarm"`:   "compressor",
		"compressor bearing -alarm":            "compressor bearing",
		"-alarm compressor -siren bearing":     "compressor bearing",
		"compressor -alarm OR fan":             "compressor OR fan",
		"-alarm":                               "",
		"  compressor  bearing ":               "  compressor  bearing ",
		"o-ring seal":                          "o-ring seal",
		`"o-ring seal" leak`:                   `"o-ring seal" leak`,
		"how does the pump fail?":              "how does the pump fail?",
		"compressor -alarm NOT siren -\"a b\"": "compressor",
	} {
		if got := WithoutExcluded(q); got != want {
			t.Errorf("%q: %q, want %q", q, got, want)
		}
	}
}

// A file is left out where it holds an excluded word of each group of
// the query; a group without one keeps every file, as fts5 reads it.
func TestWhatASearchLeavesOut(t *testing.T) {
	for q, want := range map[string][]string{
		"kiln -drum":                           {`"drum"`},
		"kiln NOT drum -roller":                {`"drum" OR "roller"`},
		`kiln -"drum roller"`:                  {`"drum roller"`},
		"kiln -drum OR fan -belt":              {`"drum"`, `"belt"`},
		"kiln -drum OR fan":                    nil,
		"kiln drum":                            nil,
		"kiln -&":                              nil,
		`"blue tank" kiln -rust OR valve stem`: nil,
	} {
		x := excludedOf(ParseSearchQuery(q))
		var got []string
		if x != nil {
			got = x.fts
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%q: %q, want %q", q, got, want)
		}
	}
}

// A search with no excluded word sends nothing of what one leaves out; one
// with an excluded word filters each statement that adds a file, in the
// Studio's tables and in GUFI's, guarded or not.
func TestOnlyASearchWithAnExcludedWordLeavesFilesOut(t *testing.T) {
	ext := `^ext_(ur|gr|or|[0-9]+_[0-9]+)\.db$`
	vecs := []QueryVector{{Pattern: "minilm-l6-mean-int8", Hex: strings.Repeat("00", 1536)}, {Pattern: "text-embedding-made-up", Hex: strings.Repeat("01", 64), K: 10}}
	for _, common := range []bool{false, true} {
		for _, guard := range []bool{false, true} {
			lim := WalkLimits{Names: 5, Paths: 5, Words: 45, WordsPerDir: 15, Vectors: 10, VectorsPerDir: 10, StudioText: true, StudioVectors: true, Passages: 5, PassageFiles: 20, External: &ext, Guard: guard, CommonOnly: common}
			for _, q := range []string{"kiln", "kiln drum", "the kiln", `"kiln drum"`, "kiln OR drum", "kiln -drum OR fan"} {
				if s := strings.Join(OnePassStages(q, lim, []string{"/r"}, vecs, nil), "\n"); strings.Contains(s, " xt") {
					t.Errorf("%q common %v guard %v: %.300s", q, common, guard, s[strings.Index(s, " xt"):])
				}
			}
			s := OnePassStages("kiln -drum", lim, []string{"/r"}, vecs, nil)
			all := strings.Join(s, "\n")
			for _, want := range []string{xtInit, "words WHERE wordf MATCH '\"drum\"'", "extdb.ext_bm25 WHERE ext_bm25 MATCH '\"drum\"'", "GLOB '*" + nameSep + "drum" + nameSep + "*'"} {
				if !strings.Contains(all, want) {
					t.Errorf("common %v guard %v: no %q", common, guard, want)
				}
			}
			if strings.Contains(all, "ext_bm25_by_file WHERE ext_bm25_by_file MATCH") == common {
				t.Errorf("common %v guard %v: the earlier schema's text", common, guard)
			}
			// Every statement that ranks files by meaning, of either
			// format, keeps out the files left out before it counts them.
			ranks := 0
			for _, a := range s {
				if strings.Contains(a, "INSERT INTO t SELECT 'v") || strings.Contains(a, "INSERT INTO kn") {
					ranks++
					if !strings.Contains(a, "inode NOT IN xt") {
						t.Errorf("common %v guard %v: %.200s", common, guard, a)
					}
				}
			}
			// Each list of statements that reads xt makes it this
			// folder's first, with its names: the first --external-copy,
			// a guarded walk's first --internal-copy, and -E unless a
			// guarded walk's first --internal-copy ran before it. No
			// other list empties it or reads the names again.
			head := excludedOf(ParseSearchQuery("kiln -drum")).head("vrpentries")
			firstExt, firstInt, E := "", "", ""
			for i := 0; i+1 < len(s); i++ {
				switch {
				case s[i] == "--external-copy" && firstExt == "":
					firstExt = s[i+2]
				case s[i] == "--internal-copy" && firstInt == "":
					firstInt = s[i+1] + "|" + s[i+2]
				case s[i] == "-E":
					E = s[i+1]
				}
			}
			if !strings.HasPrefix(firstExt, head+" ") || guard != (firstInt == "SELECT 1;|"+head) {
				t.Errorf("common %v guard %v: %.100s, %.100s", common, guard, firstExt, firstInt)
			}
			if n, m := strings.Count(all, head), strings.Count(all, others()); n != 2 || m != 2 {
				t.Errorf("common %v guard %v: the names %d times, others %d", common, guard, n, m)
			}
			if at := strings.Index(E, head); guard != (at < 0) || at > 0 && strings.Contains(E[:at], " xt") {
				t.Errorf("common %v guard %v: -E %.100s", common, guard, E)
			}
			if ranks < 3 {
				t.Errorf("common %v guard %v: %d statements rank by meaning", common, guard, ranks)
			}
		}
	}
}

// A name holds an excluded word where it is a whole word of it, of
// letters and digits as fts5 reads a text's words, in either case.
func TestANameHoldsAnExcludedWordAsAWholeWord(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, c := range []struct {
		word, name string
		holds      bool
	}{
		{"alarm", "alarm-list.txt", true},
		{"alarm", "Alarm log.md", true},
		{"alarm", "night_ALARM.csv", true},
		{"alarm", "alarms.txt", false},
		{"alarm", "falsealarm.txt", false},
		{"read", "L04-spread.md", false},
		{"read", "read.me", true},
		{"temperature alarm", "temperature-alarm.txt", true},
		{"temperature alarm", "temperature.txt", false},
		{"libglib2", "libglib2-README.txt", true},
		{"Ölwanne", "ölwanne-notiz.txt", true},
		{"ölwanne", "Ölwanne.txt", true},
		{"café", "cafe\u0301-menu.txt", true},
		{"alarm", "alarmé.txt", false},
	} {
		var got bool
		if err := db.QueryRow("WITH v (name) AS (SELECT ?) SELECT "+nameWord("name", c.word)+" FROM v", c.name).Scan(&got); err != nil {
			t.Fatalf("%q: %v", c.word, err)
		}
		if got != c.holds {
			t.Errorf("%q in %q: %v", c.word, c.name, got)
		}
	}
}
