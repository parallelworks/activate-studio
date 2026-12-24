package extdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// vecTree is an index of n folders, each of two files with text and a
// vector (as TestExportTree makes one), exported with its vectors and
// loaded into a spread tree.
func vecTree(t *testing.T, bin string, n int) (string, Spread) {
	t.Helper()
	ix := filepath.Join(t.TempDir(), "ix")
	uid, gid := int64(os.Getuid()), int64(os.Getgid())
	for i := range n {
		dir := filepath.Join(ix, fmt.Sprintf("d%02d", i))
		a, b := int64(1000+2*i), int64(1001+2*i)
		fakeDir(t, dir, uid, gid, [][5]int64{{a, 10, uid, gid, 0o644}, {b, 20, uid, gid, 0o644}})
		sqlText := strings.Join([]string{
			"CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf);",
			fmt.Sprintf("INSERT INTO words VALUES ('%d', 'f%d', 'heron colony %d'), ('%d', 'f%d', 'kestrel survey %d');", a, a, i, b, b, i),
			"CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT);",
			fmt.Sprintf("INSERT INTO gchunks VALUES (1, '%d', 'f%d', 0, 'heron colony %d', 'h1'), (2, '%d', 'f%d', 0, 'kestrel survey %d', 'h2');", a, a, i, b, b, i),
			"CREATE VIRTUAL TABLE gvec USING vec0(cid INTEGER PRIMARY KEY, fp384 float[384]);",
			"INSERT INTO gvec VALUES (1, '" + unit(i%384) + "'), (2, '" + unit((i+1)%384) + "');",
			"CREATE TABLE gvecmodel (model TEXT); INSERT INTO gvecmodel VALUES ('minilm384');",
		}, "\n")
		if out, err := exec.Command(bin, filepath.Join(dir, "db.db"), sqlText).CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
			t.Fatalf("%s %v", out, err)
		}
	}
	art := filepath.Join(t.TempDir(), "ext-text.db")
	o := ExportOptions{Fsid: "fs1", Route: func(string) string { return "text" }, Vectors: true}
	if st, err := ExportTree(context.Background(), ix, art, o); err != nil || st.Put != 2*n || st.Vectors != 2*n {
		t.Fatalf("export: %+v %v", st, err)
	}
	s := Spread{Top: filepath.Join(t.TempDir(), "spread"), Prefix: Prefix, Fsid: "fs1"}
	if _, err := LoadSpread(s, art); err != nil {
		t.Fatal(err)
	}
	return ix, s
}

// statOf is a file's facts, for os.SameFile.
func statOf(t *testing.T, p string) os.FileInfo {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi
}

// countingSqlite3 is a gufi_sqlite3 that notes each run in log, then runs
// bin; with bad, a run that names a path under bad writes over that
// folder's waiting shards and fails, as one killed in them leaves them.
func countingSqlite3(t *testing.T, bin, bad string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "runs")
	script := "#!/bin/sh\necho run >> '" + log + "'\n"
	if bad != "" {
		script += "case \"$*\" in *'" + bad + "/'*) for f in '" + bad + "'/*.tmp; do dd if=/dev/urandom of=\"$f\" bs=512 seek=1 count=8 conv=notrunc 2>/dev/null; done; exit 1;; esac\n"
	}
	script += "exec '" + bin + "' \"$@\"\n"
	w := filepath.Join(dir, "gufi_sqlite3")
	if err := os.WriteFile(w, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return w, log
}

func runsIn(t *testing.T, log string) int {
	t.Helper()
	b, _ := os.ReadFile(log)
	return strings.Count(string(b), "run")
}

// shardFacts is each shard of a tree, by path: whole (quick_check), its
// files, chunks and vector rows, or why it does not read.
func shardFacts(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.HasSuffix(p, ".tmp") || strings.HasSuffix(p, "-journal") {
			out[p] = "left"
			return nil
		}
		if !ShardPattern(Prefix).MatchString(d.Name()) {
			return nil
		}
		db, err := sql.Open("sqlite", sqliteuri.File(p, "mode=ro"))
		if err != nil {
			out[p] = err.Error()
			return nil
		}
		defer db.Close()
		var check string
		if err := db.QueryRow("PRAGMA quick_check").Scan(&check); err != nil || check != "ok" {
			out[p] = fmt.Sprintf("not whole: %s %v", check, err)
			return nil
		}
		var files, chunks, vecs int
		db.QueryRow("SELECT count(*) FROM ext_assets").Scan(&files)
		db.QueryRow("SELECT count(*) FROM ext_bm25_content").Scan(&chunks)
		if db.QueryRow("SELECT count(*) FROM ext_vectors_rowids").Scan(&vecs) != nil {
			vecs = -1
		}
		out[p] = fmt.Sprintf("files %d chunks %d vectors %d", files, chunks, vecs)
		return nil
	})
	return out
}

