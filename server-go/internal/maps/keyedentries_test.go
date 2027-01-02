package maps

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
)

var (
	beforeEntrySQL  = "JOIN vrpentries e ON " + gufi.InodeJoin("x.vinode", "x.vmtime", "e.inode", "e.mtime")
	beforeCommonSQL = "JOIN vrpentries e ON " + gufi.InodeJoin("x.inode", "x.mtime", "e.inode", "e.mtime")
)

// beforeCountStages is CountStages before the map read a folder's entries and
// passages into keyed tables, kept as the reference its rows are held to.
func beforeCountStages(external *string) []string {
	cols := "s TEXT, m TEXT, f INT64, c INT64, d REAL"
	st := []string{"-I", "CREATE TABLE t (" + cols + ");", "-K", "CREATE TABLE agg (" + cols + ");"}
	if external != nil {
		st = append(st, "--external-copy", *external,
			"INSERT INTO t SELECT 'e', x.vector_model_name, count(DISTINCT e.inode), count(*), total(length(x.chunk_content)) FROM extdb.ext_vectors_by_file x "+beforeEntrySQL+" "+
				"WHERE x.vector_model_name LIKE "+lit(extModels)+" AND length(x.embedding) >= 1536 GROUP BY x.vector_model_name;",
			"--external-copy", *external,
			"INSERT INTO t SELECT 'x', x.vector_model_name, count(DISTINCT e.inode), count(*), total(length(x.chunk_content)) FROM extdb.ext_vectors x "+beforeCommonSQL+" "+
				"WHERE x.vector_model_name LIKE "+lit(extModels)+" AND "+commonVec+" GROUP BY x.vector_model_name;")
	}
	return append(st,
		"-E", "INSERT INTO t SELECT 's', (SELECT model FROM gvecmodel LIMIT 1), count(DISTINCT g.fname), count(*), total(g.cid * (unicode(g.h) % 89 + 1)) "+
			"FROM gchunks g JOIN gvec_rowids r ON r.rowid = g.cid;",
		"-J", "INSERT INTO agg SELECT * FROM t;",
		"-G", "SELECT s, m, sum(f), sum(c), sum(d) FROM agg WHERE m IS NOT NULL GROUP BY s, m HAVING sum(f) > 0 ORDER BY 3 DESC, 2;",
	)
}

