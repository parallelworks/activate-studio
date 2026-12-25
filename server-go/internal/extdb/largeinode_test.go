package extdb

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// exec runs statements on a folder's db.db.
func execIn(t *testing.T, dir string, stmts ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, "db.db"))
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

// A Samba share on macOS gives inodes above 2^63-1 (the server's file ids,
// whose top bit Samba sets), which GUFI writes as unsigned text. Since the
// inode of GUFI's common schema is text too, such a file is written like
// any other: its records carry the inode exactly, in the spread tree db
// its unsigned digits name, and its folder's words may be dropped once the
// shards hold it. A words row whose inode is no longer the entry's is
// still left, with why, and its folder may not be dropped.
func TestExportWritesLargeInodes(t *testing.T) {
	ix := filepath.Join(t.TempDir(), "ix")
	uid, gid := int64(os.Getuid()), int64(os.Getgid())
	sub := filepath.Join(ix, "Staffing Plans")
	other := filepath.Join(ix, "other")
	fakeDir(t, ix, uid, gid, [][5]int64{{101, 10, uid, gid, 0o644}})
	fakeDir(t, sub, uid, gid, [][5]int64{{102, 20, uid, gid, 0o644}})
	fakeDir(t, other, uid, gid, [][5]int64{{103, 30, uid, gid, 0o644}})
	const big = "9223372036885483337"
	execIn(t, ix,
		"INSERT INTO entries VALUES ('plan.pptx', 'f', '"+big+"', 420, 0, 0, 40, 10)",
		"CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf)",
		"INSERT INTO words VALUES ('101', 'f101', 'the heron colony'), ('"+big+"', 'plan.pptx', 'staffing plan zebrafinch')")
	execIn(t, sub,
		"CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf)",
		"INSERT INTO words VALUES ('999', 'f102', 'replaced since')")
	execIn(t, other,
		"CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf)",
		"INSERT INTO words VALUES ('103', 'f103', 'kestrel survey')")
	files, _, _, err := readEntries(filepath.Join(ix, "db.db"))
	if err != nil || len(files) != 2 || files[1].Name != "plan.pptx" || files[1].Inode != 9223372036885483337 {
		t.Fatalf("entries %+v %v", files, err)
	}
	dir := t.TempDir()
	art := filepath.Join(dir, "ext-text.db")
	st, err := ExportTree(context.Background(), ix, art, ExportOptions{Fsid: "host:/data"})
	if err != nil {
		t.Fatal(err)
	}
	if st.Put != 3 || st.Left != 1 || st.LeftDirs[""] || !st.LeftDirs["Staffing Plans"] || st.LeftDirs["other"] {
		t.Fatalf("%+v", st)
	}
	if len(st.Kept) != 1 || st.Kept[0].Path != "Staffing Plans/f102" || st.Kept[0].Why != WhyInodeChanged {
		t.Errorf("kept %+v", st.Kept)
	}
	all := []string{ix, sub, other}
	// Before the shards are written, no folder's text is in them.
	if drop, held, _ := Droppable(ix, all, st); len(drop) != 0 || !strings.Contains(held[other], "hold 0 of the 1 files") {
		t.Errorf("before the shards: %v %v", drop, held)
	}
	a, err := Create(art)
	if err != nil {
		t.Fatal(err)
	}
	states, _ := a.States()
	a.Close()
	if states[Key{Inode: 9223372036885483337, Mtime: 40, ExtraInfo: "host:/data"}] != StateText {
		t.Errorf("the large inode's state: %v", states)
	}
	spread := Spread{Top: filepath.Join(dir, "spread"), Prefix: Prefix, Fsid: FsidFolder("host:/data")}
	if _, err := LoadSpreadSince(spread, art, st.Since); err != nil {
		t.Fatal(err)
	}
	// The spread tree db of the large inode is the one its digits name,
	// and it keeps the inode as text, exactly.
	sp := spread.Path(9223372036885483337)
	if !strings.HasSuffix(sp, filepath.Join("37", "33", "48.db")) {
		t.Errorf("spread db %s", sp)
	}
	db, err := sql.Open("sqlite", sp)
	if err != nil {
		t.Fatal(err)
	}
	var ino, typ string
	db.QueryRow("SELECT inode, typeof(inode) FROM ext_assets").Scan(&ino, &typ)
	db.Close()
	if ino != big || typ != "text" {
		t.Errorf("spread db inode %q (%s), want %s as text", ino, typ, big)
	}
	sh, err := FillShards(spread, ix, "host:/data")
	if err != nil {
		t.Fatal(err)
	}
	if sh.Files != 3 {
		t.Errorf("shards hold %d files, want 3: %+v", sh.Files, sh)
	}
	if got := ShardInodes(ix); len(got) != 2 {
		t.Errorf("the top folder's shards hold %v", got)
	}
	// The folder whose words row names a replaced file keeps its words.
	drop, held, unread := Droppable(ix, all, st)
	if len(unread) != 0 || len(drop) != 2 || drop[0] != ix || drop[1] != other || len(held) != 0 {
		t.Errorf("after: %v %v", drop, held)
	}
}
