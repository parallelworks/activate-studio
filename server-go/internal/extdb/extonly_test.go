package extdb

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// With Only, a fill writes the shards of the folders it names and leaves
// every other folder's as they are, counting them still, so the totals
// are the whole tree's.
func TestFillShardsOnlyTheFoldersNamed(t *testing.T) {
	art := artifactWith(t, map[Key]string{
		{Inode: 101, Mtime: 10, ExtraInfo: "fs1"}: "the heron colony",
		{Inode: 201, Mtime: 20, ExtraInfo: "fs1"}: "the kestrel survey",
	})
	s := Spread{Top: filepath.Join(t.TempDir(), "spread"), Prefix: Prefix, Fsid: "fs1"}
	if _, err := LoadSpread(s, art); err != nil {
		t.Fatal(err)
	}
	ix := t.TempDir()
	uid, gid := int64(os.Getuid()), int64(os.Getgid())
	a, b := filepath.Join(ix, "a"), filepath.Join(ix, "b")
	fakeDir(t, ix, uid, gid, nil)
	fakeDir(t, a, uid, gid, [][5]int64{{101, 10, uid, gid, 0o644}})
	fakeDir(t, b, uid, gid, [][5]int64{{201, 20, uid, gid, 0o644}})
	all, err := FillShardsWith(s, ix, "fs1", ShardOptions{})
	if err != nil || all.Files != 2 || all.Shards != 2 {
		t.Fatalf("whole: %+v %v", all, err)
	}
	at := func(dir string) time.Time {
		st, err := os.Stat(filepath.Join(dir, "ext_ur.db"))
		if err != nil {
			t.Fatal(err)
		}
		return st.ModTime()
	}
	old := time.Now().Add(-time.Hour)
	for _, d := range []string{a, b} {
		os.Chtimes(filepath.Join(d, "ext_ur.db"), old, old)
	}
	some, err := FillShardsWith(s, ix, "fs1", ShardOptions{Only: func(dir string) bool { return dir == a }})
	if err != nil || some.Files != 2 || some.Shards != 2 {
		t.Fatalf("a alone: %+v %v", some, err)
	}
	if !at(b).Equal(old) {
		t.Error("b's shard was written again")
	}
	if at(a).Equal(old) {
		t.Error("a's shard was not written")
	}
}

// A file whose text is in the artifact but no longer in the index's words
// (dropped once it was converted) gets the vectors its index gained since,
// with the artifact's passages and nothing read from it.
func TestExportVectorsOfAFileWithoutWords(t *testing.T) {
	bin := vecSqlite3(t)
	ix := filepath.Join(t.TempDir(), "ix")
	uid, gid := int64(os.Getuid()), int64(os.Getgid())
	fakeDir(t, ix, uid, gid, [][5]int64{{101, 10, uid, gid, 0o644}})
	run := func(q string) {
		t.Helper()
		if out, err := exec.Command(bin, filepath.Join(ix, "db.db"), q).CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
			t.Fatalf("%s %v", out, err)
		}
	}
	run("CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf); INSERT INTO words VALUES ('101', 'f101', 'the heron colony');")
	art := filepath.Join(t.TempDir(), "ext-text.db")
	o := ExportOptions{Fsid: "host:/data", Route: func(string) string { return "text" }}
	if st, err := ExportTree(context.Background(), ix, art, o); err != nil || st.Put != 1 || st.Vectors != 0 {
		t.Fatalf("text: %+v %v", st, err)
	}
	run(strings.Join([]string{
		"DROP TABLE words;",
		"CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT);",
		"INSERT INTO gchunks VALUES (1, '101', 'f101', 0, 'the heron colony', 'h1');",
		"CREATE VIRTUAL TABLE gvec USING vec0(cid INTEGER PRIMARY KEY, fp384 float[384]);",
		"INSERT INTO gvec VALUES (1, '" + unit(3) + "');",
		"CREATE TABLE gvecmodel (model TEXT); INSERT INTO gvecmodel VALUES ('minilm384');",
	}, "\n"))
	o.Vectors = true
	st, err := ExportTree(context.Background(), ix, art, o)
	if err != nil || st.Put != 1 || st.Vectors != 1 {
		t.Fatalf("vectors: %+v %v", st, err)
	}
	db, _ := sql.Open("sqlite", "file:"+art+"?mode=ro")
	defer db.Close()
	var content, chunk string
	db.QueryRow("SELECT group_concat(content, '|') FROM ext_bm25").Scan(&content)
	db.QueryRow("SELECT group_concat(chunk_content, '|') FROM studio_vectors").Scan(&chunk)
	if content != "the heron colony" || chunk != "the heron colony" {
		t.Errorf("text %q, passage %q", content, chunk)
	}
	if st, err := ExportTree(context.Background(), ix, art, o); err != nil || st.Put != 0 {
		t.Errorf("again: %+v %v", st, err)
	}
}
