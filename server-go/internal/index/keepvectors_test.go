//go:build unix

package index

import (
	"crypto/sha1"
	"database/sql"
	"encoding/binary"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
)

// paperOn is a text of more than four passages.
func paperOn(topic string) string {
	var b strings.Builder
	for i := range 90 {
		fmt.Fprintf(&b, "Sentence %d of the paper on the %s, which says where the %s lives. ", i, topic, topic)
	}
	return b.String()
}

// bulkOf is n distinct words that aren't prose, so they have no passages:
// beside them a sync's few changed rows stay under a twentieth of the
// folder's words index, and the sync doesn't optimize it.
func bulkOf(prefix string, n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "%s%05d ", prefix, i)
	}
	return b.String()
}

// segmentsOf is the words index's largest segment and the rest, in pages.
func segmentsOf(t *testing.T, file string) (big, rest int64) {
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
	if big, rest, err = segmentPages(tx); err != nil {
		t.Fatal(err)
	}
	return big, rest
}

// vectorOf is a vector that differs for each h.
func vectorOf(h string) []byte {
	s := sha1.Sum([]byte(h))
	b := make([]byte, 384*4)
	for i := range 384 {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(float32(int(s[i%20])-128)/128+float32(i)/1000))
	}
	return b
}

// readOnly is q's rows in file, each blob past 64 bytes by its sha1.
func readOnly(t *testing.T, file, q string) string {
	t.Helper()
	c, err := sql.Open("sqlite", "file:"+file+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	rs, err := c.Query(q)
	if err != nil {
		return "error: " + err.Error() + "\n"
	}
	defer rs.Close()
	cols, _ := rs.Columns()
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	var b strings.Builder
	for rs.Next() {
		if err := rs.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		for i, v := range vals {
			if x, ok := v.([]byte); ok && len(x) > 64 {
				vals[i] = fmt.Sprintf("sha1 %x", sha1.Sum(x))
			}
		}
		fmt.Fprintf(&b, "%#v\n", vals)
	}
	if err := rs.Err(); err != nil {
		return "error: " + err.Error() + "\n"
	}
	return b.String()
}

func schemaOf(t *testing.T, file string) string {
	return readOnly(t, file, "SELECT type, name, tbl_name, sql FROM sqlite_master ORDER BY type, name")
}

// withoutVectors is a schema dump less its passage and vector tables, and
// sqlite_sequence, which SQLite keeps once gvec's tables are dropped.
func withoutVectors(s string) string {
	var out []string
	for _, l := range strings.SplitAfter(s, "\n") {
		if !strings.Contains(l, `"gvec`) && !strings.Contains(l, `"gchunks"`) && !strings.Contains(l, `"sqlite_sequence"`) && !strings.Contains(l, "sqlite_autoindex_gvec") {
			out = append(out, l)
		}
	}
	return strings.Join(out, "")
}

// passagesState is a db.db's passages and vectors: their schema rows,
// gchunks, gvecmodel, gvec's shadow tables (each vector chunk by its sha1)
// and their sqlite_sequence rows.
func passagesState(t *testing.T, file string) string {
	t.Helper()
	var b strings.Builder
	for _, q := range []string{
		`SELECT type, name, tbl_name, sql FROM sqlite_master WHERE name IN ('gvec', 'gchunks', 'gvecmodel') OR name LIKE 'gvec\_%' ESCAPE '\' OR name LIKE 'sqlite_autoindex_gvec%' ORDER BY name`,
		"SELECT * FROM gchunks ORDER BY cid",
		"SELECT * FROM gvecmodel",
		"SELECT * FROM gvec_info ORDER BY key",
		"SELECT chunk_id, size, validity, rowids FROM gvec_chunks ORDER BY chunk_id",
		"SELECT rowid, id, chunk_id, chunk_offset FROM gvec_rowids ORDER BY rowid",
		"SELECT rowid, vectors FROM gvec_vector_chunks00 ORDER BY rowid",
		`SELECT name, seq FROM sqlite_sequence WHERE name LIKE 'gvec%' ORDER BY name`,
	} {
		s := readOnly(t, file, q)
		if strings.HasPrefix(s, "error: ") {
			s = "none\n"
		}
		b.WriteString(s)
	}
	return b.String()
}

// passageTables is file's passage and vector tables.
func passageTables(t *testing.T, file string) string {
	t.Helper()
	return readOnly(t, file, `SELECT name FROM sqlite_master WHERE name IN ('gvec', 'gchunks', 'gvecmodel') OR name LIKE 'gvec\_%' ESCAPE '\' ORDER BY name`)
}

func TestKeptWordsKeepTheVectorTables(t *testing.T) {
	sqlite3 := filepath.Join(gufiBin, "gufi_sqlite3")
	if _, err := os.Stat(sqlite3); err != nil || !haveGufi() {
		t.Skipf("no GUFI in %s", gufiBin)
	}
	dir := t.TempDir()
	kb, cache := filepath.Join(dir, "kb"), filepath.Join(dir, "extract")
	write(t, filepath.Join(kb, "d", "a.txt"), paperOn("quokka"))
	write(t, filepath.Join(kb, "d", "b.txt"), "the numbat\n")
	write(t, filepath.Join(kb, "d", "bulk.txt"), bulkOf("zq", 20000))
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
	words := func(root, previous string, keep bool) WordsResult {
		t.Helper()
		res, err := WriteWords(t.Context(), WordsOptions{KBRoot: kb, Index: root, Cache: cache, Jobs: 1, Previous: previous, KeepVectors: keep})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	db := func(root string) string { return filepath.Join(root, "d", "db.db") }
	run := func(file, script string) string {
		t.Helper()
		cmd := exec.Command(sqlite3, file)
		cmd.Stdin = strings.NewReader(script)
		b, err := cmd.CombinedOutput()
		if err != nil || strings.Contains(string(b), "Error") {
			t.Fatalf("gufi_sqlite3: %v %s", err, b)
		}
		return string(b)
	}
	vectors := func(file string) {
		t.Helper()
		var s strings.Builder
		s.WriteString("CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT);\n" +
			"CREATE VIRTUAL TABLE gvec USING vec0(cid INTEGER PRIMARY KEY, fp384 float[384], chunk_size=8);\n" +
			"CREATE TABLE gvecmodel (model TEXT);\nINSERT INTO gvecmodel VALUES ('m');\n")
		for cid := 1; cid <= 3; cid++ {
			fmt.Fprintf(&s, "INSERT INTO gchunks VALUES (%d, '1', 'a.txt', %d, 'passage %d', 'h%d');\n", cid, cid-1, cid, cid)
			fmt.Fprintf(&s, "INSERT INTO gvec(cid, fp384) VALUES (%d, X'%x');\n", cid, vectorOf(fmt.Sprint(cid)))
		}
		run(file, s.String())
	}
	// gufi_sqlite3 reads gvec through vec0: each vector is its own nearest.
	nearest := func(file string) string {
		t.Helper()
		return run(file, "SELECT cid FROM gvec WHERE fp384 MATCH (SELECT fp384 FROM gvec WHERE cid = 2) ORDER BY distance LIMIT 3;\n")
	}
	queries := []string{"quokka", "numbat", "edited", "again"}

	live := tree()
	words(live, "", false)
	vectors(db(live))
	want := passagesState(t, db(live))
	if !strings.Contains(want, `"gvec_rowids"`) {
		t.Fatalf("no vec0 shadow tables in the previous db.db:\n%s", want)
	}
	near := nearest(db(live))
	if !strings.HasPrefix(strings.TrimSpace(near), "2") {
		t.Fatalf("the nearest to cid 2: %q", near)
	}

	time.Sleep(20 * time.Millisecond)
	write(t, filepath.Join(kb, "d", "b.txt"), "the numbat, edited\n")
	synced := tree()
	if res := words(synced, live, true); res.Kept != 2 {
		t.Fatalf("kept %d rows, want 2 (a.txt, bulk.txt)", res.Kept)
	}
	fresh := tree()
	words(fresh, "", false)
	checkWords(t, db(synced))
	if a := passagesState(t, db(synced)); a != want {
		t.Fatalf("the kept passages and vectors differ from the previous ones:\n%s\nwant\n%s", a, want)
	}
	if a := nearest(db(synced)); a != near {
		t.Fatalf("gufi_sqlite3 on the kept gvec: %q, want %q", a, near)
	}
	if a, b := withoutVectors(schemaOf(t, db(synced))), schemaOf(t, db(fresh)); a != b {
		t.Fatalf("the rest of the synced db.db's schema differs from a fresh write's:\n%s\nwant\n%s", a, b)
	}
	if a, b := wordsState(t, db(synced), queries), wordsState(t, db(fresh), queries); a != b {
		t.Fatalf("the synced words differ from a fresh write:\n%s\nwant\n%s", a, b)
	}

	// Without KeepVectors, nothing of them stays.
	write(t, filepath.Join(kb, "d", "b.txt"), "the numbat, edited once more\n")
	plain := tree()
	if res := words(plain, synced, false); res.Kept != 2 {
		t.Fatalf("not keeping vectors: kept %d rows, want 2", res.Kept)
	}
	if a := passageTables(t, db(plain)); a != "" {
		t.Fatalf("not keeping vectors: %s left", a)
	}

	// A previous db.db with more than a tenth of its pages free: compacted,
	// which vec0's table cannot be, so the meaning phase writes it whole.
	run(db(synced), "CREATE TABLE junk (b BLOB);\nINSERT INTO junk VALUES (zeroblob(400000));\nDROP TABLE junk;\n")
	write(t, filepath.Join(kb, "d", "b.txt"), "the numbat, edited again\n")
	loose := tree()
	if res := words(loose, synced, true); res.Kept != 2 {
		t.Fatalf("from a db.db with free pages: kept %d rows, want 2", res.Kept)
	}
	fresh2 := tree()
	words(fresh2, "", false)
	checkWords(t, db(loose))
	if a := readOnly(t, db(loose), "PRAGMA freelist_count"); a != "[]interface {}{0}\n" {
		t.Fatalf("not compacted: %s free pages", a)
	}
	if a, b := schemaOf(t, db(loose)), schemaOf(t, db(fresh2)); a != b {
		t.Fatalf("the compacted db.db's schema differs from a fresh write's:\n%s\nwant\n%s", a, b)
	}
	if a, b := wordsState(t, db(loose), queries), wordsState(t, db(fresh2), queries); a != b {
		t.Fatalf("the compacted words differ from a fresh write:\n%s\nwant\n%s", a, b)
	}

	// dropVectorTables: every folder's, or the top one's alone.
	vectors(filepath.Join(synced, "db.db"))
	before := wordsState(t, db(synced), queries)
	if err := dropVectorTables(synced, true); err != nil {
		t.Fatal(err)
	}
	if a := passageTables(t, filepath.Join(synced, "db.db")); a != "" {
		t.Fatalf("the top folder's %s were left", a)
	}
	if a := passagesState(t, db(synced)); a != want {
		t.Fatalf("with noRecurse, a folder below lost its vectors:\n%s", a)
	}
	vectors(filepath.Join(synced, "db.db"))
	if err := dropVectorTables(synced, false); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{filepath.Join(synced, "db.db"), db(synced)} {
		if a := passageTables(t, f); a != "" {
			t.Fatalf("%s: %s were left", f, a)
		}
		if a := readOnly(t, f, "PRAGMA integrity_check"); a != `[]interface {}{"ok"}`+"\n" {
			t.Fatalf("%s: %s", f, a)
		}
		if a := readOnly(t, f, "SELECT count(*) FROM sqlite_sequence"); a != "[]interface {}{0}\n" {
			t.Fatalf("%s: sqlite_sequence rows left: %s", f, a)
		}
	}
	if a, b := withoutVectors(schemaOf(t, db(synced))), schemaOf(t, db(fresh)); a != b {
		t.Fatalf("with its vectors dropped, the schema differs from a fresh write's:\n%s\nwant\n%s", a, b)
	}
	if a := wordsState(t, db(synced), queries); a != before {
		t.Fatalf("dropping the vectors changed the words:\n%s\nwant\n%s", a, before)
	}
	run(db(synced), "SELECT count(*) FROM words;\n")

	// New rows past a twentieth of the words index: the sync optimizes it,
	// which writes the new segment before freeing the old ones. The kept
	// vectors go first, as without KeepVectors, so the new segment can take
	// their pages, and the meaning phase writes them whole. Their pages are
	// counted as ones it fills again, so the clone isn't compacted for them.
	// The sync's own rows were written while the vectors stood, so the file
	// can be that much longer than without KeepVectors, those pages free.
	vectors(db(synced))
	var more strings.Builder
	for cid := 4; cid <= 600; cid++ {
		fmt.Fprintf(&more, "INSERT INTO gvec(cid, fp384) VALUES (%d, X'%x');\n", cid, vectorOf(fmt.Sprint(cid)))
	}
	run(db(synced), more.String())
	write(t, filepath.Join(kb, "d", "c.txt"), bulkOf("yq", 6000))
	grown, plainGrown, fresh3 := tree(), tree(), tree()
	if res := words(grown, synced, true); res.Kept != 2 {
		t.Fatalf("optimizing: kept %d rows, want 2", res.Kept)
	}
	words(plainGrown, synced, false)
	words(fresh3, "", false)
	checkWords(t, db(grown))
	if a := passageTables(t, db(grown)); a != "" {
		t.Fatalf("optimizing: %s were kept", a)
	}
	if big, rest := segmentsOf(t, db(grown)); rest != 0 || big == 0 {
		t.Fatalf("optimizing: the words are not one segment (%d pages, %d beside)", big, rest)
	}
	if a, b := schemaOf(t, db(grown)), schemaOf(t, db(plainGrown)); a != b {
		t.Fatalf("optimizing: the schema differs from a sync that kept no vectors:\n%s\nwant\n%s", a, b)
	}
	if a, b := withoutVectors(schemaOf(t, db(grown))), schemaOf(t, db(fresh3)); a != b {
		t.Fatalf("optimizing: the schema differs from a fresh write's:\n%s\nwant\n%s", a, b)
	}
	if a, b := wordsState(t, db(grown), queries), wordsState(t, db(fresh3), queries); a != b {
		t.Fatalf("optimizing: the words differ from a fresh write:\n%s\nwant\n%s", a, b)
	}
	used := func(file string) string {
		return readOnly(t, file, "SELECT (SELECT page_count FROM pragma_page_count) - (SELECT freelist_count FROM pragma_freelist_count)")
	}
	if a, b := used(db(grown)), used(db(plainGrown)); a != b {
		t.Fatalf("optimizing: %s pages used, a sync that kept no vectors %s", a, b)
	}
	if a := readOnly(t, db(grown), "SELECT freelist_count > 0 FROM pragma_freelist_count"); a != "[]interface {}{1}\n" {
		t.Fatalf("optimizing: compacted, though the meaning phase fills the vectors' pages again")
	}
}

// vectorRig is an embedderFixture whose gufi_sqlite3 keeps each script it
// runs in scripts, and whose embedder adds its arguments to args.
type vectorRig struct{ scripts, args string }

func vectorFixture(t *testing.T) (*fixture, func() []int, *vectorRig) {
	t.Helper()
	f, started := embedderFixture(t)
	dir := t.TempDir()
	r := &vectorRig{scripts: filepath.Join(dir, "scripts"), args: filepath.Join(dir, "args")}
	bin := filepath.Join(dir, "gufi", "bin")
	for _, d := range []string{r.scripts, bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(gufi.LibDir(gufiBin)); err == nil {
		os.Symlink(gufi.LibDir(gufiBin), gufi.LibDir(bin))
	}
	tools, err := os.ReadDir(gufiBin)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range tools {
		if e.Name() != "gufi_sqlite3" {
			os.Symlink(filepath.Join(gufiBin, e.Name()), filepath.Join(bin, e.Name()))
		}
	}
	sqlite3 := filepath.Join(bin, "gufi_sqlite3")
	write(t, sqlite3, "#!/bin/sh\nf=$(mktemp '"+r.scripts+"/s.XXXXXX') || exit 1\ncat > \"$f\"\nexec '"+filepath.Join(gufiBin, "gufi_sqlite3")+"' \"$@\" < \"$f\"\n")
	embedder := filepath.Join(dir, "embed")
	write(t, embedder, "#!/bin/sh\necho \"$*\" >> '"+r.args+"'\nexec '"+os.Getenv("STUDIO_EMBED_BIN")+"' \"$@\"\n")
	for _, s := range []string{sqlite3, embedder} {
		os.Chmod(s, 0o755)
	}
	f.ix.P.GufiBin = bin
	t.Setenv("STUDIO_EMBED_BIN", embedder)
	return f, started, r
}

// vectorScripts is the gufi_sqlite3 scripts that wrote vectors since the
// last call.
func (r *vectorRig) vectorScripts(t *testing.T) []string {
	t.Helper()
	var out []string
	es, _ := os.ReadDir(r.scripts)
	for _, e := range es {
		p := filepath.Join(r.scripts, e.Name())
		b, _ := os.ReadFile(p)
		if strings.Contains(string(b), "d.gvec") {
			out = append(out, string(b))
		}
		os.Remove(p)
	}
	return out
}

// lastArgs is the last embedder's arguments.
func (r *vectorRig) lastArgs() string {
	b, _ := os.ReadFile(r.args)
	l := strings.Split(strings.TrimSpace(string(b)), "\n")
	return l[len(l)-1]
}

// fillCache gives the embedding cache a vector for each passage in the
// index, as the fixture's model embeds none.
func fillCache(t *testing.T, f *fixture) {
	t.Helper()
	c, err := embed.OpenCache(f.ix.P.EmbedCache)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	n := 0
	err = filepath.WalkDir(f.ix.P.GufiIndex, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.Name() != "db.db" {
			return err
		}
		var hs []string
		if s := readOnly(t, p, "SELECT h FROM gchunks"); !strings.HasPrefix(s, "error: ") {
			for _, l := range strings.Split(strings.TrimSpace(s), "\n") {
				if l != "" {
					hs = append(hs, strings.TrimSuffix(strings.TrimPrefix(l, `[]interface {}{"`), `"}`))
				}
			}
		}
		for _, h := range hs {
			if _, err := c.Exec("INSERT OR IGNORE INTO emb (h, v) VALUES (?, ?)", h, vectorOf(h)); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	if err != nil || n == 0 {
		t.Fatalf("filled %d: %v", n, err)
	}
}

func TestASyncUpdatesTheVectorsItKept(t *testing.T) {
	f, started, r := vectorFixture(t)
	alpha := filepath.Join(f.kb, "alpha")
	for i, topic := range []string{"bilby", "bandicoot", "numbat", "quoll", "dunnart", "potoroo"} {
		write(t, filepath.Join(alpha, fmt.Sprintf("p%d.txt", i)), paperOn(topic))
	}
	// Enough unchanged text at the top that a sync there keeps its words,
	// and passages enough (25) that one setting eight vectors sets them in
	// place.
	for i, topic := range []string{"echidna", "platypus", "kowari", "mulgara", "ningaui", "antechinus"} {
		write(t, filepath.Join(f.kb, fmt.Sprintf("t%d.txt", i)), paperOn(topic))
	}
	write(t, filepath.Join(alpha, "bulk.txt"), bulkOf("zq", 40000))
	write(t, filepath.Join(f.kb, "bulk.txt"), bulkOf("zq", 40000))
	alphaDB, topDB := filepath.Join(f.ix.P.GufiIndex, "alpha", "db.db"), filepath.Join(f.ix.P.GufiIndex, "db.db")
	build := func(what string) string {
		t.Helper()
		if j := f.finished(mustBuild(t, f.ix).ID); j.State != "done" || phaseStates(j) != allDone {
			t.Fatalf("%s: build %s %v: %s", what, j.State, j.Error, phaseStates(j))
		}
		if a := r.lastArgs(); strings.Contains(a, "--previous-vectors") {
			t.Fatalf("%s: a build's embedder had --previous-vectors: %s", what, a)
		}
		r.vectorScripts(t)
		return passagesState(t, alphaDB) + passagesState(t, topDB)
	}
	sync := func(rel, what string) string {
		t.Helper()
		j, err := f.ix.Enqueue(rel)
		if err != nil {
			t.Fatal(err)
		}
		if j = f.finished(j.ID); j.State != "done" || phaseStates(j) != allDone {
			t.Fatalf("%s: sync %s %v: %s", what, j.State, j.Error, phaseStates(j))
		}
		if a := r.lastArgs(); !strings.Contains(a, "--previous-vectors") {
			t.Fatalf("%s: the sync's embedder lacked --previous-vectors: %s", what, a)
		}
		return passagesState(t, alphaDB) + passagesState(t, topDB)
	}
	build("first")
	fillCache(t, f)
	whole := build("with the cache filled")
	vectors, passages := readOnly(t, alphaDB, "SELECT count(*) FROM gvec_rowids"), readOnly(t, alphaDB, "SELECT count(*) FROM gchunks")
	if vectors != passages || vectors != "[]interface {}{25}\n" {
		t.Fatalf("%s vectors for %s passages, want 25 (4 a paper, 1 for the note)", vectors, passages)
	}

	// A paper replaced by a copy: its passages' inode changes in place, and
	// no vector is written.
	p0 := filepath.Join(alpha, "p0.txt")
	text, _ := os.ReadFile(p0)
	write(t, p0+".new", string(text))
	if err := os.Rename(p0+".new", p0); err != nil {
		t.Fatal(err)
	}
	got := sync("alpha", "a new inode")
	if got == whole {
		t.Fatal("a new inode: gchunks kept the old one")
	}
	if s := r.vectorScripts(t); len(s) != 0 {
		t.Fatalf("a new inode: %d scripts wrote vectors:\n%s", len(s), s[0])
	}
	if want := build("after a new inode"); got != want {
		t.Fatalf("a new inode: the synced passages and vectors differ from a build's:\n%s\nwant\n%s", got, want)
	}

	// Two papers' texts swapped in their files, in a folder and at the
	// top: eight vectors updated in place, by one script.
	for _, c := range []struct{ rel, a, b string }{{"alpha", "alpha/p1.txt", "alpha/p2.txt"}, {"", "t0.txt", "t1.txt"}} {
		pa, pb := filepath.Join(f.kb, c.a), filepath.Join(f.kb, c.b)
		ta, _ := os.ReadFile(pa)
		tb, _ := os.ReadFile(pb)
		time.Sleep(20 * time.Millisecond)
		write(t, pa, string(tb))
		write(t, pb, string(ta))
		got := sync(c.rel, c.rel+": texts swapped")
		s := r.vectorScripts(t)
		if len(s) != 1 || strings.Count(s[0], "UPDATE d.gvec SET fp384") != 8 || strings.Contains(s[0], "CREATE VIRTUAL TABLE") {
			t.Fatalf("%q: texts swapped: %d scripts wrote vectors, want 1 of 8 updates:\n%s", c.rel, len(s), s)
		}
		if want := build(c.rel + ": after the swap"); got != want {
			t.Fatalf("%q: texts swapped: the synced passages and vectors differ from a build's:\n%s\nwant\n%s", c.rel, got, want)
		}
	}

	// The model gone while the sync reads the text: the meaning phase skips,
	// and no vector is left beside the new words.
	write(t, filepath.Join(alpha, "p3.txt"), paperOn("wombat"))
	held, _ := heldSync(t, f, started, "alpha")
	if err := os.Remove(f.ix.P.EmbedModel); err != nil {
		t.Fatal(err)
	}
	os.Remove(f.ix.holdFile)
	j := f.finished(held.ID)
	if want := "names:done documents:done text:done meaning:skipped"; j.State != "done" || phaseStates(j) != want {
		t.Fatalf("model gone: %s %v: %s", j.State, j.Error, phaseStates(j))
	}
	if a := passageTables(t, alphaDB); a != "" {
		t.Fatalf("model gone: %s were left", a)
	}
	if a := readOnly(t, alphaDB, "PRAGMA integrity_check"); a != `[]interface {}{"ok"}`+"\n" {
		t.Fatalf("model gone: %s", a)
	}
	synced := schemaOf(t, alphaDB)
	if j := f.finished(mustBuild(t, f.ix).ID); j.State != "done" || phaseStates(j) != "names:done documents:done text:done meaning:skipped" {
		t.Fatalf("model gone: build %s %v: %s", j.State, j.Error, phaseStates(j))
	}
	if a, b := withoutVectors(synced), schemaOf(t, alphaDB); a != b {
		t.Fatalf("model gone: the synced schema differs from a build's:\n%s\nwant\n%s", a, b)
	}
}
