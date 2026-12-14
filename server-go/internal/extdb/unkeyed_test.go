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
// whose top bit Samba sets), which GUFI writes as unsigned text. No record
// in GUFI's format can key such a file, and none of its text was put; the
// export said nothing and its caller dropped the folder's words. Now the
// file is left, with why, and its folder may not be dropped; so is a words
// row whose inode is no longer the entry's. A folder whose shards hold all
// its text may be dropped; one whose shards do not, may not.
func TestExportLeavesTextItCannotKey(t *testing.T) {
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
	if _, unkeyed, _, _, err := readEntries(filepath.Join(ix, "db.db")); err != nil || unkeyed[9223372036885483337] != "plan.pptx" {
		t.Fatalf("unkeyed %v %v", unkeyed, err)
	}
	dir := t.TempDir()
	art := filepath.Join(dir, "ext-text.db")
	st, err := ExportTree(context.Background(), ix, art, ExportOptions{Fsid: "host:/data"})
	if err != nil {
		t.Fatal(err)
	}
	if st.Put != 2 || st.Left != 2 || !st.LeftDirs[""] || !st.LeftDirs["Staffing Plans"] || st.LeftDirs["other"] {
		t.Fatalf("%+v", st)
	}
	why := map[string]string{}
	for _, k := range st.Kept {
		why[k.Path] = k.Why
	}
	if why["plan.pptx"] != WhyInodeTooLarge || why["Staffing Plans/f102"] != WhyInodeChanged {
		t.Errorf("kept %+v", st.Kept)
	}
	all := []string{ix, sub, other}
	// Before the shards are written, no folder's text is in them.
	if drop, held := Droppable(ix, all, st); len(drop) != 0 || !strings.Contains(held[other], "hold 0 of the 1 files") {
		t.Errorf("before the shards: %v %v", drop, held)
	}
	spread := Spread{Top: filepath.Join(dir, "spread"), Prefix: Prefix, Fsid: FsidFolder("host:/data")}
	if _, err := LoadSpreadSince(spread, art, st.Since); err != nil {
		t.Fatal(err)
	}
	if _, err := FillShards(spread, ix, "host:/data"); err != nil {
		t.Fatal(err)
	}
	if drop, held := Droppable(ix, all, st); len(drop) != 1 || drop[0] != other || len(held) != 0 {
		t.Errorf("after: %v %v", drop, held)
	}
}