// beforeFetchStages is FetchStages before the map read a folder's entries and
// passages into keyed tables, kept as the reference its rows are held to.
func beforeFetchStages(model, source string, below, textBelow int64, external *string) ([]string, error) {
	cols := "h INT64, p TEXT, r REAL, v TEXT, x TEXT"
	text := func(h, x string) string {
		return fmt.Sprintf("CASE WHEN %s < %d THEN %s ELSE '' END", h, textBelow, clean(fmt.Sprintf("substr(%s, 1, %d)", x, RemoteTextChars)))
	}
	fold := func(key string) string {
		return "acc(" + key + ", rn, c, s, h, p, x) AS (SELECT " + key + ", rn, c, e, h, p, x FROM ch WHERE rn = 1 UNION ALL " +
			"SELECT ch." + key + ", ch.rn, ch.c, vec_add(acc.s, ch.e), acc.h, acc.p, acc.x FROM acc JOIN ch ON ch." + key + " = acc." + key + " AND ch.rn = acc.rn + 1) " +
			"SELECT h, p, round(vec_distance_l2(s, vec_sub(s, s)) / c, 5), hex(vec_quantize_int8(vec_normalize(s), 'unit')), " + text("h", "x") + " " +
			"FROM acc WHERE rn = c;"
	}
	st := []string{"-I", "CREATE TABLE t (" + cols + ");", "-K", "CREATE TABLE agg (" + cols + ");"}
	if source == "ext" {
		if external == nil {
			return nil, apierr.New(409, "external databases are not read here (STUDIO_EXTERNAL_DB_PATTERN is empty)")
		}
		st = append(st, "--external-copy", *external,
			"INSERT INTO t WITH RECURSIVE ch AS (SELECT e.inode AS i, "+
				"row_number() OVER (PARTITION BY e.inode ORDER BY x.chunk_id) AS rn, count(*) OVER (PARTITION BY e.inode) AS c, substr(x.embedding, 1, 1536) AS e, "+hashSQL("e.inode")+" AS h, "+
				"rpath(e.sname, e.sroll)||'/'||e.name AS p, x.chunk_content AS x FROM extdb.ext_vectors x "+beforeCommonSQL+" "+
				"WHERE x.vector_model_name = "+lit(model)+" AND "+commonVec+" AND "+hashSQL("e.inode")+" < "+strconv.FormatInt(below, 10)+"), "+fold("i"),
			"-E", "SELECT 1 WHERE 0;")
	} else if source == "external" {
		if external == nil {
			return nil, apierr.New(409, "external databases are not read here (STUDIO_EXTERNAL_DB_PATTERN is empty)")
		}
		st = append(st, "--external-copy", *external,
			"INSERT INTO t WITH RECURSIVE ch AS (SELECT e.inode AS i, "+
				"row_number() OVER (PARTITION BY e.inode ORDER BY x.page_number) AS rn, count(*) OVER (PARTITION BY e.inode) AS c, substr(x.embedding, 1, 1536) AS e, "+hashSQL("e.inode")+" AS h, "+
				"rpath(e.sname, e.sroll)||'/'||e.name AS p, x.chunk_content AS x FROM extdb.ext_vectors_by_file x "+beforeEntrySQL+" "+
				"WHERE x.vector_model_name = "+lit(model)+" AND length(x.embedding) >= 1536 AND "+hashSQL("e.inode")+" < "+strconv.FormatInt(below, 10)+"), "+fold("i"),
			"-E", "SELECT 1 WHERE 0;")
	} else {
		st = append(st, "-E",
			"INSERT INTO t WITH RECURSIVE ch AS (SELECT g.fname AS f, "+
				"row_number() OVER (PARTITION BY g.fname ORDER BY g.seq, g.cid) AS rn, count(*) OVER (PARTITION BY g.fname) AS c, v.fp384 AS e, "+hashSQL("g.tinode")+" AS h, "+
				dirSQL+"||'/'||g.fname AS p, g.ctext AS x FROM gchunks g JOIN gvec v ON v.cid = g.cid "+
				"WHERE "+hashSQL("g.tinode")+" < "+strconv.FormatInt(below, 10)+" AND (SELECT model FROM gvecmodel LIMIT 1) = "+lit(model)+"), "+fold("f"))
	}
	return append(st, "-J", "INSERT INTO agg SELECT * FROM t;", "-G", "SELECT h, p, r, v, x FROM agg ORDER BY h, p;"), nil
}