func factsList(m map[string]string) string {
	var l []string
	for p, f := range m {
		l = append(l, filepath.Base(filepath.Dir(p))+"/"+filepath.Base(p)+": "+f)
	}
	sort.Strings(l)
	return strings.Join(l, "\n")
}

// The vectors of the shards of up to 50 folders are made by one
// gufi_sqlite3, not one a folder, and every shard is whole with them.
func TestFillShardsVectorsOneRunForManyFolders(t *testing.T) {
	bin := vecSqlite3(t)
	ix, s := vecTree(t, bin, 60)
	w, log := countingSqlite3(t, bin, "")
	st, err := FillShardsWith(s, ix, "fs1", ShardOptions{GufiSqlite3: w})
	if err != nil || st.Shards != 60 || st.Vectors != 60 || st.VectorError != "" {
		t.Fatalf("%+v %v", st, err)
	}
	if n := runsIn(t, log); n != 2 {
		t.Errorf("gufi_sqlite3 ran %d times for 60 folders, want 2", n)
	}
	for p, f := range shardFacts(t, ix) {
		if f != "files 2 chunks 2 vectors 2" {
			t.Errorf("%s: %s", p, f)
		}
	}
}

// A gufi_sqlite3 that fails in a folder's shards (here, writing over them
// first, as a kill in them may leave them) leaves no torn shard in place:
// the others get their vectors, and that folder's shard is written again
// from the spread tree with its text alone.
func TestFillShardsVectorFailureLeavesNoTornShard(t *testing.T) {
	bin := vecSqlite3(t)
	ix, s := vecTree(t, bin, 6)
	w, _ := countingSqlite3(t, bin, filepath.Join(ix, "d03"))
	st, err := FillShardsWith(s, ix, "fs1", ShardOptions{GufiSqlite3: w})
	if err != nil || st.Shards != 6 || st.Vectors != 5 || st.VectorError == "" {
		t.Fatalf("%+v %v", st, err)
	}
	facts := shardFacts(t, ix)
	for p, f := range facts {
		want := "files 2 chunks 2 vectors 2"
		if filepath.Base(filepath.Dir(p)) == "d03" {
			want = "files 2 chunks 2 vectors -1"
		}
		if f != want {
			t.Errorf("%s: %s, want %s", p, f, want)
		}
	}
	if len(facts) != 6 {
		t.Errorf("shards:\n%s", factsList(facts))
	}
}

