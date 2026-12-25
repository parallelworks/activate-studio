package libapi

import (
	"context"
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extdb"
	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// smbInode is an inode as macOS smbfs shows a Samba share's file: the
// server's file id, whose top bit Samba sets, above 2^63-1.
const smbInode = "9223372036885483337"

// setInode gives a file of an index folder the inode a Samba share gives,
// in its entry and its words row, as a build over such a share writes them.
func setInode(t *testing.T, dbFile, name, ino string) {
	t.Helper()
	os.Chmod(dbFile, 0o644)
	os.Chmod(filepath.Dir(dbFile), 0o755)
	db, err := sql.Open("sqlite", sqliteuri.File(dbFile, ""))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{"UPDATE entries SET inode = ? WHERE name = ?", "UPDATE words SET tinode = ? WHERE fname = ?"} {
		if _, err := db.Exec(q, ino, name); err != nil {
			t.Fatal(err)
		}
	}
}

// buildSMB builds a folder library whose Staffing Plans/plan.md has the
// inode a Samba share gives, and returns its id, index and source.
func (f *buildFixture) buildSMB() (id, tree, src string) {
	t := f.t
	t.Helper()
	src = filepath.Join(f.dir, "share", "HPC")
	put(t, filepath.Join(src, "b.txt"), "quarterly figures for the kestrel survey")
	put(t, filepath.Join(src, "Staffing Plans", "plan.md"), "# Plan\n\nthe zebrafinch staffing plan\n")
	code, b := f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": src, "indexRoot": filepath.Join(f.dir, "indexes", "hpc"), "label": "HPC", "create": true})
	if code != 200 {
		t.Fatalf("build: %d %v", code, b)
	}
	id = b["library"].(map[string]any)["id"].(string)
	if l := f.waitReady(id); l["build"].(map[string]any)["state"] != "ready" {
		t.Fatalf("build: %v", l["build"])
	}
	tree = f.library(id)["indexRoot"].(string)
	setInode(t, filepath.Join(tree, "Staffing Plans", "db.db"), "plan.md", smbInode)
	return id, tree, src
}

// waitExt waits for a library's writes in GUFI's format to end: none
// waits or runs for three times extDelay, since a write's own changes to
// the index can schedule another.
func (f *buildFixture) waitExt(id string) map[string]any {
	var st map[string]any
	quiet := time.Time{}
	for i := 0; i < 600; i++ {
		st = f.extStatus(id)
		if st["writing"] == false && st["format"] == "ext" && !f.s.builds.extWriting(id) {
			if quiet.IsZero() {
				quiet = time.Now()
			} else if time.Since(quiet) > 3*extDelay {
				break
			}
		} else {
			quiet = time.Time{}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return st
}

// shardInode is the inode, and its type, of the first ext_assets row of a
// folder's shards.
func shardInode(t *testing.T, dir string) (string, string) {
	t.Helper()
	for _, s := range shardsIn(t, dir) {
		db, err := sql.Open("sqlite", sqliteuri.File(filepath.Join(dir, s), "mode=ro"))
		if err != nil {
			t.Fatal(err)
		}
		var ino, typ string
		err = db.QueryRow("SELECT inode, typeof(inode) FROM ext_assets LIMIT 1").Scan(&ino, &typ)
		db.Close()
		if err == nil {
			return ino, typ
		}
	}
	return "", ""
}

// A folder library on a Samba share, on macOS: its files' inodes are
// above 2^63-1. GUFI's common schema keeps the inode as text now, so
// writing it in GUFI's format puts every file's text in the shards, the
// large inode exactly, drops the Studio's own tables, and search finds
// all of it. A library that lost text another way says so on its card:
// documents read whose text the index holds in neither format.
func TestExtdbWriteLargeInodes(t *testing.T) {
	f := newBuildFixture(t)
	id, tree, src := f.buildSMB()
	plans := filepath.Join(tree, "Staffing Plans", "db.db")

	f.setPreview(true)
	if code, b := f.call("POST", "/api/extdb/"+id+"/write", nil); code != 200 {
		t.Fatalf("write now: %d %v", code, b)
	}
	st := f.waitExt(id)
	if st["files"] != float64(2) || st["kept"] != nil || st["error"] != nil {
		t.Fatalf("status: %v", st)
	}
	if left := studioTablesLeft(t, tree); len(left) != 0 {
		t.Fatalf("own tables left in %v", left)
	}
	if ino, typ := shardInode(t, filepath.Dir(plans)); ino != smbInode || typ != "text" {
		t.Errorf("the shard keeps inode %q (%s), want %s as text", ino, typ, smbInode)
	}
	for q, want := range map[string]string{"zebrafinch": "Staffing Plans/plan.md", "kestrel": "b.txt"} {
		if got := f.hits(q, id); !slices.Equal(got, []string{want}) {
			t.Errorf("search for %s: %v", q, got)
		}
	}
	if got := f.library(id)["build"].(map[string]any)["notIndexed"]; got != nil {
		t.Errorf("notIndexed %v with every text written", got)
	}

	// A document read whose text the index holds in neither format (its
	// folder's words dropped, its shards without it): the card says so.
	cache := f.s.Reg.AddedDef(id).Build.CacheRoot
	put(t, filepath.Join(src, "Staffing Plans", "budget.pptx"), "a document")
	put(t, extract.CacheFile(cache, "Staffing Plans/budget.pptx"), "the budget for the zebrafinch plan\n")
	db, _ := sql.Open("sqlite", sqliteuri.File(plans, ""))
	if _, err := db.Exec("INSERT INTO entries (name, type, inode, mtime) VALUES ('budget.pptx', 'f', '18446744073709551610', 1)"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	l, _ := f.s.builds.extLibrary(id)
	f.s.builds.extTextCheck(l)
	if got := f.library(id)["build"].(map[string]any)["notIndexed"]; got != float64(1) {
		t.Errorf("notIndexed %v, want 1", got)
	}
	n, list := textNotInIndex(tree, cache)
	if n != 1 || list[0].Path != "Staffing Plans/budget.pptx" || !strings.Contains(list[0].Reason, "no words table") {
		t.Errorf("not in the index: %d %+v", n, list)
	}
}

// toIntegerInodes makes a db the Studio wrote what an earlier Studio
// wrote: ext_assets and studio_extract_files with INTEGER inodes, and
// ext_bm25's inodes as integers.
func toIntegerInodes(t *testing.T, file string) {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteuri.File(file, ""))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var views []string
	rows, _ := db.Query("SELECT name FROM sqlite_master WHERE type = 'view'")
	for rows.Next() {
		var v string
		rows.Scan(&v)
		views = append(views, v)
	}
	rows.Close()
	stmts := []string{}
	for _, v := range views {
		stmts = append(stmts, "DROP VIEW "+v)
	}
	var has int
	db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'studio_extract_files'").Scan(&has)
	stmts = append(stmts,
		"ALTER TABLE ext_assets RENAME TO a_old",
		"CREATE TABLE ext_assets (inode INTEGER NOT NULL,mtime INTEGER NOT NULL,extra_info TEXT,outer_file_uuid TEXT NOT NULL,asset_id TEXT PRIMARY KEY,component_type TEXT NOT NULL,member_path_json TEXT NOT NULL,file_metadata TEXT,indexing_provenance TEXT,mimetype TEXT,asset_route TEXT)",
		"INSERT INTO ext_assets SELECT * FROM a_old", "DROP TABLE a_old",
		"UPDATE ext_bm25 SET inode = CAST(inode AS INTEGER)")
	if has > 0 {
		stmts = append(stmts,
			"ALTER TABLE studio_extract_files RENAME TO f_old",
			"CREATE TABLE studio_extract_files (inode INTEGER NOT NULL, mtime INTEGER NOT NULL, extra_info TEXT NOT NULL, size INTEGER, state TEXT NOT NULL, reader TEXT, chunks INTEGER NOT NULL DEFAULT 0, chars INTEGER NOT NULL DEFAULT 0, error TEXT, at INTEGER NOT NULL, PRIMARY KEY (inode, mtime, extra_info)) WITHOUT ROWID",
			"INSERT INTO studio_extract_files SELECT * FROM f_old", "DROP TABLE f_old")
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("%s: %s: %v", file, s, err)
		}
	}
}

// A folder library on a Samba share written in GUFI's format by a Studio
// before inodes were text there (v1.227 to this change): its records have
// INTEGER inodes, and the file whose inode is above 2^63-1 kept its text
// in its folder's words, counted on the record. At start that folder is
// written once: the file goes into its shards, the artifact and spread
// tree move to text inodes as they are written, the words go, search
// finds both files, and a second start writes nothing.
func TestExtdbStartWritesKeptLargeInodes(t *testing.T) {
	f := newBuildFixture(t)
	id, tree, _ := f.buildSMB()
	f.setPreview(true)
	b := f.s.builds
	plansDir := filepath.Join(tree, "Staffing Plans")

	// What the earlier write left: b.txt in its shards, plan.md's words
	// in Staffing Plans/db.db and no shard there, and its records with
	// INTEGER inodes.
	db, _ := sql.Open("sqlite", sqliteuri.File(filepath.Join(plansDir, "db.db"), ""))
	var words string
	db.QueryRow("SELECT wordf FROM words").Scan(&words)
	db.Close()
	if code, r := f.call("POST", "/api/extdb/"+id+"/write", nil); code != 200 {
		t.Fatalf("write now: %d %v", code, r)
	}
	f.waitExt(id)
	// No write while the earlier state is made.
	was := extDelay
	extDelay = time.Hour
	for _, s := range shardsIn(t, plansDir) {
		os.Remove(filepath.Join(plansDir, s))
	}
	db, _ = sql.Open("sqlite", sqliteuri.File(filepath.Join(plansDir, "db.db"), ""))
	for _, q := range []string{"CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf)", "INSERT INTO words VALUES ('" + smbInode + "', 'plan.md', '" + strings.ReplaceAll(words, "'", "''") + "')"} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	dir := b.extDir(id)
	// The earlier write held no record of plan.md.
	dropLarge := func(file string) {
		db, _ := sql.Open("sqlite", sqliteuri.File(file, ""))
		defer db.Close()
		large := "SELECT asset_id FROM ext_assets WHERE inode = '" + smbInode + "'"
		for _, q := range []string{"DELETE FROM ext_bm25 WHERE asset_id IN (" + large + ")", "DELETE FROM studio_vectors WHERE asset_id IN (" + large + ")",
			"DELETE FROM ext_assets WHERE inode = '" + smbInode + "'", "DELETE FROM studio_extract_files WHERE inode = '" + smbInode + "'"} {
			db.Exec(q)
		}
	}
	// Its artifact, under the name it had then.
	earlier := filepath.Join(dir, extdb.EarlierArtifactFile)
	if err := os.Rename(filepath.Join(dir, extdb.ArtifactFile), earlier); err != nil {
		t.Fatal(err)
	}
	dropLarge(earlier)
	toIntegerInodes(t, earlier)
	var spreadDBs []string
	filepath.WalkDir(filepath.Join(dir, "spread"), func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".db") && filepath.Base(p) != "fsid.db" && filepath.Base(p) != "extdbprefix.db" {
			spreadDBs = append(spreadDBs, p)
		}
		return nil
	})
	for _, p := range spreadDBs {
		dropLarge(p)
		toIntegerInodes(t, p)
	}
	// The top folder's shard, as the earlier write left it: searched as
	// it is, never written again here.
	top := shardsIn(t, tree)
	if len(top) == 0 {
		t.Fatal("the top folder has no shard")
	}
	for _, s := range top {
		toIntegerInodes(t, filepath.Join(tree, s))
	}
	rec := b.extRecordOf(id)
	rec.Kept, rec.TextInodes, rec.Files = 1, false, 1
	if err := b.saveExtRecord(id, rec); err != nil {
		t.Fatal(err)
	}
	if got := f.hits("kestrel", id); !slices.Equal(got, []string{"b.txt"}) {
		t.Fatalf("before: kestrel %v", got)
	}

	extDelay = was
	wasEarlier := extEarlierDelay
	extEarlierDelay = 0
	defer func() { extEarlierDelay = wasEarlier }()
	b.extConvertEarlier(context.Background())
	time.Sleep(200 * time.Millisecond)
	st := f.waitExt(id)
	if st["files"] != float64(2) || st["kept"] != nil {
		t.Fatalf("status after start: %v", st)
	}
	if left := studioTablesLeft(t, tree); len(left) != 0 {
		t.Errorf("own tables left in %v", left)
	}
	if ino, typ := shardInode(t, plansDir); ino != smbInode || typ != "text" {
		t.Errorf("the new shard keeps inode %q (%s), want %s as text", ino, typ, smbInode)
	}
	if _, typ := shardInode(t, tree); typ != "integer" {
		t.Errorf("the top folder's shard was written again (inode %s)", typ)
	}
	if _, err := os.Stat(earlier); !os.IsNotExist(err) {
		t.Errorf("the earlier artifact is still there: %v", err)
	}
	for _, p := range []string{filepath.Join(dir, extdb.ArtifactFile)} {
		db, _ := sql.Open("sqlite", sqliteuri.File(p, "mode=ro"))
		var typ string
		db.QueryRow("SELECT type FROM pragma_table_info('ext_assets') WHERE name = 'inode'").Scan(&typ)
		db.Close()
		if typ != "TEXT" {
			t.Errorf("%s: ext_assets.inode is %s after its write, want TEXT", p, typ)
		}
	}
	for q, want := range map[string]string{"zebrafinch": "Staffing Plans/plan.md", "kestrel": "b.txt"} {
		if got := f.hits(q, id); !slices.Equal(got, []string{want}) {
			t.Errorf("search for %s: %v", q, got)
		}
	}
	if rec := b.extRecordOf(id); !rec.TextInodes || rec.Kept != 0 {
		t.Errorf("record after: %+v", rec)
	}

	// A second start finds nothing to write.
	before := b.extRecordOf(id).WrittenAt
	time.Sleep(1100 * time.Millisecond)
	b.extConvertEarlier(context.Background())
	time.Sleep(300 * time.Millisecond)
	if b.extWriting(id) || b.extRecordOf(id).WrittenAt != before {
		t.Errorf("a second start wrote it again")
	}
}