// beforeNeighborStages is NeighborStages before the map read a folder's entries and
// passages into keyed tables, kept as the reference its rows are held to.
func beforeNeighborStages(model, source, queryHex string, k int, external *string) ([]string, error) {
	keep := 4 * (k + 4)
	trim := fmt.Sprintf("DELETE FROM t WHERE rowid IN (SELECT rowid FROM t ORDER BY d LIMIT -1 OFFSET %d);", keep)
	st := []string{"-I", "CREATE TABLE q (qe BLOB); INSERT INTO q VALUES (X'" + queryHex + "'); CREATE TABLE t (p TEXT, d REAL);", "-K", "CREATE TABLE agg (p TEXT, d REAL);"}
	if source == "ext" {
		if external == nil {
			return nil, apierr.New(409, "external databases are not read here (STUDIO_EXTERNAL_DB_PATTERN is empty)")
		}
		st = append(st, "--external-copy", *external,
			"INSERT INTO t SELECT rpath(e.sname, e.sroll)||'/'||e.name, sqrt(2.0 * vec_distance_cosine(substr(x.embedding, 1, 1536), (SELECT qe FROM q))) "+
				"FROM extdb.ext_vectors x "+beforeCommonSQL+" WHERE x.vector_model_name = "+lit(model)+" AND "+commonVec+" ORDER BY 2 LIMIT "+strconv.Itoa(k+4)+";",
			"-E", trim)
	} else if source == "external" {
		if external == nil {
			return nil, apierr.New(409, "external databases are not read here (STUDIO_EXTERNAL_DB_PATTERN is empty)")
		}
		st = append(st, "--external-copy", *external,
			"INSERT INTO t SELECT rpath(e.sname, e.sroll)||'/'||e.name, sqrt(2.0 * vec_distance_cosine(substr(x.embedding, 1, 1536), (SELECT qe FROM q))) "+
				"FROM extdb.ext_vectors_by_file x "+beforeEntrySQL+" WHERE x.vector_model_name = "+lit(model)+" AND length(x.embedding) >= 1536 ORDER BY 2 LIMIT "+strconv.Itoa(k+4)+";",
			"-E", trim)
	} else {
		st = append(st, "-E", trim+" INSERT INTO t SELECT "+dirSQL+"||'/'||g.fname, n.distance FROM "+
			"(SELECT cid, distance FROM gvec WHERE fp384 MATCH (SELECT qe FROM q) ORDER BY distance LIMIT "+strconv.Itoa(k+4)+") n JOIN gchunks g ON g.cid = n.cid "+
			"WHERE (SELECT model FROM gvecmodel LIMIT 1) = "+lit(model)+";")
	}
	return append(st, "-J", "INSERT INTO agg SELECT * FROM t;", "-G", fmt.Sprintf("SELECT p, min(d) FROM agg GROUP BY p ORDER BY 2, 1 LIMIT %d;", k+1)), nil
}

// No statement of the map joins a vector row to vrpentries, a view
// SQLite works out again for each row it is joined to, and the fetch adds
// up a file's passages from a keyed table, not from a CTE each step reads
// whole: with ten thousand files in one folder, each took minutes.
func TestNoVectorRowIsJoinedToTheView(t *testing.T) {
	ext := "^ext_gr\\.db$"
	all := [][]string{CountStages(&ext)}
	for _, source := range []string{"ext", "external"} {
		f, _ := FetchStages("m", source, HashRange, HashRange, &ext)
		n, _ := NeighborStages("m", source, strings.Repeat("00", 1536), 3, &ext)
		all = append(all, f, n)
	}
	for _, st := range all {
		for _, s := range st {
			if strings.Contains(s, "JOIN vrpentries") {
				t.Errorf("joins the view: %s", s)
			}
			if strings.Contains(s, "extdb.") && strings.Contains(s, "WITH RECURSIVE ch AS") {
				t.Errorf("folds from a CTE: %s", s)
			}
		}
	}
}

