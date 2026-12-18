package gufi

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// Each statement that reads words reads a folder's entries once, looking
// each up among the matches in an indexed table (gufi_query turns SQLite's
// automatic indexes off), and makes snippets of the rows kept alone, by
// rowid and the file's keys.
// Matching each match by a scan of the entries took 3.6 s for a word in
// 5,394 of a folder's 6,090 files.
func TestWordMatchesReadTheEntriesOnce(t *testing.T) {
	pat := `\.db$`
	for _, refine := range []*RefineSpec{nil, {Name: "report", Text: "budget", Match: "all"}} {
		all := strings.Join(OnePassStages("budget", WalkLimits{Words: 10, WordsPerDir: 7, StudioText: true, External: &pat}, []string{"/ix"}, nil, refine), " ")
		if !strings.Contains(all, WordsInit) {
			t.Errorf("refined %v: the walk makes no tables for the matches:\n%s", refine != nil, all)
		}
		for _, want := range []string{" e CROSS JOIN wm_", "WHERE EXISTS (SELECT 1 FROM wm_", "AND rowid = k.r AND ", "INSERT INTO wq VALUES ('"} {
			if n := strings.Count(all, want); n != 3 {
				t.Errorf("refined %v: %d of the 3 statements that read words have %q:\n%s", refine != nil, n, want, all)
			}
		}
		// An argument to a GUFI tool on Windows is cut at about 8 KB: each
		// statement carries the expression once.
		if n := strings.Count(all, "budget"); n != 3 {
			t.Errorf("refined %v: the expression is written %d times for 3 statements:\n%s", refine != nil, n, all)
		}
		if strings.Contains(all, "IN (SELECT e.inode") {
			t.Errorf("refined %v: a statement reads the entries twice:\n%s", refine != nil, all)
		}
	}
}

