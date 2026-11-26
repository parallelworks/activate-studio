package embed

import (
	"crypto/sha1"
	"database/sql"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/pytext"
)

func gufiSqlite3(t *testing.T) string {
	t.Helper()
	bin := os.Getenv("STUDIO_GUFI_BIN")
	if bin == "" {
		bin = "/opt/gufi/bin"
	}
	f := filepath.Join(bin, "gufi_sqlite3")
	if _, err := os.Stat(f); err != nil {
		t.Skip("needs gufi_sqlite3")
	}
	return f
}

type doc struct{ ino, name, text string }

// paper is a text of more than four passages.
func paper(topic string) string {
	var b strings.Builder
	for i := range 90 {
		fmt.Fprintf(&b, "Sentence %d of the paper on the %s, which says where the %s lives. ", i, topic, topic)
	}
	return b.String()
}

func execAll(t *testing.T, db string, qs ...string) {
	t.Helper()
	c, err := sql.Open("sqlite", db)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetMaxOpenConns(1)
	for _, q := range qs {
		if _, err := c.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

// folder is an index of one db.db whose words are docs.
func folder(t *testing.T, docs []doc) string {
	t.Helper()
	root := t.TempDir()
	execAll(t, filepath.Join(root, "db.db"), "CREATE TABLE words (tinode TEXT, fname TEXT, wordf TEXT)")
	setWords(t, root, docs)
	return root
}

func setWords(t *testing.T, root string, docs []doc) {
	t.Helper()
	qs := []string{"DELETE FROM words"}
	for _, d := range docs {
		qs = append(qs, fmt.Sprintf("INSERT INTO words VALUES (%s, %s, %s)", sqlStr(d.ino), sqlStr(d.name), sqlStr(d.text)))
	}
	execAll(t, filepath.Join(root, "db.db"), qs...)
}

// vector is a passage's stand-in vector, from its hash.
func vector(h string) []byte {
	s := sha1.Sum([]byte(h))
	b := make([]byte, 384*4)
	for i := range 384 {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(float32(int(s[i%20])-128)/128+float32(i)/1000))
	}
	return b
}

// hashes is the cache keys of docs' passages.
func hashes(docs []doc) []string {
	var out []string
	for _, d := range docs {
		for _, c := range Chunk(indexText(d.text), 4) {
			if pytext.Strip(c) != "" {
				out = append(out, ChunkHash(LembedModel, c))
			}
		}
	}
	return out
}

// fill puts a vector for each of docs' passages in the cache.
func fill(t *testing.T, cache string, docs []doc) {
	t.Helper()
	c, err := OpenCache(cache)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var rows [][2]any
	for _, h := range hashes(docs) {
		rows = append(rows, [2]any{h, vector(h)})
	}
	if err := insertRows(c, rows); err != nil {
		t.Fatal(err)
	}
}

// runPass is a sync's pass over root's db.db: nothing to embed where the
// cache has every passage, and an embedding fails where it does not.
func runPass(t *testing.T, root, cache, sqlite3 string, previous bool) (PassResult, string) {
	t.Helper()
	var out strings.Builder
	res, err := Pass(t.Context(), PassOptions{Index: root, NoRecurse: true, Backend: "lembed", Model: "/nonexistent.gguf",
		GufiSqlite3: sqlite3, Cache: cache, Scratch: t.TempDir(), Out: &out, Err: &out, Jobs: 2, MaxChunks: 4, PreviousVectors: previous})
	if err != nil {
		t.Fatal(err)
	}
	return res, out.String()
}

// vectorState is a db.db's passages and vectors, to compare: their schema
// rows, gchunks, gvecmodel, gvec's shadow tables (each vector chunk by its
// sha1) and their sqlite_sequence rows.
func vectorState(t *testing.T, db string) string {
	t.Helper()
	c, err := sql.Open("sqlite", "file:"+db+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var b strings.Builder
	dump := func(q string) {
		rs, err := c.Query(q)
		if err != nil {
			fmt.Fprintf(&b, "no such table\n")
			return
		}
		defer rs.Close()
		cols, _ := rs.Columns()
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		for rs.Next() {
			rs.Scan(ptrs...)
			for i, v := range vals {
				if x, ok := v.([]byte); ok && len(x) > 64 {
					vals[i] = fmt.Sprintf("sha1 %x", sha1.Sum(x))
				}
			}
			fmt.Fprintf(&b, "%v\n", vals)
		}
	}
	dump(`SELECT type, name, tbl_name, sql FROM sqlite_master WHERE name IN ('gvec', 'gchunks', 'gvecmodel') OR name LIKE 'gvec\_%' ESCAPE '\' OR name LIKE 'sqlite_autoindex_gvec%' ORDER BY name`)
	dump("SELECT * FROM gchunks ORDER BY cid")
	dump("SELECT * FROM gvecmodel")
	dump("SELECT * FROM gvec_info ORDER BY key")
	dump("SELECT chunk_id, size, validity, rowids FROM gvec_chunks ORDER BY chunk_id")
	dump("SELECT rowid, id, chunk_id, chunk_offset FROM gvec_rowids ORDER BY rowid")
	dump("SELECT rowid, vectors FROM gvec_vector_chunks00 ORDER BY rowid")
	// SQLite keeps sqlite_sequence, empty, once its tables are dropped.
	var seq int
	if c.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'sqlite_sequence'").Scan(&seq); seq > 0 {
		dump("SELECT name, seq FROM sqlite_sequence WHERE name LIKE 'gvec%' ORDER BY name")
	}
	return b.String()
}

// vectorTables is db's vector tables.
func vectorTables(t *testing.T, db string) []string {
	t.Helper()
	c, err := sql.Open("sqlite", "file:"+db+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	rs, err := c.Query(`SELECT name FROM sqlite_master WHERE name IN ('gvec', 'gvecmodel') OR name LIKE 'gvec\_%' ESCAPE '\'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	var out []string
	for rs.Next() {
		var n string
		rs.Scan(&n)
		out = append(out, n)
	}
	return out
}

func db(root string) string { return filepath.Join(root, "db.db") }

func gufiRun(t *testing.T, sqlite3, root, cache string, script ...string) {
	t.Helper()
	cmd := exec.Command(sqlite3)
	cmd.Stdin = strings.NewReader(fmt.Sprintf("ATTACH %s AS d;\nATTACH %s AS c;\n", sqlStr(db(root)), sqlStr(cache)) + strings.Join(script, "\n") + "\n")
	if b, err := cmd.CombinedOutput(); err != nil || strings.Contains(string(b), "Error") {
		t.Fatalf("gufi_sqlite3: %v %s", err, b)
	}
}

var shelf = []doc{{"11", "a.txt", paper("quokka")}, {"12", "b.txt", paper("numbat")}, {"13", "c.txt", paper("bilby")}, {"14", "d.txt", paper("dingo")}}

// built is a folder of docs written by a whole pass, as a build writes it.
func built(t *testing.T, sqlite3, cache string, docs []doc) string {
	t.Helper()
	root := folder(t, docs)
	if res, out := runPass(t, root, cache, sqlite3, false); res.Errors > 0 || res.Tables != 1 {
		t.Fatalf("build: %+v\n%s", res, out)
	}
	return root
}

func TestASyncUpdatesItsVectorsInPlace(t *testing.T) {
	sqlite3 := gufiSqlite3(t)
	cache := filepath.Join(t.TempDir(), "cache.db")
	now := slices.Clone(shelf)
	now[1].ino = "22"
	now[2].text = paper("bandicoot")
	fill(t, cache, shelf)
	fill(t, cache, now)
	synced := built(t, sqlite3, cache, shelf)
	if n := len(hashes(shelf)); n != 16 || len(hashes(now)) != n {
		t.Fatalf("%d passages, want 4 a paper", n)
	}
	setWords(t, synced, now)
	res, out := runPass(t, synced, cache, sqlite3, true)
	if res.Errors > 0 || res.Updated != 1 || !strings.Contains(out, "updated in place: 1 directory tables, 4 vectors") {
		t.Fatalf("%+v\n%s", res, out)
	}
	if a, b := vectorState(t, db(synced)), vectorState(t, db(built(t, sqlite3, cache, now))); a != b {
		t.Fatalf("updated in place:\n%s\nwant a whole write's\n%s", a, b)
	}
	// A file that only moved: gchunks alone, no gufi_sqlite3.
	again := slices.Clone(now)
	again[0].ino = "31"
	setWords(t, synced, again)
	res, out = runPass(t, synced, cache, "/nonexistent", true)
	if res.Errors > 0 || res.Updated != 1 || !strings.Contains(out, "updated in place: 1 directory tables, 0 vectors") {
		t.Fatalf("inode only: %+v\n%s", res, out)
	}
	if a, b := vectorState(t, db(synced)), vectorState(t, db(built(t, sqlite3, cache, again))); a != b {
		t.Fatalf("inode only:\n%s\nwant a whole write's\n%s", a, b)
	}
	// A passage changed past what is embedded of it: the same hash, new
	// text in gchunks.
	tail := slices.Clone(again)
	b := []byte(tail[3].text)
	b[850] = 'X'
	tail[3].text = string(b)
	if !slices.Equal(hashes(tail), hashes(again)) {
		t.Fatal("the tail change changed a hash")
	}
	setWords(t, synced, tail)
	res, out = runPass(t, synced, cache, "/nonexistent", true)
	if res.Errors > 0 || res.Updated != 1 || !strings.Contains(out, "updated in place: 1 directory tables, 0 vectors") {
		t.Fatalf("tail only: %+v\n%s", res, out)
	}
	if a, b := vectorState(t, db(synced)), vectorState(t, db(built(t, sqlite3, cache, tail))); a != b || !strings.Contains(a, "where tXe dingo") {
		t.Fatalf("tail only:\n%s\nwant a whole write's\n%s", a, b)
	}
}

func TestASyncWritesVectorsWholeWhereTheKeptOnesDiffer(t *testing.T) {
	sqlite3 := gufiSqlite3(t)
	cache := filepath.Join(t.TempDir(), "cache.db")
	more := append(slices.Clone(shelf), doc{"15", "e.txt", paper("wombat")})
	fill(t, cache, more)
	for _, c := range []struct {
		name   string
		end    []doc
		change func(root string)
	}{
		{"a file added", more, nil},
		{"a file gone", shelf[:3], nil},
		{"another model", shelf, func(root string) { execAll(t, db(root), "UPDATE gvecmodel SET model = 'other'") }},
		{"two models", shelf, func(root string) { execAll(t, db(root), "INSERT INTO gvecmodel VALUES ('other')") }},
		{"a vector missing", shelf, func(root string) { gufiRun(t, sqlite3, root, cache, "DELETE FROM d.gvec WHERE cid = 3;") }},
		{"a passage missing", shelf, func(root string) { execAll(t, db(root), "DELETE FROM gchunks WHERE cid = 3") }},
		{"vec0's own chunk size", shelf, func(root string) {
			gufiRun(t, sqlite3, root, cache, "DROP TABLE d.gvec;", "CREATE VIRTUAL TABLE d.gvec USING vec0(cid INTEGER PRIMARY KEY, fp384 float[384]);",
				"INSERT INTO d.gvec(cid, fp384) SELECT g.cid, e.v FROM d.gchunks g JOIN c.emb e ON e.h = g.h;")
		}},
	} {
		synced := built(t, sqlite3, cache, shelf)
		if c.change != nil {
			c.change(synced)
		}
		setWords(t, synced, c.end)
		res, out := runPass(t, synced, cache, sqlite3, true)
		if res.Errors > 0 || res.Updated != 0 || !strings.Contains(out, "updated in place: 0 directory tables") {
			t.Fatalf("%s: %+v\n%s", c.name, res, out)
		}
		if a, b := vectorState(t, db(synced)), vectorState(t, db(built(t, sqlite3, cache, c.end))); a != b {
			t.Fatalf("%s:\n%s\nwant a whole write's\n%s", c.name, a, b)
		}
	}
}

func TestASyncWithNoPassagesLeftHasNoVectors(t *testing.T) {
	sqlite3 := gufiSqlite3(t)
	cache := filepath.Join(t.TempDir(), "cache.db")
	fill(t, cache, shelf)
	synced := built(t, sqlite3, cache, shelf)
	setWords(t, synced, []doc{{"16", "list.json", paper("echidna")}})
	if res, out := runPass(t, synced, cache, sqlite3, true); res.Errors > 0 || res.Chunks != 0 {
		t.Fatalf("%+v\n%s", res, out)
	}
	none := folder(t, nil)
	runPass(t, none, cache, sqlite3, false)
	if a, b := vectorState(t, db(synced)), vectorState(t, db(none)); a != b || len(vectorTables(t, db(synced))) > 0 || strings.Contains(a, "echidna") {
		t.Fatalf("no passages left:\n%s\nwant\n%s", a, b)
	}
}

// Where the vectors cannot be updated, the folder's vectors are written
// whole, as a build writes them; where they cannot be written at all, none
// of the old ones stays beside the new passages.
func TestAFailedVectorUpdateLeavesNoStaleVector(t *testing.T) {
	sqlite3 := gufiSqlite3(t)
	cache := filepath.Join(t.TempDir(), "cache.db")
	fill(t, cache, shelf)
	now := slices.Clone(shelf)
	now[2].text = paper("bandicoot")

	// bandicoot's passages are not in the cache, and the model is not here.
	synced := built(t, sqlite3, cache, shelf)
	setWords(t, synced, now)
	if res, out := runPass(t, synced, cache, sqlite3, true); res.Errors == 0 {
		t.Fatalf("embedded with no model: %+v\n%s", res, out)
	}
	fresh := folder(t, now)
	runPass(t, fresh, cache, sqlite3, false)
	if a, b := vectorState(t, db(synced)), vectorState(t, db(fresh)); a != b || len(vectorTables(t, db(synced))) == 0 {
		t.Fatalf("a vector not embedded:\n%s\nwant\n%s", a, b)
	}

	// No gufi_sqlite3 to write them.
	fill(t, cache, now)
	synced = built(t, sqlite3, cache, shelf)
	setWords(t, synced, now)
	if res, out := runPass(t, synced, cache, "/nonexistent", true); res.Errors == 0 {
		t.Fatalf("wrote vectors with no gufi_sqlite3: %+v\n%s", res, out)
	}
	s := vectorState(t, db(synced))
	if v := vectorTables(t, db(synced)); len(v) > 0 {
		t.Fatalf("vectors stayed: %v", v)
	}
	if !strings.Contains(s, "bandicoot") {
		t.Fatalf("the passages were not written:\n%s", s)
	}
}

// A passage whose vector is embedded again (its cache entry was dropped)
// gets the vector a whole write would, though its text did not change.
func TestAPassageEmbeddedAgainGetsItsNewVector(t *testing.T) {
	sqlite3 := gufiSqlite3(t)
	cache := filepath.Join(t.TempDir(), "cache.db")
	fill(t, cache, shelf)
	synced := built(t, sqlite3, cache, shelf)
	gone := hashes(shelf[:1])
	execAll(t, cache, "DELETE FROM emb WHERE h IN ('"+strings.Join(gone, "', '")+"')")
	if res, out := runPass(t, synced, cache, sqlite3, true); res.Errors == 0 {
		t.Fatalf("embedded with no model: %+v\n%s", res, out)
	}
	fresh := folder(t, shelf)
	runPass(t, fresh, cache, sqlite3, false)
	if a, b := vectorState(t, db(synced)), vectorState(t, db(fresh)); a != b {
		t.Fatalf("passages embedded again:\n%s\nwant\n%s", a, b)
	}
}

// A sync whose folder changed its count writes the vectors whole; where
// that write fails, none of the vectors it kept stays beside the new
// passages.
func TestAFailedWholeWriteLeavesNoKeptVector(t *testing.T) {
	sqlite3 := gufiSqlite3(t)
	cache := filepath.Join(t.TempDir(), "cache.db")
	more := append(slices.Clone(shelf), doc{"15", "e.txt", paper("wombat")})
	fill(t, cache, more)
	rollsBack := filepath.Join(t.TempDir(), "gufi_sqlite3")
	script := "#!/bin/sh\nawk '$0 == \"COMMIT;\" { print \"ROLLBACK;\"; print \"SELECT no_such_function();\"; next } { print }' | exec '" + sqlite3 + "' \"$@\"\n"
	if err := os.WriteFile(rollsBack, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, sqlite3 string }{{"the write rolled back", rollsBack}, {"no gufi_sqlite3", "/nonexistent"}} {
		synced := built(t, sqlite3, cache, shelf)
		setWords(t, synced, more)
		if res, out := runPass(t, synced, cache, c.sqlite3, true); res.Errors == 0 {
			t.Fatalf("%s: no error: %+v\n%s", c.name, res, out)
		}
		if v := vectorTables(t, db(synced)); len(v) > 0 {
			t.Fatalf("%s: the kept vectors stayed: %v", c.name, v)
		}
		if s := vectorState(t, db(synced)); !strings.Contains(s, "wombat") {
			t.Fatalf("%s: the passages were not written:\n%s", c.name, s)
		}
	}
}

// A sync's whole write drops the vectors it kept before its transaction
// (their pages are then free when the new vectors take them); a build's
// replaces them in one transaction, as searches may be reading them.
func TestASyncDropsTheVectorsItKeptFirst(t *testing.T) {
	sqlite3 := gufiSqlite3(t)
	cache := filepath.Join(t.TempDir(), "cache.db")
	more := append(slices.Clone(shelf), doc{"15", "e.txt", paper("wombat")})
	fill(t, cache, more)
	log := filepath.Join(t.TempDir(), "scripts.log")
	records := filepath.Join(t.TempDir(), "gufi_sqlite3")
	if err := os.WriteFile(records, []byte("#!/bin/sh\ntee -a '"+log+"' | exec '"+sqlite3+"' \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	after := func(root string) string {
		t.Helper()
		b, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		_, rest, found := strings.Cut(string(b), "ATTACH "+sqlStr(db(root))+" AS d;\n")
		if !found {
			t.Fatalf("no script for %s:\n%s", root, b)
		}
		head, _, _ := strings.Cut(rest, "COMMIT;")
		return head
	}
	synced := built(t, sqlite3, cache, shelf)
	setWords(t, synced, more)
	if res, out := runPass(t, synced, cache, records, true); res.Errors > 0 || res.Updated != 0 {
		t.Fatalf("%+v\n%s", res, out)
	}
	want := "PRAGMA d.synchronous=OFF;\nDROP TABLE IF EXISTS d.gvec;\nDROP TABLE IF EXISTS d.gvecmodel;\nBEGIN;\nDROP TABLE IF EXISTS d.gvec;\nCREATE VIRTUAL TABLE d.gvec"
	if s := after(synced); !strings.HasPrefix(s, want) {
		t.Fatalf("the sync's script:\n%s\nwant it to begin\n%s", s, want)
	}
	if a, b := vectorState(t, db(synced)), vectorState(t, db(built(t, sqlite3, cache, more))); a != b {
		t.Fatalf("written whole:\n%s\nwant a build's\n%s", a, b)
	}
	rebuilt := built(t, sqlite3, cache, shelf)
	setWords(t, rebuilt, more)
	if res, out := runPass(t, rebuilt, cache, records, false); res.Errors > 0 {
		t.Fatalf("%+v\n%s", res, out)
	}
	if s := after(rebuilt); !strings.HasPrefix(s, "PRAGMA d.synchronous=OFF;\nBEGIN;\nDROP TABLE IF EXISTS d.gvec;\n") {
		t.Fatalf("a build's script:\n%s", s)
	}
}