// The map's statements read a folder's entries once, into ek, and the
// fetch its passages into fc, and give what they gave before, row for row: in both external
// schemas, on an index with a file above 2^63-1 (text in GUFI's entries,
// its signed pattern in an earlier schema's integer), a file changed since
// its vectors (not counted), a file of two names (counted under each),
// two models in one folder, and folders rolled up into their parent.
func TestTheMapReadsAFoldersEntriesOnce(t *testing.T) {
	bin := os.Getenv("GUFI_BIN")
	if bin == "" {
		bin = "/opt/gufi/bin"
	}
	for _, tool := range []string{"gufi_query", "gufi_dir2index", "gufi_sqlite3", "gufi_rollup"} {
		if _, err := os.Stat(filepath.Join(bin, tool)); err != nil {
			t.Skip("GUFI not installed")
		}
	}
	sqlite := func(db, sql string) string {
		t.Helper()
		out, err := exec.Command(filepath.Join(bin, "gufi_sqlite3"), db, sql).CombinedOutput()
		if err != nil || bytes.Contains(out, []byte("rror")) {
			t.Fatalf("%s: %v %s", sql, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if sqlite(":memory:", "SELECT vec_version();") == "" {
		t.Skip("needs GUFI's sqlite3 with sqlite-vec")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "notes")
	for _, f := range []string{"a.txt", "b.txt", "c.txt", "big.txt", "sub/d.txt", "sub/deep/e.txt"} {
		os.MkdirAll(filepath.Dir(filepath.Join(src, f)), 0o755)
		if err := os.WriteFile(filepath.Join(src, f), []byte(f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(filepath.Join(src, "b.txt"), filepath.Join(src, "b2.txt")); err != nil {
		t.Fatal(err)
	}
	idx := filepath.Join(dir, "idx")
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-n", "1", src, idx).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	tree := filepath.Join(idx, "notes")
	const big = "18446744073709551557" // 2^64 - 59
	sqlite(filepath.Join(tree, "db.db"), "UPDATE entries SET inode = '"+big+"' WHERE name = 'big.txt';")
	if out, err := exec.Command(filepath.Join(bin, "gufi_rollup"), "-n", "1", tree).CombinedOutput(); err != nil {
		t.Fatalf("gufi_rollup: %v %s", err, out)
	}
	if n := sqlite(filepath.Join(tree, "db.db"), "SELECT count(*) FROM pentries_rollup;"); n == "0" {
		t.Fatal("nothing was rolled up")
	}
	// gufi_query 0.8.1 runs no --external-copy statement in a folder
	// marked rolled up, so the mark is taken off for the rolled up
	// entries to meet vectors at all, as a GUFI that reads them there
	// would have them.
	sqlite(filepath.Join(tree, "db.db"), "UPDATE summary SET isrolledup = 0 WHERE isroot = 1;")
	// Each file's passages, once for each inode: two of the first model,
	// and a.txt's two of a second model in the same folder. c.txt's are of
	// another mtime. The earlier schema has the same rows, its inode an
	// integer. d.txt's text is longer than a map takes of it.
	unit := func(a, b string) string {
		return "vec_f32(unhex(hex(vec_normalize(vec_f32('[' || " + a + " || ',' || " + b + " || ',1' || rtrim(replace(hex(zeroblob(381)), '00', ',0'), ',') || ']'))) || hex(zeroblob(14848))))"
	}
	sqlite(filepath.Join(tree, "ext_gr.db"), "ATTACH '"+filepath.Join(tree, "db.db")+"' AS ix; "+
		"CREATE VIRTUAL TABLE ext_vectors USING vec0(inode TEXT, mtime INTEGER, +chunk_id INTEGER, vector_model_name TEXT, vector_native_dimensions INTEGER, +chunk_content TEXT, embedding FLOAT32[4096] distance_metric=L2); "+
		"CREATE TABLE f AS SELECT "+gufi.InodeText("inode")+" AS i, min(name) AS n, mtime + (name = 'c.txt') AS t FROM ix.vrpentries WHERE type = 'f' GROUP BY 1; "+
		"CREATE TABLE m (k INTEGER, name TEXT); INSERT INTO m VALUES (0, 'sentence-transformers/all-MiniLM-L6-v2'), (1, 'another/all-MiniLM-L6-v2'); "+
		"INSERT INTO ext_vectors (inode, mtime, chunk_id, vector_model_name, vector_native_dimensions, chunk_content, embedding) "+
		"SELECT f.i, f.t, c.value, m.name, 384, f.n || ' part ' || c.value || iif(f.n = 'd.txt', ' ' || hex(zeroblob(700)), ''), "+unit("(unicode(f.n) % 7 + 1)", "(c.value + m.k + 1)")+" "+
		"FROM f, (SELECT 0 AS value UNION ALL SELECT 1) c, m WHERE m.k = 0 OR f.n = 'a.txt'; "+
		"CREATE TABLE ext_vectors_by_file (vinode INTEGER, vmtime INTEGER, vector_model_name TEXT, page_number INTEGER, chunk_content TEXT, embedding BLOB); "+
		"INSERT INTO ext_vectors_by_file SELECT iif(inode = '"+big+"', -59, CAST(inode AS INTEGER)), mtime, vector_model_name, chunk_id, chunk_content, substr(embedding, 1, 1536) FROM ext_vectors; "+
		"DROP TABLE f; DROP TABLE m;")
	run := func(st []string) string {
		t.Helper()
		args := append([]string{"-n", "2", "-d", "\x1e", "-a", "1", "--no-print-sql-on-err"}, st...)
		out, err := exec.Command(filepath.Join(bin, "gufi_query"), append(args, tree)...).Output()
		if err != nil {
			t.Fatalf("gufi_query: %v", err)
		}
		return string(out)
	}
	ext := `^ext_gr\.db$`
	model := "sentence-transformers/all-MiniLM-L6-v2"
	query := "0000803F0000003F0000803F" + strings.Repeat("00000000", 381)
	type pair struct {
		now, before []string
		sample      bool
	}
	sets := []pair{{CountStages(&ext), beforeCountStages(&ext), false}}
	for _, source := range []string{"ext", "external"} {
		for _, m := range []string{model, "another/all-MiniLM-L6-v2"} {
			f, err := FetchStages(m, source, HashRange, HashRange, &ext)
			if err != nil {
				t.Fatal(err)
			}
			fb, _ := beforeFetchStages(m, source, HashRange, HashRange, &ext)
			// A sample, and the text of some files alone. The second
			// model's one file may fall outside the sample.
			fs, _ := FetchStages(m, source, HashRange/4*3, HashRange/3, &ext)
			fsb, _ := beforeFetchStages(m, source, HashRange/4*3, HashRange/3, &ext)
			n, err := NeighborStages(m, source, query, 3, &ext)
			if err != nil {
				t.Fatal(err)
			}
			nb, _ := beforeNeighborStages(m, source, query, 3, &ext)
			sets = append(sets, pair{f, fb, false}, pair{n, nb, false}, pair{fs, fsb, m != model})
		}
	}
	for i, st := range sets {
		got, want := run(st.now), run(st.before)
		if got != want {
			t.Errorf("stages %d: now\n%s\nbefore\n%s", i, got, want)
		}
		if strings.Count(got, "\n") == 0 && !st.sample {
			t.Errorf("stages %d gave no rows", i)
		}
	}
	// The first model: a, b under two names, big, d and e, each of two
	// passages; c.txt is not counted. Sources of one count come in either
	// order.
	var counts []string
	for _, l := range strings.Split(strings.TrimSpace(run(CountStages(&ext))), "\n") {
		c := strings.Split(l, "\x1e")
		counts = append(counts, strings.Join(c[:4], " "))
	}
	want := []string{"e " + model + " 5 12", "x " + model + " 5 12", "e another/all-MiniLM-L6-v2 1 2", "x another/all-MiniLM-L6-v2 1 2"}
	sort.Strings(counts)
	sort.Strings(want)
	if strings.Join(counts, "|") != strings.Join(want, "|") {
		t.Errorf("counts %q, want %q", counts, want)
	}
	fetched := run(sets[1].now)
	for _, p := range []string{"/notes/b.txt", "/notes/big.txt", "/notes/sub/d.txt", "/notes/sub/deep/e.txt"} {
		if !strings.Contains(fetched, p+"\x1e") {
			t.Errorf("fetch has no %s:\n%s", p, fetched)
		}
	}
	if strings.Contains(fetched, "c.txt") {
		t.Errorf("fetch has c.txt:\n%s", fetched)
	}
}

// The Studio's own tables (gvec, gchunks) are read by the same statements
// as before: only the external databases' are read through keyed tables.
func TestTheStudiosOwnFormatIsReadAsBefore(t *testing.T) {
	q := strings.Repeat("00", 1536)
	f, _ := FetchStages("minilm384", "studio", HashRange, 1000, nil)
	fb, _ := beforeFetchStages("minilm384", "studio", HashRange, 1000, nil)
	n, _ := NeighborStages("minilm384", "studio", q, 4, nil)
	nb, _ := beforeNeighborStages("minilm384", "studio", q, 4, nil)
	for i, p := range [][2][]string{{CountStages(nil), beforeCountStages(nil)}, {f, fb}, {n, nb}} {
		if strings.Join(p[0], "\n") != strings.Join(p[1], "\n") {
			t.Errorf("%d: now %q\nbefore %q", i, p[0], p[1])
		}
	}
}
