package libapi

import (
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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

// A folder library on a Samba share, on macOS: its files' inodes are
// above 2^63-1, which no record in GUFI's format can key. Writing it in
// GUFI's format wrote none of their text and then dropped the Studio's
// own tables, so the index had no text at all and nothing said so. Now
// a folder whose text was not written keeps its tables, search finds that
// text, the record counts it and says why, and the other folders are
// written as before. A library that lost its text that way says so on its
// card: documents read whose text the index holds in neither format.
func TestExtdbWriteKeepsTextItCannotKey(t *testing.T) {
	f := newBuildFixture(t)
	src := filepath.Join(f.dir, "share", "HPC")
	put(t, filepath.Join(src, "b.txt"), "quarterly figures for the kestrel survey")
	put(t, filepath.Join(src, "Staffing Plans", "plan.md"), "# Plan\n\nthe zebrafinch staffing plan\n")
	code, b := f.call("POST", "/api/libraries/build", map[string]any{"sourceRoot": src, "indexRoot": filepath.Join(f.dir, "indexes", "hpc"), "label": "HPC", "create": true})
	if code != 200 {
		t.Fatalf("build: %d %v", code, b)
	}
	id := b["library"].(map[string]any)["id"].(string)
	if l := f.waitReady(id); l["build"].(map[string]any)["state"] != "ready" {
		t.Fatalf("build: %v", l["build"])
	}
	tree := f.library(id)["indexRoot"].(string)
	plans := filepath.Join(tree, "Staffing Plans", "db.db")
	setInode(t, plans, "plan.md", smbInode)

	f.setPreview(true)
	if code, b := f.call("POST", "/api/extdb/"+id+"/write", nil); code != 200 {
		t.Fatalf("write now: %d %v", code, b)
	}
	var st map[string]any
	for i := 0; i < 300; i++ {
		if st = f.extStatus(id); st["writing"] == false && st["format"] == "ext" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if st["files"] != float64(1) || st["kept"] != float64(1) || !strings.Contains(st["error"].(string), "1 file keeps its text in the index's own tables") {
		t.Fatalf("status: %v", st)
	}
	if left := studioTablesLeft(t, tree); !slices.Equal(left, []string{filepath.Join("Staffing Plans", "db.db")}) {
		t.Fatalf("own tables left in %v", left)
	}
	for q, want := range map[string]string{"zebrafinch": "Staffing Plans/plan.md", "kestrel": "b.txt"} {
		if got := f.hits(q, id); !slices.Equal(got, []string{want}) {
			t.Errorf("search for %s: %v", q, got)
		}
	}
	if got := f.library(id)["build"].(map[string]any)["notIndexed"]; got != nil {
		t.Errorf("notIndexed %v with the text kept", got)
	}

	// An earlier Studio's write dropped that folder's words: the document
	// it read has no text in the index, and the card says so.
	cache := f.s.Reg.AddedDef(id).Build.CacheRoot
	put(t, filepath.Join(src, "Staffing Plans", "budget.pptx"), "a document")
	put(t, extract.CacheFile(cache, "Staffing Plans/budget.pptx"), "the budget for the zebrafinch plan\n")
	db, _ := sql.Open("sqlite", sqliteuri.File(plans, ""))
	for _, q := range []string{"INSERT INTO entries (name, type, inode, mtime) VALUES ('budget.pptx', 'f', '" + smbInode + "1', 1)", "DROP TABLE words"} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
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
	if _, err := os.Stat(plans); err != nil {
		t.Fatal(err)
	}
}
