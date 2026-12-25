package gufi

import (
	"database/sql"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// The inodes the join tests use: small, the largest signed 64-bit value,
// the first above it, and the two largest unsigned values (Samba sets
// the top bit of its file ids, and macOS smbfs shows them as inodes).
var joinInodes = []uint64{12345, 9223372036854775807, 9223372036854775808, 18446744073709551614, 18446744073709551615}

// entriesForms are the ways an index's entries keep an inode: GUFI main
// and every GUFI since 2024 as unsigned text, an earlier one in an INT64
// column, where an integer is its signed 64-bit pattern.
var entriesForms = []struct {
	name, decl string
	val        func(uint64) string
}{
	{"entries TEXT", "TEXT", func(n uint64) string { return "'" + strconv.FormatUint(n, 10) + "'" }},
	{"entries INT64", "INT64", func(n uint64) string { return strconv.FormatInt(int64(n), 10) }},
	// A column of no type holding INT64's integers, as a view of a UNION
	// over such columns reads: no affinity of its own.
	{"entries untyped", "", func(n uint64) string { return strconv.FormatInt(int64(n), 10) }},
}

// recordForms are the ways an external database in GUFI's common schema
// keeps an inode: an INTEGER column (ext_assets as written before the
// change to text, as the signed pattern for a large inode), a TEXT
// column (since), an fts5 column (ext_bm25: no type, holding whatever was
// bound: an integer before, text since).
var recordForms = []struct {
	name, create string
	val          func(uint64) string
}{
	{"ext INTEGER", "CREATE TABLE x (inode INTEGER NOT NULL, mtime INTEGER NOT NULL, tag TEXT)", func(n uint64) string { return strconv.FormatInt(int64(n), 10) }},
	{"ext TEXT", "CREATE TABLE x (inode TEXT NOT NULL, mtime INTEGER NOT NULL, tag TEXT)", func(n uint64) string { return "'" + strconv.FormatUint(n, 10) + "'" }},
	{"fts5 integer", "CREATE VIRTUAL TABLE x USING fts5(inode UNINDEXED, mtime UNINDEXED, tag)", func(n uint64) string { return strconv.FormatInt(int64(n), 10) }},
	{"fts5 text", "CREATE VIRTUAL TABLE x USING fts5(inode UNINDEXED, mtime UNINDEXED, tag)", func(n uint64) string { return "'" + strconv.FormatUint(n, 10) + "'" }},
}

// joined is what a join of x to e finds: "record tag=entry name" pairs.
func joined(t *testing.T, db *sql.DB, cond string) []string {
	t.Helper()
	rows, err := db.Query("SELECT x.tag, e.name FROM x JOIN e ON " + cond)
	if err != nil {
		t.Fatalf("%s: %v", cond, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var tag, name string
		if err := rows.Scan(&tag, &name); err != nil {
			t.Fatal(err)
		}
		out = append(out, tag+"="+name)
	}
	sort.Strings(out)
	return out
}

// TestInodeJoinEveryForm: InodeJoin matches each record to its own
// entry, and to no other, for every way an index and an external
// database keep an inode, small inodes and those at and above 2^63.
// The joins it replaced, and a plain cast to text, lose some of them.
func TestInodeJoinEveryForm(t *testing.T) {
	for _, ef := range entriesForms {
		for _, rf := range recordForms {
			t.Run(ef.name+"/"+rf.name, func(t *testing.T) {
				db, err := sql.Open("sqlite", ":memory:")
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				db.SetMaxOpenConns(1)
				stmts := []string{"CREATE TABLE e (name TEXT, inode " + ef.decl + ", mtime INT64)", rf.create}
				var want []string
				for i, n := range joinInodes {
					stmts = append(stmts,
						fmt.Sprintf("INSERT INTO e VALUES ('f%d', %s, 100)", i, ef.val(n)),
						fmt.Sprintf("INSERT INTO x (inode, mtime, tag) VALUES (%s, 100, 'r%d')", rf.val(n), i))
					want = append(want, fmt.Sprintf("r%d=f%d", i, i))
				}
				// A record of an older version of the first file: never matched.
				stmts = append(stmts, fmt.Sprintf("INSERT INTO x (inode, mtime, tag) VALUES (%s, 99, 'stale')", rf.val(joinInodes[0])))
				for _, s := range stmts {
					if _, err := db.Exec(s); err != nil {
						t.Fatalf("%s: %v", s, err)
					}
				}
				if got := joined(t, db, InodeJoin("x.inode", "x.mtime", "e.inode", "e.mtime")); strings.Join(got, " ") != strings.Join(want, " ") {
					t.Errorf("InodeJoin found %v, want %v", got, want)
				}
				// Each side as text, the record's text found in a table of its
				// own (the Query page's xt tables): the same.
				if _, err := db.Exec("CREATE TABLE xt (i TEXT, m INT64); INSERT INTO xt SELECT " + InodeText("inode") + ", CAST(mtime AS INT64) FROM x"); err != nil {
					t.Fatal(err)
				}
				var n int
				if err := db.QueryRow("SELECT count(*) FROM e WHERE EXISTS (SELECT 1 FROM xt WHERE xt.i = " + InodeText("e.inode") + " AND xt.m = e.mtime)").Scan(&n); err != nil || n != len(joinInodes) {
					t.Errorf("the Query page's text condition found %d files, want %d (%v)", n, len(joinInodes), err)
				}
				// The records read first, each inode made text once, then
				// matched to the entries by InodeIs (the nearest passages): the
				// same.
				if _, err := db.Exec("CREATE TABLE xk AS SELECT CAST(" + InodeText("inode") + " AS TEXT) AS i, CAST(mtime AS INT64) AS t, tag FROM x"); err != nil {
					t.Fatal(err)
				}
				var keyed []string
				rows, err := db.Query("SELECT k.tag || '=' || e.name FROM xk k CROSS JOIN e ON " + InodeIs("e.inode", "k.i") + " AND k.t = e.mtime")
				if err != nil {
					t.Fatal(err)
				}
				for rows.Next() {
					var r string
					rows.Scan(&r)
					keyed = append(keyed, r)
				}
				rows.Close()
				if sort.Strings(keyed); strings.Join(keyed, " ") != strings.Join(want, " ") {
					t.Errorf("InodeIs found %v, want %v", keyed, want)
				}
				// The join before: every inode above 2^63-1 is lost or joins
				// the wrong file (CAST of the text gives 2^63-1).
				if got := joined(t, db, "CAST(x.inode AS INT64) = e.inode AND CAST(x.mtime AS INT64) = e.mtime"); ef.name == "entries TEXT" && strings.Join(got, " ") == strings.Join(want, " ") {
					t.Errorf("the INT64 join found every file, which it cannot: %v", got)
				}
			})
		}
	}
}

// TestInodeTextCastPitfall: a join that casts one side to text and
// leaves the other to its column's affinity (CAST(x.inode AS TEXT) =
// e.inode) works for some of the forms and silently finds nothing for
// others, which is why both sides go through InodeText.
func TestInodeTextCastPitfall(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	big := joinInodes[4]
	for _, s := range []string{
		"CREATE TABLE e (name TEXT, inode INT64, mtime INT64)",
		fmt.Sprintf("INSERT INTO e VALUES ('f', %d, 1)", int64(big)),
		"CREATE TABLE x (inode TEXT, mtime INTEGER, tag TEXT)",
		fmt.Sprintf("INSERT INTO x VALUES ('%d', 1, 'r')", big),
	} {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	if got := joined(t, db, "CAST(x.inode AS TEXT) = e.inode AND x.mtime = e.mtime"); len(got) != 0 {
		t.Errorf("the plain cast matched %v; this test shows it does not", got)
	}
	if got := joined(t, db, InodeJoin("x.inode", "x.mtime", "e.inode", "e.mtime")); len(got) != 1 {
		t.Errorf("InodeJoin found %v, want r=f", got)
	}
}

func TestInodeTextValues(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, c := range []struct{ in, want string }{
		{"12345", "12345"}, {"'12345'", "12345"}, {"-1", "18446744073709551615"},
		{"-9223372036854775808", "9223372036854775808"}, {"'18446744073709551615'", "18446744073709551615"},
	} {
		var got string
		if err := db.QueryRow("SELECT " + InodeText(c.in)).Scan(&got); err != nil || got != c.want {
			t.Errorf("InodeText(%s) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
}

// InodeText gives what its plain form gives, for a value of every storage
// class an inode column can hold, negative and large ones included.
func TestInodeTextIsThePlainForm(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	plain := func(c string) string {
		return fmt.Sprintf("(CASE WHEN typeof(%s) = 'integer' THEN printf('%%u', %s) ELSE CAST(%s AS TEXT) END)", c, c, c)
	}
	if _, err := db.Exec("CREATE TABLE v (x)"); err != nil {
		t.Fatal(err)
	}
	vals := []string{"NULL", "0", "1", "12345", "9223372036854775807", "-1", "-9223372036854775808", "-12345",
		"0.0", "1.5", "-1.5", "1.8446744073709552e19", "-1.8446744073709552e19",
		"''", "'0'", "'12345'", "'9223372036854775808'", "'18446744073709551615'", "'-1'", "' 7'", "'abc'",
		"X''", "X'3132'", "X'FF'"}
	for _, v := range vals {
		if _, err := db.Exec("INSERT INTO v VALUES (" + v + ")"); err != nil {
			t.Fatal(v, err)
		}
	}
	rows, err := db.Query("SELECT quote(x), typeof(x), quote(" + InodeText("x") + "), quote(" + plain("x") + ") FROM v")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var v, typ, got, want string
		if err := rows.Scan(&v, &typ, &got, &want); err != nil {
			t.Fatal(err)
		}
		n++
		if got != want {
			t.Errorf("%s (%s): InodeText %s, plain form %s", v, typ, got, want)
		}
	}
	if n != len(vals) {
		t.Fatalf("compared %d of %d values", n, len(vals))
	}
}
