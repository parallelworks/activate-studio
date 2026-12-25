package extdb

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// foldArtifact writes an artifact holding one text record for each
// version, with words of its own, recorded at the given time.
func foldArtifact(t *testing.T, file string, at int64, vs map[Version]string) {
	t.Helper()
	a, err := Create(file)
	if err != nil {
		t.Fatal(err)
	}
	for v, words := range vs {
		k := Key{Inode: v.Inode, Mtime: v.Mtime, ExtraInfo: "host:/data"}
		if err := a.Put(File{Key: k, Size: 10, State: StateText, Reader: "text", Chunks: Split(words, 100)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	execOn(t, file, "UPDATE studio_extract_files SET at = "+strconv.FormatInt(at, 10))
}

// execOn runs statements on a db file.
func execOn(t *testing.T, file string, stmts ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteuri.File(file, ""))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}

// versionsIn are the versions an artifact records, with the words of each
// and whether every inode of its typed tables is text (ext_bm25, fts5, has
// no types: rows written before keep their integers, which every join
// reads).
func versionsIn(t *testing.T, file string) (map[Version]string, bool) {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteuri.File(file, "mode=ro"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	out := map[Version]string{}
	rows, err := db.Query("SELECT f.inode, f.mtime, coalesce((SELECT group_concat(content, ' ') FROM ext_bm25 b WHERE b.outer_file_uuid = a.outer_file_uuid), '') FROM studio_extract_files f LEFT JOIN ext_assets a ON a.inode = f.inode AND a.mtime = f.mtime")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var ino any
		var v Version
		var words string
		rows.Scan(&ino, &v.Mtime, &words)
		n, _ := InodeOf(ino)
		v.Inode = n
		out[v] = words
	}
	rows.Close()
	var notText int
	for _, q := range []string{
		"SELECT count(*) FROM studio_extract_files WHERE typeof(inode) <> 'text'",
		"SELECT count(*) FROM ext_assets WHERE typeof(inode) <> 'text'",
	} {
		var n int
		db.QueryRow(q).Scan(&n)
		notText += n
	}
	return out, notText == 0
}

// After an update, the earlier artifact becomes the artifact, and its
// inodes text, with nothing read again.
func TestFoldEarlierMovesTheOnlyArtifact(t *testing.T) {
	dir := t.TempDir()
	ix := filepath.Join(dir, "ix")
	fakeDir(t, ix, 1, 1, [][5]int64{{101, 10, 1, 1, 0o644}, {102, 20, 1, 1, 0o644}})
	earlier := filepath.Join(dir, EarlierArtifactFile)
	foldArtifact(t, earlier, 1000, map[Version]string{{101, 10}: "heron colony", {102, 20}: "kestrel survey"})
	integerInodes(t, earlier)
	artifact := filepath.Join(dir, ArtifactFile)
	st, err := FoldEarlier(artifact, earlier, Prefix, ix)
	if err != nil || !st.Moved || st.Taken != 0 {
		t.Fatalf("%+v %v", st, err)
	}
	if _, err := os.Stat(earlier); !os.IsNotExist(err) {
		t.Fatalf("the earlier artifact is still there: %v", err)
	}
	a, err := Create(artifact)
	if err != nil {
		t.Fatal(err)
	}
	a.Close()
	got, text := versionsIn(t, artifact)
	if len(got) != 2 || got[Version{101, 10}] != "heron colony" || !text {
		t.Fatalf("after the move: %v (all text: %v)", got, text)
	}
	// No earlier artifact: nothing to do.
	if st, err := FoldEarlier(artifact, earlier, Prefix, ix); err != nil || st.Moved || st.Taken != 0 || st.Dropped != 0 {
		t.Fatalf("again: %+v %v", st, err)
	}
}

// Forward, back to a Studio that writes the earlier artifact, and forward
// again: both artifacts hold records the other lacks. The version the index
// lists now wins, the more recent record where both have it, and a record
// that matches no listed file goes. What was taken loads into the spread
// tree, and after RemoveEarlier one artifact is left.
func TestFoldEarlierKeepsWhatTheIndexListsNow(t *testing.T) {
	dir := t.TempDir()
	ix := filepath.Join(dir, "ix")
	// While back there: 102 changed (mtime 21), 103 added, 104 deleted,
	// 105 renamed (same inode and mtime), 101 left alone. 106 was read
	// again after coming forward.
	fakeDir(t, ix, 1, 1, [][5]int64{{101, 10, 1, 1, 0o644}, {102, 21, 1, 1, 0o644}, {103, 30, 1, 1, 0o644}, {105, 50, 1, 1, 0o644}, {106, 60, 1, 1, 0o644}})
	artifact := filepath.Join(dir, ArtifactFile)
	foldArtifact(t, artifact, 1000, map[Version]string{
		{101, 10}: "heron colony", {102, 20}: "old plan", {104, 40}: "deleted notes", {105, 50}: "renamed memo", {106, 60}: "reread ours"})
	execOn(t, artifact, "UPDATE studio_extract_files SET at = 3000 WHERE inode = '106'")
	earlier := filepath.Join(dir, EarlierArtifactFile)
	foldArtifact(t, earlier, 2000, map[Version]string{
		{102, 21}: "new plan", {103, 30}: "added file", {105, 50}: "renamed memo", {106, 60}: "reread theirs"})
	integerInodes(t, earlier)

	st, err := FoldEarlier(artifact, earlier, Prefix, ix)
	if err != nil {
		t.Fatal(err)
	}
	// 102@21, 103 and 105 taken (105's record there is the more recent);
	// 102@20 and 104 dropped; 106 kept as read here, and loaded again with
	// the rest, since the earlier Studio may have loaded its own.
	if st.Moved || st.Taken != 3 || st.Load != 4 || st.Dropped != 2 {
		t.Fatalf("%+v", st)
	}
	got, text := versionsIn(t, artifact)
	want := map[Version]string{{101, 10}: "heron colony", {102, 21}: "new plan", {103, 30}: "added file", {105, 50}: "renamed memo", {106, 60}: "reread ours"}
	if len(got) != len(want) || !text {
		t.Fatalf("after the fold: %v (all text: %v)", got, text)
	}
	for v, w := range want {
		if got[v] != w {
			t.Fatalf("%v: %q, want %q (all: %v)", v, got[v], w, got)
		}
	}
	// The earlier artifact stays until the write is done.
	if _, err := os.Stat(earlier); err != nil {
		t.Fatalf("the earlier artifact went before the write was done: %v", err)
	}

	// The write loads what was taken into the spread tree.
	// (A tree that holds every record put before the fold.)
	spread := Spread{Top: filepath.Join(dir, "spread"), Prefix: Prefix, Fsid: "host"}
	if err := writeState(spread.stateFile(artifact), loadState{through: st.Since, known: true}); err != nil {
		t.Fatal(err)
	}
	ld, err := LoadSpreadSince(spread, artifact, st.Since)
	if err != nil || ld.Files != 4 {
		t.Fatalf("spread: %+v %v", ld, err)
	}
	var inSpread []string
	for _, ino := range []uint64{102, 103, 105, 106} {
		db, _ := sql.Open("sqlite", sqliteuri.File(spread.Path(ino), "mode=ro"))
		var words string
		db.QueryRow("SELECT group_concat(content, ' ') FROM ext_bm25 WHERE inode = ?", InodeArg(ino)).Scan(&words)
		db.Close()
		inSpread = append(inSpread, words)
	}
	sort.Strings(inSpread)
	if strings.Join(inSpread, "|") != "added file|new plan|renamed memo|reread ours" {
		t.Fatalf("spread tree: %q", inSpread)
	}

	// A stop before RemoveEarlier: the next write folds it again, to the
	// same records (nothing more to take), and loads them again.
	again, err := FoldEarlier(artifact, earlier, Prefix, ix)
	if err != nil || again.Taken != 0 || again.Load != 4 || again.Dropped != 0 {
		t.Fatalf("again: %+v %v", again, err)
	}
	if got2, _ := versionsIn(t, artifact); len(got2) != len(want) || got2[Version{102, 21}] != "new plan" {
		t.Fatalf("after folding again: %v", got2)
	}
	if err := RemoveEarlier(earlier); err != nil {
		t.Fatal(err)
	}
	left, _ := filepath.Glob(filepath.Join(dir, "*.db"))
	if len(left) != 1 || filepath.Base(left[0]) != ArtifactFile {
		t.Fatalf("artifacts left: %v", left)
	}
}

// An earlier artifact that cannot be read fails the write, with a
// sentence, and changes nothing: the artifact keeps what it held, and the
// earlier one stays.
func TestFoldEarlierUnreadableChangesNothing(t *testing.T) {
	dir := t.TempDir()
	ix := filepath.Join(dir, "ix")
	fakeDir(t, ix, 1, 1, [][5]int64{{101, 10, 1, 1, 0o644}, {102, 20, 1, 1, 0o644}})
	artifact := filepath.Join(dir, ArtifactFile)
	foldArtifact(t, artifact, 1000, map[Version]string{{101, 10}: "heron colony", {102, 19}: "old plan"})
	earlier := filepath.Join(dir, EarlierArtifactFile)
	foldArtifact(t, earlier, 2000, map[Version]string{{102, 20}: "new plan"})
	execOn(t, earlier, "INSERT INTO studio_extract_files (inode, mtime, extra_info, state, at) VALUES ('no inode', 5, 'host:/data', 'text', 2000)")
	before, _ := versionsIn(t, artifact)
	_, err := FoldEarlier(artifact, earlier, Prefix, ix)
	if err == nil || !strings.Contains(err.Error(), "cannot be read") || !strings.Contains(err.Error(), "neither a number nor its decimal text") {
		t.Fatalf("want a sentence: %v", err)
	}
	if after, _ := versionsIn(t, artifact); len(after) != len(before) || after[Version{102, 19}] != "old plan" {
		t.Fatalf("the artifact changed: %v, was %v", after, before)
	}
	if _, err := os.Stat(earlier); err != nil {
		t.Fatalf("the earlier artifact went: %v", err)
	}
}

// A load from an artifact with an inode this version cannot read stops,
// with a sentence, before it writes anything: v1.235's skipped such
// records and said nothing.
func TestLoadSpreadRefusesUnreadableInodes(t *testing.T) {
	dir := t.TempDir()
	artifact := filepath.Join(dir, "site.db")
	foldArtifact(t, artifact, 1000, map[Version]string{{101, 10}: "heron colony"})
	integerInodes(t, artifact)
	// An inode above 2^63-1 that an INTEGER column made floating point.
	execOn(t, artifact, "INSERT INTO ext_assets (inode, mtime, extra_info, outer_file_uuid, asset_id, component_type, member_path_json) VALUES ('18446744073709551000', 5, 'host:/data', 'u5', 'u5', 'file', '[]')")
	db, _ := sql.Open("sqlite", sqliteuri.File(artifact, "mode=ro"))
	var typ string
	db.QueryRow("SELECT typeof(inode) FROM ext_assets WHERE asset_id = 'u5'").Scan(&typ)
	db.Close()
	if typ != "real" {
		t.Fatalf("the test's inode is %s, want real", typ)
	}
	spread := Spread{Top: filepath.Join(dir, "spread"), Prefix: Prefix, Fsid: "host"}
	st, err := LoadSpread(spread, artifact)
	if err == nil || !strings.Contains(err.Error(), "1 of its records have an inode this version cannot read") || st.Files != 0 {
		t.Fatalf("want a refusal: %+v %v", st, err)
	}
	if _, err := os.Stat(spread.Path(101)); !os.IsNotExist(err) {
		t.Fatalf("a spread db was written: %v", err)
	}
}

// The index decides which records of the artifact go, so a fold reads it
// whole or not at all. A folder it cannot enter, an index root that is
// gone (not mounted), a db.db that is no database, or an entry whose inode
// is no number stops the fold with a sentence: nothing is dropped, both
// artifacts stay, and the write after the repair folds as it should.
func TestFoldEarlierStopsOnAnIndexItCannotRead(t *testing.T) {
	cases := []struct {
		name         string
		why          string
		break_, mend func(t *testing.T, ix string)
	}{
		{"a folder at mode 0", "permission denied",
			func(t *testing.T, ix string) { os.Chmod(filepath.Join(ix, "sub"), 0) },
			func(t *testing.T, ix string) { os.Chmod(filepath.Join(ix, "sub"), 0o755) }},
		{"a root that is gone", "has no db.db at its top",
			func(t *testing.T, ix string) { os.Rename(ix, ix+".away") },
			func(t *testing.T, ix string) { os.Rename(ix+".away", ix) }},
		{"a db.db that is no database", "cannot be read",
			func(t *testing.T, ix string) {
				p := filepath.Join(ix, "sub", "db.db")
				os.Rename(p, p+".kept")
				os.WriteFile(p, []byte(strings.Repeat("not a database ", 100)), 0o644)
			},
			func(t *testing.T, ix string) {
				p := filepath.Join(ix, "sub", "db.db")
				os.Rename(p+".kept", p)
			}},
		{"an entry whose inode is no number", "1 of its entries have an inode that cannot be read",
			func(t *testing.T, ix string) {
				execIn(t, filepath.Join(ix, "sub"), "INSERT INTO entries VALUES ('odd', 'f', 'no inode', 420, 1, 1, 70, 10)")
			},
			func(t *testing.T, ix string) {
				execIn(t, filepath.Join(ix, "sub"), "DELETE FROM entries WHERE name = 'odd'")
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.name == "a folder at mode 0" && os.Geteuid() == 0 {
				t.Skip("root enters a folder at mode 0")
			}
			dir := t.TempDir()
			ix := filepath.Join(dir, "ix")
			fakeDir(t, ix, 1, 1, [][5]int64{{101, 10, 1, 1, 0o644}, {102, 20, 1, 1, 0o644}})
			fakeDir(t, filepath.Join(ix, "sub"), 1, 1, [][5]int64{{103, 30, 1, 1, 0o644}})
			artifact := filepath.Join(dir, ArtifactFile)
			// 104 went from the index; 103 is in the folder that breaks.
			foldArtifact(t, artifact, 1000, map[Version]string{{101, 10}: "heron colony", {102, 20}: "kestrel survey", {103, 30}: "osprey nest", {104, 40}: "gone file"})
			earlier := filepath.Join(dir, EarlierArtifactFile)
			foldArtifact(t, earlier, 2000, map[Version]string{{103, 30}: "osprey nest"})
			integerInodes(t, earlier)
			before, _ := versionsIn(t, artifact)

			c.break_(t, ix)
			st, err := FoldEarlier(artifact, earlier, Prefix, ix)
			c.mend(t, ix)
			if err == nil || !strings.Contains(err.Error(), "cannot all be read") || !strings.Contains(err.Error(), c.why) {
				t.Fatalf("want the fold stopped with a sentence (%q): %+v %v", c.why, st, err)
			}
			if after, _ := versionsIn(t, artifact); len(after) != len(before) {
				t.Fatalf("records went: %v, was %v", after, before)
			}
			if _, err := os.Stat(earlier); err != nil {
				t.Fatalf("the earlier artifact went: %v", err)
			}

			// After the repair: 103 taken, 104 dropped.
			st, err = FoldEarlier(artifact, earlier, Prefix, ix)
			if err != nil || st.Taken != 1 || st.Dropped != 1 {
				t.Fatalf("after the repair: %+v %v", st, err)
			}
			got, text := versionsIn(t, artifact)
			if len(got) != 3 || got[Version{103, 30}] != "osprey nest" || !text {
				t.Fatalf("after the repair: %v (all text: %v)", got, text)
			}
		})
	}
}

// A library converted here with vectors leaves, at the artifact name a
// Studio before this one knows, the one vector row it counts before it
// writes the shards with vectors: going back keeps them. The next write
// here takes nothing from it, and keeps it.
func TestConvertTreeKeepsVectorsForAnEarlierStudio(t *testing.T) {
	bin := convertBin(t)
	files := map[string]string{"heron.txt": "the heron colony nests by the river", "kestrel.txt": "kestrel survey of the moor"}
	src, tree := studioTree(t, bin, files, nil, map[string]int{"heron.txt": 3})
	lib := filepath.Join(t.TempDir(), ".extdb")
	o := ConvertOptions{Dir: lib, Source: src, GufiBin: bin, Vectors: true}
	rep, err := ConvertTree(context.Background(), tree, o)
	if err != nil || rep.Vectors != 1 || rep.Error != "" {
		t.Fatalf("%v (%+v)", err, rep)
	}
	earlier := filepath.Join(lib, EarlierArtifactFile)
	// What v1.235's artifactVectors asks of it.
	counted := func() int {
		t.Helper()
		db, err := sql.Open("sqlite", sqliteuri.File(earlier, "mode=ro"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		n := -1
		db.QueryRow("SELECT count(*) FROM studio_vectors").Scan(&n)
		return n
	}
	if n := counted(); n != 1 {
		t.Fatalf("%s counts %d vectors, want 1", EarlierArtifactFile, n)
	}
	if holdsFiles(earlier) {
		t.Error("the mark records a file")
	}
	again, err := ConvertTree(context.Background(), tree, o)
	if err != nil || again.Files != 2 || again.Vectors != 1 || again.Error != "" {
		t.Fatalf("the next write: %v (%+v)", err, again)
	}
	if n := counted(); n != 1 {
		t.Errorf("after the next write, %s counts %d vectors", EarlierArtifactFile, n)
	}
	// With no artifact, the mark does not become it.
	none := filepath.Join(t.TempDir(), ArtifactFile)
	if st, err := FoldEarlier(none, earlier, Prefix, tree); err != nil || st.Moved {
		t.Fatalf("fold of the mark: %+v %v", st, err)
	}
	if _, err := os.Stat(none); err == nil {
		t.Error("the mark became the artifact")
	}

	// A library with no vectors gets none.
	src2, tree2 := studioTree(t, bin, files, nil, nil)
	lib2 := filepath.Join(t.TempDir(), ".extdb")
	if _, err := ConvertTree(context.Background(), tree2, ConvertOptions{Dir: lib2, Source: src2, GufiBin: bin, Vectors: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(lib2, EarlierArtifactFile)); err == nil {
		t.Error("a library with no vectors got the mark")
	}
}