// A fill stopped (here killed, as a power cut stops it) between writing
// its shards, with no journal and no sync, and syncing them leaves every
// shard in place as it was, whole; the waiting shards it leaves, torn as a
// power cut may leave them, are written again by the next fill, which
// ends as a clean one does.
func TestFillShardsCutBeforeTheSync(t *testing.T) {
	if os.Getenv("EXTDB_FILL_CUT") != "" {
		return
	}
	bin := vecSqlite3(t)
	ix, s := vecTree(t, bin, 6)
	if st, err := FillShardsWith(s, ix, "fs1", ShardOptions{GufiSqlite3: bin}); err != nil || st.Vectors != 6 {
		t.Fatalf("first fill: %+v %v", st, err)
	}
	clean := shardFacts(t, ix)
	files := map[string]os.FileInfo{}
	for p := range clean {
		files[p] = statOf(t, p)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestFillShardsCutHelper$", "-test.count=1")
	cmd.Env = append(os.Environ(), "EXTDB_FILL_CUT="+strings.Join([]string{ix, s.Top, bin}, "\n"))
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 {
		t.Fatalf("the fill was not cut before its sync: %v\n%s", err, out)
	}
	// What the cut left: the shards in place untouched, and waiting ones.
	waiting := 0
	for p, f := range shardFacts(t, ix) {
		if f == "left" {
			waiting++
			// Unsynced pages a power cut loses.
			if err := os.Truncate(p, 700); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if f != clean[p] || !os.SameFile(statOf(t, p), files[p]) {
			t.Errorf("%s after the cut: %s (a new file: %v)", p, f, !os.SameFile(statOf(t, p), files[p]))
		}
	}
	if waiting != 6 {
		t.Fatalf("the cut left %d waiting shards, want 6", waiting)
	}
	if st, err := FillShardsWith(s, ix, "fs1", ShardOptions{GufiSqlite3: bin}); err != nil || st.Shards != 6 || st.Vectors != 6 {
		t.Fatalf("the next fill: %+v %v", st, err)
	}
	if got := shardFacts(t, ix); factsList(got) != factsList(clean) {
		t.Errorf("after the next fill:\n%s\nwant\n%s", factsList(got), factsList(clean))
	}
}

// TestFillShardsCutHelper is the fill TestFillShardsCutBeforeTheSync cuts:
// it exits as its shards are about to be synced.
func TestFillShardsCutHelper(t *testing.T) {
	v := os.Getenv("EXTDB_FILL_CUT")
	if v == "" {
		t.Skip("run by TestFillShardsCutBeforeTheSync")
	}
	a := strings.Split(v, "\n")
	beforeShardSync = func() { os.Exit(3) }
	FillShardsWith(Spread{Top: a[1], Prefix: Prefix, Fsid: "fs1"}, a[0], "fs1", ShardOptions{GufiSqlite3: a[2]})
	t.Fatal("not cut")
}

// A group whose shards' statements pass vecRunBytes is given its vectors
// in several gufi_sqlite3 runs, each shard in one of them once: none is
// written again, and every one has its vectors.
func TestFillShardsVectorRunsSplitBySize(t *testing.T) {
	bin := vecSqlite3(t)
	ix, s := vecTree(t, bin, 12)
	dir := t.TempDir()
	attaches := filepath.Join(dir, "attaches")
	script := "#!/bin/sh\necho run >> '" + attaches + "'\nfor a in \"$@\"; do case \"$a\" in ATTACH*) echo \"$a\" >> '" + attaches + "';; esac; done\nexec '" + bin + "' \"$@\"\n"
	w := filepath.Join(dir, "gufi_sqlite3")
	os.WriteFile(w, []byte(script), 0o755)
	size := 0
	for _, st := range vecStatements(ShardVectors{Path: filepath.Join(ix, "d00", "ext_ur.db.tmp"), Vectors: 2}) {
		size += len(st) + 1
	}
	defer func(n int) { vecRunBytes = n }(vecRunBytes)
	vecRunBytes = 5*size + size/2 // five shards a run
	st, err := FillShardsWith(s, ix, "fs1", ShardOptions{GufiSqlite3: w})
	if err != nil || st.Shards != 12 || st.Vectors != 12 || st.VectorError != "" {
		t.Fatalf("%+v %v", st, err)
	}
	b, _ := os.ReadFile(attaches)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	runs, seen := 0, map[string]bool{}
	for _, l := range lines {
		if l == "run" {
			runs++
			continue
		}
		if seen[l] {
			t.Errorf("tried twice: %s", l)
		}
		seen[l] = true
	}
	if runs != 3 || len(seen) != 12 {
		t.Errorf("%d runs for %d shards, want 3 for 12", runs, len(seen))
	}
	for p, f := range shardFacts(t, ix) {
		if f != "files 2 chunks 2 vectors 2" {
			t.Errorf("%s: %s", p, f)
		}
	}
}

// A gufi_sqlite3 that makes no shard's vectors (one without sqlite-vec)
// fails a run and then each of its shards alone once; the rest of the
// fill is written with text alone, tried no more, and says so.
func TestFillShardsNoVectorsAnywhereStopsTrying(t *testing.T) {
	bin := vecSqlite3(t)
	ix, s := vecTree(t, bin, 60)
	dir := t.TempDir()
	log := filepath.Join(dir, "runs")
	w := filepath.Join(dir, "gufi_sqlite3")
	os.WriteFile(w, []byte("#!/bin/sh\necho run >> '"+log+"'\necho 'Error: no such function: vec_f32' >&2\nexit 1\n"), 0o755)
	st, err := FillShardsWith(s, ix, "fs1", ShardOptions{GufiSqlite3: w})
	if err != nil || st.Shards != 60 || st.Vectors != 0 || !strings.Contains(st.VectorError, "the rest are written with their text alone") || !strings.Contains(st.VectorError, "vec_f32") {
		t.Fatalf("%+v %v", st, err)
	}
	// The first group of 50: one run, then each of its shards alone; the
	// second group: none.
	if n := runsIn(t, log); n != 51 {
		t.Errorf("gufi_sqlite3 ran %d times, want 51", n)
	}
	for p, f := range shardFacts(t, ix) {
		if f != "files 2 chunks 2 vectors -1" {
			t.Errorf("%s: %s", p, f)
		}
	}
}
