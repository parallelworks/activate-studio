package index

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// wordsState is everything a search reads from a folder's words table:
// its rows, each row's length, the table's statistics, and each query's
// matches with their bm25 and snippets, in the order search sorts them.
func wordsState(t *testing.T, db string, queries []string) string {
	t.Helper()
	c, err := sql.Open("sqlite", "file:"+db+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var b strings.Builder
	dump := func(q string, args ...any) {
		rs, err := c.Query(q, args...)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		defer rs.Close()
		cols, _ := rs.Columns()
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		fmt.Fprintf(&b, "== %s %v\n", q, args)
		for rs.Next() {
			if err := rs.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&b, "%#v\n", vals)
		}
		if err := rs.Err(); err != nil {
			t.Fatal(err)
		}
	}
	dump("SELECT tinode, fname, wordf FROM words ORDER BY fname")
	dump("SELECT c.c1, d.sz FROM words_content c JOIN words_docsize d USING (id) ORDER BY c.c1")
	dump("SELECT block FROM words_data WHERE id = 1")
	for _, q := range queries {
		dump("SELECT fname, tinode, bm25(words), snippet(words, 2, '[', ']', ' … ', 12) FROM words WHERE wordf MATCH ? ORDER BY bm25(words), fname", q)
	}
	return b.String()
}

func checkWords(t *testing.T, db string) {
	t.Helper()
	c, err := sql.Open("sqlite", db)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Exec("INSERT INTO words(words) VALUES ('integrity-check')"); err != nil {
		t.Fatalf("%s: fts5 integrity-check: %v", db, err)
	}
	var ok string
	if err := c.QueryRow("PRAGMA integrity_check").Scan(&ok); err != nil || ok != "ok" {
		t.Fatalf("%s: integrity_check %q %v", db, ok, err)
	}
}

