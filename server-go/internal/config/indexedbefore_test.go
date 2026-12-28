package config

import (
	"os"
	"path/filepath"
	"testing"
)

// The main folder was indexed before where its index has its top database
// and the mark names it, or there is no mark; a mark naming another folder
// of the same base name does not count, and the mark of INDEX_DIR is read
// before INDEX_BASE's.
func TestMainIndexedBefore(t *testing.T) {
	dir := t.TempDir()
	kb := filepath.Join(dir, "notes")
	base, idx := filepath.Join(dir, "base"), filepath.Join(dir, "idx")
	gufi := filepath.Join(idx, "gufi", "notes")
	mark := func(d, folder string) {
		os.MkdirAll(d, 0o755)
		os.WriteFile(filepath.Join(d, RootMarkName), []byte(folder+"\n"), 0o644)
	}
	if MainIndexedBefore(kb, gufi, idx, base) {
		t.Fatal("no index")
	}
	os.MkdirAll(gufi, 0o755)
	if MainIndexedBefore(kb, gufi, idx, base) {
		t.Fatal("an index folder with no database")
	}
	os.WriteFile(filepath.Join(gufi, "db.db"), nil, 0o644)
	if !MainIndexedBefore(kb, gufi, idx, base) {
		t.Fatal("an index from before the mark")
	}
	mark(base, filepath.Join(dir, "other", "notes"))
	if MainIndexedBefore(kb, gufi, idx, base) {
		t.Fatal("the old mark names another folder of the same name")
	}
	mark(idx, kb)
	if !MainIndexedBefore(kb, gufi, idx, base) {
		t.Fatal("the mark of INDEX_DIR names this folder")
	}
	mark(idx, filepath.Join(dir, "other", "notes"))
	if MainIndexedBefore(kb, gufi, idx, base) {
		t.Fatal("the mark names another folder of the same name")
	}
	if MainIndexedBefore(kb, "", idx, base) {
		t.Fatal("no index tree named")
	}
}
