package gufi

import (
	"encoding/hex"
	"strconv"
	"strings"
	"testing"
)

// walkArgs is a search walk's gufi_query options as walkOnce builds them.
func walkArgs(stages []string) []string {
	return append([]string{"-n", "2", "-d", "\x1e", "--no-print-sql-on-err"}, stages...)
}

// The words, names and vectors a person searches by are in none of the
// arguments of the walks a search makes, in any of its forms, and nothing
// is left to hide after.
func TestHiddenSearchKeepsNoWordInItsArguments(t *testing.T) {
	ext := "ext_*.db"
	vec := []byte("zqvecbytes-0123456789abcdef")
	vectors := []QueryVector{{Pattern: "minilm%", Hex: strings.ToUpper(hex.EncodeToString(vec))}}
	limits := []WalkLimits{
		{Names: 10, Paths: 10, Words: 30, WordsPerDir: 10, StudioText: true},
		{Names: 10, Paths: 10, Words: 30, WordsPerDir: 10, Vectors: 10, VectorsPerDir: 3, StudioText: true, StudioVectors: true, External: &ext},
		{Names: 10, Paths: 10, Words: 30, WordsPerDir: 10, Vectors: 10, VectorsPerDir: 3, StudioText: true, StudioVectors: true, Guard: true},
		{Names: 10, Paths: 10, Words: 30, WordsPerDir: 10, StudioText: true, DirectEntries: true},
	}
	type form struct {
		q      string
		refine *RefineSpec
		words  []string
	}
	forms := []form{
		{q: "zqalpha zqbeta", words: []string{"zqalpha", "zqbeta"}},
		{q: `"zqgamma phrase" -zqdelta zqeps*`, words: []string{"zqgamma", "zqdelta", "zqeps"}},
		{q: "it's zqo'brien", words: []string{"zqo", "brien"}},
		{q: "ZQUPPER zq_under%zqscore", words: []string{"zqupper", "zq_under", "zqscore"}},
		{q: "zqpath/zqsub/zqfile.md", words: []string{"zqpath", "zqsub", "zqfile"}},
		{refine: &RefineSpec{Name: "zqname*.pdf", Text: "zqtext words", Match: "all"}, words: []string{"zqname", "zqtext"}},
		{refine: &RefineSpec{Name: "zqonly", Match: "any"}, words: []string{"zqonly"}},
		{refine: &RefineSpec{Text: "zqmeaning of things", Match: "any"}, words: []string{"zqmeaning"}},
	}
	roots := []string{"/idx/kb"}
	for _, lim := range limits {
		for _, f := range forms {
			stages := OnePassStages(f.q, lim, roots, vectors, f.refine)
			if stages == nil {
				continue
			}
			args := append(walkArgs(stages), roots...)
			plain := strings.ToLower(strings.Join(args, "\n"))
			for _, w := range f.words {
				if !strings.Contains(plain, strings.ToLower(w)) {
					t.Fatalf("%q: the plain walk does not hold %q, so this test sees nothing", f.q, w)
				}
			}
			out, vals := HideValues(args)
			all := strings.ToLower(strings.Join(out, "\n"))
			for _, w := range append(f.words, "zqvecbytes", strings.ToLower(hex.EncodeToString(vec))) {
				if strings.Contains(all, strings.ToLower(w)) {
					t.Errorf("%q %+v: %q is still in the arguments", f.q, lim, w)
				}
			}
			if len(vals) == 0 {
				t.Errorf("%q: nothing hidden", f.q)
			}
			// Hidden once, nothing is left: every literal is a lookup.
			again, more := HideValues(out)
			if len(more) != 0 {
				t.Errorf("%q: literals left after hiding: %+v", f.q, more)
			}
			_ = again
			if out[len(out)-1] != roots[0] {
				t.Errorf("the tree is not last: %q", out[len(out)-1])
			}
			if !strings.Contains(strings.Join(out, " "), "ATTACH '"+HiddenPlace+"' AS "+HiddenDB) {
				t.Error("no attach")
			}
		}
	}
}

func TestHideSQLLeavesWhatTakesNoExpression(t *testing.T) {
	in := `CREATE TABLE t(a TEXT DEFAULT 'keep1'); CREATE VIRTUAL TABLE v USING fts5(x, tokenize='keep2'); PRAGMA x='keep3'; ` +
		`CREATE TABLE u AS SELECT 'hide1' AS 'keep4'; INSERT INTO t VALUES ('it''s', X'00ff'); SELECT "id'x", [b'r], name FROM e WHERE n LIKE 'hide2' -- 'c1'` + "\n" + `/* 'c2' */;`
	out, vals := hideSQL(in, 0)
	for _, k := range []string{"'keep1'", "'keep2'", "'keep3'", "'keep4'", `"id'x"`, "[b'r]", "'c1'", "'c2'"} {
		if !strings.Contains(out, k) {
			t.Errorf("%s was changed: %s", k, out)
		}
	}
	want := []HiddenValue{{Text: "hide1"}, {Text: "it's"}, {Blob: []byte{0, 0xff}, IsBlob: true}, {Text: "hide2"}}
	if len(vals) != len(want) {
		t.Fatalf("values %+v\n%s", vals, out)
	}
	for i := range want {
		if vals[i].Text != want[i].Text || vals[i].IsBlob != want[i].IsBlob || string(vals[i].Blob) != string(want[i].Blob) {
			t.Errorf("value %d: %+v, want %+v", i+1, vals[i], want[i])
		}
	}
	if !strings.Contains(out, HiddenLookup(4)) || strings.Contains(out, "hide") {
		t.Errorf("not hidden: %s", out)
	}
}

// An IN list of literals is one lookup of their range, however long it
// is; a list with anything but literals in it keeps a lookup for each.
func TestHiddenInListIsOneLookup(t *testing.T) {
	var lits []string
	for i := 0; i < 3000; i++ {
		lits = append(lits, "'/srv/index/kb/projects/"+strings.Repeat("x", 30)+"-"+strconv.Itoa(i)+".md'")
	}
	in := "SELECT name FROM vrpentries WHERE name = 'one' AND path IN (" + strings.Join(lits, ", ") + ") AND size IN ('1', size, '2')"
	out, vals := hideSQL(in, 4)
	if len(vals) != 3003 {
		t.Fatalf("%d values", len(vals))
	}
	if want := "path IN (SELECT v FROM " + HiddenDB + ".p WHERE k BETWEEN 6 AND 3005)"; !strings.Contains(out, want) {
		t.Fatalf("no ranged lookup: %.300s", out)
	}
	if !strings.Contains(out, "size IN ("+HiddenLookup(3006)+", size, "+HiddenLookup(3007)+")") {
		t.Fatalf("a mixed list: %.300s", out[len(out)-300:])
	}
	if len(out) > 400 {
		t.Fatalf("%d bytes", len(out))
	}
}