// segments is how many segments the words table's index is in (fts5 keeps
// a segment's id in its data rows' rowids, above bit 37), and their bytes.
func segments(t *testing.T, db string) (n, bytes int) {
	t.Helper()
	c, err := sql.Open("sqlite", "file:"+db+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.QueryRow("SELECT count(DISTINCT id >> 37), coalesce(sum(length(block)), 0) FROM words_data WHERE id >= 1 << 37").Scan(&n, &bytes); err != nil {
		t.Fatal(err)
	}
	return n, bytes
}

// leafPages is the leaf page count of each segment of words, largest first.
func leafPages(t *testing.T, db string) []int64 {
	t.Helper()
	c, err := sql.Open("sqlite", "file:"+db+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	rows, err := c.Query("SELECT max(id & 2147483647) AS n FROM words_data WHERE id >= 1 << 37 AND (id >> 31) & 63 = 0 GROUP BY id >> 37 ORDER BY n DESC")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var n int64
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func fileSum(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// A sync's words keep the previous index's rows whose file and text are
// unchanged and give a search exactly what a fresh write gives, through
// rounds of edits, additions, removals, renames and replaced files; a
// folder that changed more than it kept, or whose previous table is not
// the same kind of table, is written whole; the previous index is only read;
// the synced index stays one segment, so syncs don't grow it.
func TestASyncKeepsUnchangedWordsRows(t *testing.T) {
	kb, dir := t.TempDir(), t.TempDir()
	cache := filepath.Join(dir, "extract")
	put := func(name, text string) {
		t.Helper()
		p := filepath.Join(kb, "d", name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		// A new file renamed over the old one: a new inode, as an editor's save.
		if err := os.WriteFile(p+".new", []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(p+".new", p); err != nil {
			t.Fatal(err)
		}
	}
	long := func(seed string, n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "%s paragraph %d about the quokka and the numbat, field notes %d.\n", seed, i, i*7%13)
		}
		return b.String()
	}
	put("a.txt", long("alpha", 600))
	put("b.txt", long("beta", 150))
	put("c.txt", "the quokka once\n")
	put("e.md", "# notes\nthe numbat and the quokka\n")
	put("g.txt", long("gamma", 120))
	queries := []string{"quokka", "numbat", "alpha", "beta OR gamma", "\"field notes\"", "paragraph NOT quokka", "delta*"}

	n := 0
	index := func() string {
		n++
		root := filepath.Join(dir, fmt.Sprint("ix", n))
		os.MkdirAll(filepath.Join(root, "d"), 0o755)
		os.WriteFile(filepath.Join(root, "d", "db.db"), nil, 0o644)
		return root
	}
	write := func(previous string) (string, WordsResult) {
		t.Helper()
		root := index()
		res, err := WriteWords(t.Context(), WordsOptions{KBRoot: kb, Index: root, Cache: cache, Jobs: 1, Previous: previous})
		if err != nil {
			t.Fatal(err)
		}
		return root, res
	}
	db := func(root string) string { return filepath.Join(root, "d", "db.db") }
	same := func(step, got, want string, kept, wantKept int) {
		t.Helper()
		checkWords(t, db(got))
		if a, b := wordsState(t, db(got), queries), wordsState(t, db(want), queries); a != b {
			t.Fatalf("%s: the synced words differ from a fresh write:\n%s\nwant\n%s", step, a, b)
		}
		if kept != wantKept {
			t.Fatalf("%s: kept %d rows, want %d", step, kept, wantKept)
		}
		// Deletes don't pile up: the synced index stays about a fresh
		// write's size.
		n, b := segments(t, db(got))
		_, fb := segments(t, db(want))
		if b > fb*11/10 {
			t.Fatalf("%s: %d segments, %d bytes; a fresh write %d bytes", step, n, b, fb)
		}
	}

	live, res := write("")
	if res.Kept != 0 || res.Files != 5 {
		t.Fatalf("first write: %+v", res)
	}

	// Round 1: one file edited, one removed, one added, one replaced by a
	// new file with the same text (a new inode), one renamed.
	put("b.txt", long("beta", 150)+"one more line about a delta\n")
	os.Remove(filepath.Join(kb, "d", "c.txt"))
	put("f.txt", "a new file about the delta and the quokka\n")
	put("e.md", "# notes\nthe numbat and the quokka\n")
	os.Rename(filepath.Join(kb, "d", "g.txt"), filepath.Join(kb, "d", "g2.txt"))
	before := fileSum(t, db(live))
	synced, res := write(live)
	if fileSum(t, db(live)) != before {
		t.Fatal("the previous index was written")
	}
	fresh, _ := write("")
	same("round 1", synced, fresh, res.Kept, 1) // a.txt
	if res.Files != 5 {
		t.Fatalf("round 1: %d files, want 5", res.Files)
	}

	// Round 2, from the synced index: deletes on top of earlier deletes.
	put("f.txt", "the delta file, edited\n")
	put("i.txt", long("iota", 80))
	synced2, res := write(synced)
	fresh, _ = write("")
	same("round 2", synced2, fresh, res.Kept, 4) // a, b, e, g2

	// Round 3: nothing changed keeps every row.
	synced3, res := write(synced2)
	fresh, _ = write("")
	same("round 3", synced3, fresh, res.Kept, 6)

	// More text changed than kept: written whole.
	put("a.txt", long("alpha2", 600))
	put("b.txt", long("beta2", 150))
	put("i.txt", long("iota2", 80))
	whole, res := write(synced3)
	fresh, _ = write("")
	same("mostly changed", whole, fresh, res.Kept, 0)

	// No previous folder: written whole.
	gone, res := write(filepath.Join(dir, "missing"))
	same("no previous", gone, fresh, res.Kept, 0)

	// A previous table of another kind: written whole.
	other := index()
	o, err := sql.Open("sqlite", db(other))
	if err != nil {
		t.Fatal(err)
	}
	o.SetMaxOpenConns(1)
	for _, q := range []string{
		"CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf, tokenize = 'porter')",
		"ATTACH '" + db(whole) + "' AS w",
		"INSERT INTO main.words SELECT tinode, fname, wordf FROM w.words",
	} {
		if _, err := o.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	o.Close()
	porter, res := write(other)
	same("another tokenizer", porter, fresh, res.Kept, 0)
	stub := index()
	o, _ = sql.Open("sqlite", db(stub))
	if _, err := o.Exec(WordsStub); err != nil {
		t.Fatal(err)
	}
	o.Close()
	fromStub, res := write(stub)
	same("a stub before", fromStub, fresh, res.Kept, 0)
}

// The main folder's syncs (a folder job, then a sweep's one-folder sync)
// keep the folder's unchanged rows, as their rowids show, and leave what a
// full build writes.
func TestSyncsKeepUnchangedTextRows(t *testing.T) {
	f := newFixture(t)
	run := func(method, url string, body any) {
		t.Helper()
		_, b, _ := f.do(method, url, body)
		id, ok := b["id"].(float64)
		if !ok {
			t.Fatalf("%s %s: %v", method, url, b)
		}
		if j := f.finished(int(id)); j.State != "done" {
			t.Fatalf("%s %s: %s %v", method, url, j.State, j.Error)
		}
	}
	db := filepath.Join(f.ix.P.GufiIndex, "alpha", "db.db")
	rowids := func() string {
		t.Helper()
		c, err := sql.Open("sqlite", "file:"+db+"?mode=ro")
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		rs, err := c.Query("SELECT rowid, fname FROM words ORDER BY rowid")
		if err != nil {
			t.Fatal(err)
		}
		defer rs.Close()
		var out []string
		for rs.Next() {
			var id int
			var name string
			rs.Scan(&id, &name)
			out = append(out, fmt.Sprint(id, " ", name))
		}
		return strings.Join(out, ", ")
	}
	queries := []string{"wombatfish", "numbat", "notes OR third", "alpha"}

	run("POST", "/api/index/build", map[string]any{})
	time.Sleep(20 * time.Millisecond)
	write(t, filepath.Join(f.kb, "alpha", "more.md"), "the numbat\n")
	run("POST", "/api/index/job", map[string]any{"path": "/alpha"})
	if got := rowids(); got != "1 note.md, 2 more.md" {
		t.Fatalf("after a folder job: %s, want note.md kept and more.md added", got)
	}
	time.Sleep(20 * time.Millisecond)
	write(t, filepath.Join(f.kb, "alpha", "third.md"), "a third note on the numbat\n")
	if _, body, _ := f.do("POST", "/api/index/sweep", nil); fmt.Sprint(body["changed"]) != "[alpha]" {
		t.Fatalf("sweep %v", body)
	}
	if got := rowids(); got != "1 note.md, 2 more.md, 3 third.md" {
		t.Fatalf("after a sweep: %s, want note.md and more.md kept", got)
	}
	checkWords(t, db)
	synced := wordsState(t, db, queries)

	run("POST", "/api/index/build", map[string]any{})
	if got := rowids(); got != "1 more.md, 2 note.md, 3 third.md" {
		t.Fatalf("after a build: %s", got)
	}
	if built := wordsState(t, db, queries); synced != built {
		t.Fatalf("the synced folder differs from a build:\n%s\nwant\n%s", synced, built)
	}
}

// Synced words are optimized only once the segments beside the largest
// pass a twentieth of it: a large folder's small edits mostly skip the
// rewrite, and its index stays within a tenth of a fresh write's size.
func TestSyncedWordsOptimizeOnlyPastATwentieth(t *testing.T) {
	kb, dir := t.TempDir(), t.TempDir()
	cache := filepath.Join(dir, "extract")
	put := func(name, text string) {
		t.Helper()
		p := filepath.Join(kb, "d", name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p+".new", []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(p+".new", p); err != nil {
			t.Fatal(err)
		}
	}
	var b strings.Builder
	for i := range 4000 {
		fmt.Fprintf(&b, "line %d of the long file: term%d word%d about item%d and part%d\n", i, i, i*31%997, i*7%1009, i%211)
	}
	put("big.txt", b.String())
	put("small.txt", "the first small note\n")
	n := 0
	write := func(previous string) (string, WordsResult) {
		t.Helper()
		n++
		root := filepath.Join(dir, fmt.Sprint("ix", n))
		os.MkdirAll(filepath.Join(root, "d"), 0o755)
		os.WriteFile(filepath.Join(root, "d", "db.db"), nil, 0o644)
		res, err := WriteWords(t.Context(), WordsOptions{KBRoot: kb, Index: root, Cache: cache, Jobs: 1, Previous: previous})
		if err != nil {
			t.Fatal(err)
		}
		return root, res
	}
	db := func(root string) string { return filepath.Join(root, "d", "db.db") }
	live, _ := write("")
	// Odd rounds add a file, which leaves no row's terms behind; even rounds
	// edit one, whose old terms must leave db.db at once.
	whole, deferred, files := 0, 0, 2
	for round := range 40 {
		edit := round%2 == 0
		want := files - 1
		if edit {
			put("small.txt", fmt.Sprintf("small note %d with fresh%d words%d\n", round, round, round*13))
		} else {
			put(fmt.Sprintf("added%d.txt", round), fmt.Sprintf("added note %d with fresh%d words%d\n", round, round, round*17))
			want = files
			files++
		}
		synced, res := write(live)
		if res.Kept != want {
			t.Fatalf("round %d: kept %d rows, want %d", round, res.Kept, want)
		}
		fresh, _ := write("")
		if a, b := wordsState(t, db(synced), []string{"small", "term77", "item5 OR fresh3"}), wordsState(t, db(fresh), []string{"small", "term77", "item5 OR fresh3"}); a != b {
			t.Fatalf("round %d: the synced words differ from a fresh write:\n%s\nwant\n%s", round, a, b)
		}
		segs, bytes := segments(t, db(synced))
		_, fb := segments(t, db(fresh))
		if bytes > fb*11/10 {
			t.Fatalf("round %d: %d segments, %d bytes; a fresh write %d", round, segs, bytes, fb)
		}
		pages := leafPages(t, db(synced))
		var rest int64
		for _, p := range pages[1:] {
			rest += p
		}
		if rest*20 > pages[0] {
			t.Fatalf("round %d: segments of %v leaf pages: the rest pass a twentieth of the largest", round, pages)
		}
		if segs == 1 {
			whole++
		} else {
			deferred++
		}
		if edit && segs != 1 {
			t.Fatalf("round %d: an edited file's old row left %d segments, want them optimized into one", round, segs)
		}
		os.RemoveAll(fresh)
		if round > 0 {
			os.RemoveAll(live)
		}
		live = synced
	}
	if whole == 0 || deferred == 0 {
		t.Fatalf("optimized after %d syncs and not after %d: want both", whole, deferred)
	}
	t.Logf("optimized after %d of 40 syncs", whole)
}

// A sync that keeps words rows leaves the folder's db.db with
// gufi_dir2index's new tables and rows, its mode, user_version and
// application_id, and none of the previous db.db's other tables (the
// meaning phase's passages and its vec0 vector table with that table's
// shadow tables); GUFI reads its words as it reads a fresh write's; the
// previous db.db is only read; one with a tenth of its pages free, or in
// WAL mode, is not cloned.
func TestKeptWordsTakeTheNewFolderTables(t *testing.T) {
	sqlite3 := filepath.Join(gufiBin, "gufi_sqlite3")
	if _, err := os.Stat(sqlite3); err != nil || !haveGufi() {
		t.Skipf("no GUFI in %s", gufiBin)
	}
	dir := t.TempDir()
	kb, cache := filepath.Join(dir, "kb"), filepath.Join(dir, "extract")
	var long strings.Builder
	for i := range 400 {
		fmt.Fprintf(&long, "paragraph %d about the quokka, field notes %d.\n", i, i*7%13)
	}
	write(t, filepath.Join(kb, "d", "a.txt"), long.String())
	write(t, filepath.Join(kb, "d", "b.txt"), "the numbat\n")
	n := 0
	tree := func() string {
		t.Helper()
		n++
		out := filepath.Join(dir, fmt.Sprint("ix", n))
		os.MkdirAll(out, 0o755)
		if b, err := exec.Command(filepath.Join(gufiBin, "gufi_dir2index"), "-x", kb, out).CombinedOutput(); err != nil {
			t.Fatalf("gufi_dir2index: %v %s", err, b)
		}
		return filepath.Join(out, "kb")
	}
	words := func(root, previous string) WordsResult {
		t.Helper()
		res, err := WriteWords(t.Context(), WordsOptions{KBRoot: kb, Index: root, Cache: cache, Jobs: 1, Previous: previous})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	db := func(root string) string { return filepath.Join(root, "d", "db.db") }
	run := func(file, script string) {
		t.Helper()
		cmd := exec.Command(sqlite3, file)
		cmd.Stdin = strings.NewReader(script)
		if b, err := cmd.CombinedOutput(); err != nil || strings.Contains(string(b), "Error") {
			t.Fatalf("gufi_sqlite3: %v %s", err, b)
		}
	}
	dump := func(file, q string) string {
		t.Helper()
		c, err := sql.Open("sqlite", "file:"+file+"?mode=ro")
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		tx, err := c.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		s, err := queryText(tx, q)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return s
	}
	schema := func(file string) string {
		return dump(file, "SELECT type, name, tbl_name, sql FROM sqlite_master ORDER BY type, name")
	}
	tables := func(file string) []string {
		t.Helper()
		c, err := sql.Open("sqlite", "file:"+file+"?mode=ro")
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		rs, err := c.Query("SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name")
		if err != nil {
			t.Fatal(err)
		}
		defer rs.Close()
		var out []string
		for rs.Next() {
			var name string
			rs.Scan(&name)
			out = append(out, name)
		}
		if len(out) < 5 {
			t.Fatalf("gufi_dir2index made only %v", out)
		}
		return out
	}
	query := func(root string) string {
		t.Helper()
		b, err := exec.Command(filepath.Join(gufiBin, "gufi_query"), "-d", "|", "-E",
			"SELECT fname, bm25(words), snippet(words, 2, '[', ']', '…', 8) FROM words WHERE wordf MATCH 'quokka OR numbat' ORDER BY fname", root).CombinedOutput()
		if err != nil {
			t.Fatalf("gufi_query: %v %s", err, b)
		}
		return string(b)
	}

	live := tree()
	words(live, "")
	run(db(live), "CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT);\n"+
		"INSERT INTO gchunks VALUES (1, '1', 'a.txt', 0, 'paragraph', 'h1');\n"+
		"CREATE VIRTUAL TABLE gvec USING vec0(cid INTEGER PRIMARY KEY, fp384 float[384], chunk_size=8);\n"+
		"INSERT INTO gvec(cid, fp384) VALUES (1, zeroblob(1536));\n"+
		"CREATE TABLE gvecmodel (model TEXT);\nINSERT INTO gvecmodel VALUES ('m');\n"+
		"PRAGMA user_version = 3;\nPRAGMA application_id = 5;\n")
	if s := schema(db(live)); !strings.Contains(s, `"gvec_chunks"`) {
		t.Fatalf("no vec0 shadow tables in the previous db.db:\n%s", s)
	}
	before := fileSum(t, db(live))

	time.Sleep(20 * time.Millisecond)
	write(t, filepath.Join(kb, "d", "b.txt"), "the numbat, edited\n")
	synced := tree()
	run(db(synced), "PRAGMA user_version = 7;\nPRAGMA application_id = 9;\n")
	if err := os.Chmod(db(synced), 0o604); err != nil {
		t.Fatal(err)
	}
	made := filepath.Join(dir, "made.db")
	if err := copyFile(db(synced), made); err != nil {
		t.Fatal(err)
	}
	if res := words(synced, live); res.Kept != 1 {
		t.Fatalf("kept %d rows, want 1 (a.txt)", res.Kept)
	}
	if fileSum(t, db(live)) != before {
		t.Fatal("the previous db.db was written")
	}
	fresh := tree()
	words(fresh, "")

	checkWords(t, db(synced))
	// gvec's AUTOINCREMENT tables made sqlite_sequence, which no table
	// can drop; it stays, empty, for the meaning phase's gvec.
	noSequence := func(s string) string {
		var out []string
		for _, l := range strings.SplitAfter(s, "\n") {
			if !strings.Contains(l, `"sqlite_sequence"`) {
				out = append(out, l)
			}
		}
		return strings.Join(out, "")
	}
	if a, b := noSequence(schema(db(synced))), schema(db(fresh)); a != b {
		t.Fatalf("the synced db.db's schema differs from a fresh write's:\n%s\nwant\n%s", a, b)
	}
	if a := dump(db(synced), "SELECT count(*) FROM sqlite_master WHERE name = 'sqlite_sequence'"); a != "[]interface {}{1}\n" {
		t.Fatalf("the synced db.db was compacted: the meaning phase refills gvec's pages")
	}
	if a := dump(db(synced), "SELECT count(*) FROM sqlite_sequence"); a != "[]interface {}{0}\n" {
		t.Fatalf("sqlite_sequence rows left: %s", a)
	}
	for _, tb := range tables(made) {
		q := "SELECT * FROM " + sqlIdent(tb) + " ORDER BY rowid"
		if a, b := dump(db(synced), q), dump(made, q); a != b {
			t.Fatalf("%s differs from gufi_dir2index's:\n%s\nwant\n%s", tb, a, b)
		}
	}
	if a, b := dump(db(synced), "SELECT * FROM pragma_user_version, pragma_application_id"), "[]interface {}{7, 9}\n"; a != b {
		t.Fatalf("user_version, application_id %s, want %s", a, b)
	}
	if st, err := os.Stat(db(synced)); err != nil || st.Mode().Perm() != 0o604 {
		t.Fatalf("db.db mode %v %v, want 0604", st.Mode(), err)
	}
	if a, b := wordsState(t, db(synced), []string{"quokka", "numbat", "edited"}), wordsState(t, db(fresh), []string{"quokka", "numbat", "edited"}); a != b {
		t.Fatalf("the synced words differ from a fresh write:\n%s\nwant\n%s", a, b)
	}
	if a, b := query(synced), query(fresh); a != b || !strings.Contains(a, "[numbat]") {
		t.Fatalf("gufi_query on the synced index:\n%s\nwant\n%s", a, b)
	}
	left := func(root string) {
		t.Helper()
		for _, f := range []string{".keep", ".compact"} {
			if _, err := os.Stat(db(root) + f); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("%s was left: %v", f, err)
			}
		}
	}
	left(synced)

	// A previous db.db with more than a tenth of its pages free: the rows
	// kept, the file compacted.
	run(db(synced), "CREATE TABLE junk (b BLOB);\nINSERT INTO junk VALUES (zeroblob(400000));\nDROP TABLE junk;\n")
	if a := dump(db(synced), "PRAGMA freelist_count"); a == "[]interface {}{0}\n" {
		t.Fatal("no free pages to compact")
	}
	write(t, filepath.Join(kb, "d", "b.txt"), "the numbat, edited again\n")
	loose := tree()
	run(db(loose), "PRAGMA user_version = 7;\nPRAGMA application_id = 9;\n")
	if err := os.Chmod(db(loose), 0o604); err != nil {
		t.Fatal(err)
	}
	if res := words(loose, synced); res.Kept != 1 {
		t.Fatalf("from a db.db with free pages: kept %d rows, want 1", res.Kept)
	}
	fresh2 := tree()
	words(fresh2, "")
	checkWords(t, db(loose))
	if a := dump(db(loose), "PRAGMA freelist_count"); a != "[]interface {}{0}\n" {
		t.Fatalf("not compacted: %s free pages", a)
	}
	if a, b := schema(db(loose)), schema(db(fresh2)); a != b {
		t.Fatalf("the compacted db.db's schema differs from a fresh write's:\n%s\nwant\n%s", a, b)
	}
	if a, b := dump(db(loose), "SELECT * FROM pragma_user_version, pragma_application_id"), "[]interface {}{7, 9}\n"; a != b {
		t.Fatalf("compacted: user_version, application_id %s, want %s", a, b)
	}
	if st, err := os.Stat(db(loose)); err != nil || st.Mode().Perm() != 0o604 {
		t.Fatalf("compacted: db.db mode %v %v, want 0604", st.Mode(), err)
	}
	if a, b := wordsState(t, db(loose), []string{"quokka", "numbat", "again"}), wordsState(t, db(fresh2), []string{"quokka", "numbat", "again"}); a != b {
		t.Fatalf("the compacted words differ from a fresh write:\n%s\nwant\n%s", a, b)
	}
	if a, b := query(loose), query(fresh2); a != b || !strings.Contains(a, "again") {
		t.Fatalf("gufi_query on the compacted index:\n%s\nwant\n%s", a, b)
	}
	left(loose)

	// A previous db.db in WAL mode: written whole.
	run(db(loose), "PRAGMA journal_mode = WAL;\n")
	write(t, filepath.Join(kb, "d", "b.txt"), "the numbat, edited twice\n")
	wal := tree()
	if res := words(wal, loose); res.Kept != 0 {
		t.Fatalf("from a WAL db.db: kept %d rows, want 0", res.Kept)
	}
	checkWords(t, db(wal))
}