// The rows are those of the statement each replaced, which joined every
// match to its file: with ties at the last place, two names of one file,
// text of a file that is gone or has changed, and a name filter.
func TestWordMatchesAreTheRowsOfAFullJoin(t *testing.T) {
	bin := gufiBin(t)
	root := buildFixture(t, bin, t.TempDir())
	local := NewLocal(bin)
	ctx := context.Background()
	dir := filepath.Join(root, "notes")
	run := func(tool string, stdin string, args ...string) string {
		t.Helper()
		res, err := local.Exec(ctx, Command{Tool: tool, Args: args, Stdin: []byte(stdin)})
		if err != nil || strings.Contains(string(res.Stdout)+res.Stderr, "Error") {
			t.Fatalf("%v %.400s %.400s", err, res.Stderr, res.Stdout)
		}
		for _, l := range strings.Split(strings.TrimSpace(res.Stderr), "\n") {
			if l != "" && !strings.Contains(l, "no such table: extdb.") {
				t.Fatalf("%s: %.400s", tool, res.Stderr)
			}
		}
		return string(res.Stdout)
	}
	own := []string{"DROP TABLE IF EXISTS words;", "CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf);"}
	ext := []string{"CREATE VIRTUAL TABLE ext_bm25 USING fts5(inode UNINDEXED, mtime UNINDEXED, content);",
		"CREATE VIRTUAL TABLE ext_bm25_by_file USING fts5(binode UNINDEXED, bmtime UNINDEXED, content);"}
	text := func(inode, mtime int, name, words string) {
		own = append(own, fmt.Sprintf("INSERT INTO words VALUES ('%d', %s, %s);", inode, q(name), q(words)))
		for _, tab := range []string{"ext_bm25", "ext_bm25_by_file"} {
			ext = append(ext, fmt.Sprintf("INSERT INTO %s VALUES ('%d', '%d', %s);", tab, inode, mtime, q(words)))
		}
	}
	for i := 0; i < 40; i++ {
		// Names run against the order written; 4 texts, so ranks tie.
		name, ino := fmt.Sprintf("memo-%02d.txt", 39-i), 900000+i
		own = append(own, fmt.Sprintf("INSERT INTO entries (name, type, inode, size, mtime) VALUES (%s, 'f', '%d', 10, 500);", q(name), ino))
		if i%10 == 0 {
			own = append(own, fmt.Sprintf("INSERT INTO entries (name, type, inode, size, mtime) VALUES (%s, 'f', '%d', 10, 500);", q("also-"+name), ino))
		}
		mtime := 500
		if i%7 == 3 {
			mtime = 400 // changed since
		}
		text(ino, mtime, name, "quokka "+strings.Repeat("filler ", i%4+1))
		text(990000+i, 500, "gone.txt", "quokka")
	}
	run(ToolSQLite3, strings.Join(own, "\n")+"\n", "-d", "x", filepath.Join(dir, "db.db"))
	run(ToolSQLite3, strings.Join(ext, "\n")+"\n", "-d", "x", filepath.Join(dir, "ext_words.db"))
	snip := func(tab string, col int) string {
		return fmt.Sprintf("replace(replace(snippet(%s, %d, '[', ']', ' … ', 12), char(10), ' '), char(13), ' ')", tab, col)
	}
	const cols = "rpath(e.sname, e.sroll)||'/'||e.name, e.name, e.size, e.mtime, "
	pat := `^ext_words\.db$`
	for _, limit := range []int{1, 5, 13, 34, 200} {
		for _, refine := range []*RefineSpec{nil, {Name: "memo-1", Text: "quokka", Match: "all"}} {
			for _, direct := range []bool{false, true} {
				entries, where := "vrpentries", ""
				if direct {
					entries = walkFiles
				}
				if refine != nil {
					where = " AND e.name LIKE '%memo-1%'"
				}
				tail := fmt.Sprintf("%s ORDER BY 1, 2 LIMIT %d", where, limit)
				external := func(tab, ino, mt string) string {
					return "SELECT bm25(" + tab + "), " + cols + snip(tab, -1) + " FROM x." + tab + " JOIN " + entries + " e ON CAST(" + ino + " AS INT64) = e.inode AND CAST(" + mt + " AS INT64) = e.mtime WHERE " + tab + " MATCH 'quokka'" + tail
				}
				for _, c := range []struct {
					name string
					lim  WalkLimits
					full string
				}{
					{"words", WalkLimits{StudioText: true}, "SELECT bm25(words), " + cols + snip("words", 2) + " FROM " + entries + " e JOIN words ON e.inode = CAST(tinode AS TEXT) WHERE wordf MATCH 'quokka'" + tail},
					{"ext_bm25", WalkLimits{External: &pat, CommonOnly: true}, external("ext_bm25", "ext_bm25.inode", "ext_bm25.mtime")},
					{"ext_bm25_by_file", WalkLimits{External: &pat}, external("ext_bm25_by_file", "binode", "bmtime")},
				} {
					lim := c.lim
					lim.Words, lim.WordsPerDir, lim.DirectEntries = 1000, limit, direct
					stages := OnePassStages("quokka", lim, []string{dir}, nil, refine)
					if c.name == "ext_bm25_by_file" {
						// That walk reads ext_bm25 too: leave it out.
						var keep []string
						for i := 0; i < len(stages); i++ {
							if stages[i] == "--external-copy" && strings.Contains(stages[i+2], "extdb.ext_bm25 ") {
								i += 2
								continue
							}
							keep = append(keep, stages[i])
						}
						stages = keep
					}
					got := run(ToolQuery, "", append(append([]string{"-n", "1", "-d", Delim}, stages...), dir)...)
					var rows []string
					for _, r := range ParseRows(got, 7) {
						rows = append(rows, strings.Join(r[1:], "|"))
					}
					db := filepath.Join(dir, "db.db")
					old := run(ToolQuery, "", "-n", "1", "-d", Delim, "-I", "CREATE TEMP VIEW "+walkFiles+" AS "+walkEntries+" LIMIT -1;", "-E", "ATTACH "+q(filepath.Join(dir, "ext_words.db"))+" AS x; "+c.full+";", dir)
					var want []string
					for _, r := range ParseRows(old, 6) {
						want = append(want, strings.Join(r, "|"))
					}
					if len(want) == 0 || strings.Join(rows, "\n") != strings.Join(want, "\n") {
						t.Errorf("%s limit %d, refined %v, direct %v, %s:\n got %d rows\n%s\nwant %d rows\n%s", c.name, limit, refine != nil, direct, db, len(rows), strings.Join(rows, "\n"), len(want), strings.Join(want, "\n"))
					}
					if c.name == "words" && refine == nil && !direct {
						// The statements SearchWordsAndNames and the gufi_vt
						// search (FtsSQL) send: the same rows, FtsSQL's
						// without bm25.
						var bare []string
						for _, w := range want {
							bare = append(bare, w[strings.Index(w, "|")+1:])
						}
						for _, o := range []struct {
							sql  string
							cols int
							want []string
						}{{WordsBest("", "k.b, ", "quokka", limit), 6, want}, {FtsSQL("quokka", limit), 5, bare}} {
							var got []string
							for _, r := range ParseRows(run(ToolQuery, "", "-n", "1", "-d", Delim, "-I", WordsInit, "-E", o.sql, dir), o.cols) {
								got = append(got, strings.Join(r, "|"))
							}
							if strings.Join(got, "\n") != strings.Join(o.want, "\n") {
								t.Errorf("limit %d, %s:\n got %d rows\n%s\nwant %d rows\n%s", limit, o.sql, len(got), strings.Join(got, "\n"), len(o.want), strings.Join(o.want, "\n"))
							}
						}
					}
				}
			}
		}
	}
}
