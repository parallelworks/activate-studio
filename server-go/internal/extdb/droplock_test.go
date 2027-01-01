package extdb

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// dropBins are the ways the drop runs: here (no gufi_sqlite3), and with
// gufi_sqlite3 where the tests have one.
func dropBins(t *testing.T) map[string]string {
	t.Helper()
	bins := map[string]string{"here": ""}
	dir := os.Getenv("STUDIO_GUFI_BIN")
	if dir == "" {
		dir = "/opt/gufi/bin"
	}
	bin := filepath.Join(dir, "gufi_sqlite3")
	if out, err := exec.Command(bin, ":memory:", "SELECT 1;").CombinedOutput(); err == nil && !strings.Contains(string(out), "Error") {
		bins["gufi_sqlite3"] = bin
	}
	return bins
}

// studioDB writes a db.db with GUFI's entries and the Studio's words,
// enough of them that dropping them gives pages back.
func studioDB(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", sqliteuri.File(path, ""))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA synchronous = OFF; BEGIN; CREATE TABLE entries (name TEXT, inode TEXT); INSERT INTO entries VALUES ('a.txt', '101'); CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf)"); err != nil {
		t.Fatal(err)
	}
	text := strings.Repeat("heron kestrel plover tern budget observatory survey colony ", 40)
	for i := range 200 {
		if _, err := db.Exec("INSERT INTO words VALUES (?, ?, ?)", fmt.Sprint(i), fmt.Sprint(i), fmt.Sprint(i, text)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec("COMMIT"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// dbState is a db.db's words tables, entries and integrity.
func dbState(t *testing.T, path string) (words, entries int, ok string) {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteuri.File(path, "mode=ro"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'words'").Scan(&words)
	db.QueryRow("SELECT count(*) FROM entries").Scan(&entries)
	db.QueryRow("PRAGMA integrity_check").Scan(&ok)
	return
}

// holdWrite begins a write to db.db and holds it, a row written and not
// committed, as an index pass writing to it does.
func holdWrite(t *testing.T, path string) *sql.Tx {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteuri.File(path, "_pragma=busy_timeout(0)&_pragma=cache_size(5)"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := range 2000 {
		if _, err := tx.Exec("INSERT INTO entries VALUES (?, ?)", fmt.Sprint("late-", i, strings.Repeat("x", 80)), fmt.Sprint(1000+i)); err != nil {
			t.Fatal(err)
		}
	}
	return tx
}

// A db.db another is writing is left, its writer's write and the Studio's
// tables whole, and said; the others of its batch are done. gufi_sqlite3
// takes no locks, so it wrote over such a writer before.
func TestDropTablesLeavesADBBeingWritten(t *testing.T) {
	for how, bin := range dropBins(t) {
		t.Run(how, func(t *testing.T) {
			root := t.TempDir()
			var dbs []string
			for i := range 4 {
				p := filepath.Join(root, fmt.Sprint("d", i), "db.db")
				studioDB(t, p, 0o644)
				dbs = append(dbs, p)
			}
			tx := holdWrite(t, dbs[1])
			n, busy, err := dropTables(context.Background(), bin, dbs, []string{"words"}, 2)
			if err != nil || n != 3 || len(busy) != 1 || busy[0] != dbs[1] {
				t.Fatalf("dropped %d, left %v: %v", n, busy, err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatalf("the writer's commit: %v", err)
			}
			for i, p := range dbs {
				words, entries, ok := dbState(t, p)
				want := map[bool][2]int{true: {1, 2001}, false: {0, 1}}[i == 1]
				if words != want[0] || entries != want[1] || ok != "ok" {
					t.Errorf("%s: words tables %d, entries %d, integrity %q; want %v", p, words, entries, ok, want)
				}
			}
		})
	}
}

// A db.db with a journal or a write-ahead log beside it is left as it is.
func TestDropTablesLeavesADBWithAJournal(t *testing.T) {
	for how, bin := range dropBins(t) {
		for _, side := range []string{"-journal", "-wal"} {
			t.Run(how+side, func(t *testing.T) {
				p := filepath.Join(t.TempDir(), "a", "db.db")
				studioDB(t, p, 0o644)
				if err := os.WriteFile(p+side, nil, 0o644); err != nil {
					t.Fatal(err)
				}
				n, busy, err := dropTables(context.Background(), bin, []string{p}, []string{"words"}, 1)
				if err != nil || n != 0 || len(busy) != 1 {
					t.Fatalf("dropped %d, left %v: %v", n, busy, err)
				}
				if words, entries, ok := dbState(t, p); words != 1 || entries != 1 || ok != "ok" {
					t.Errorf("words tables %d, entries %d, integrity %q", words, entries, ok)
				}
				if _, err := os.Stat(p + side); err != nil {
					t.Errorf("its %s: %v", side, err)
				}
			})
		}
	}
}

// A conversion that finds a folder's db.db being written leaves its tables
// and says so; the next conversion takes it.
func TestConvertTreeLeavesADBBeingWritten(t *testing.T) {
	bin := convertBin(t)
	files := map[string]string{"heron.txt": "the heron colony nests by the river", "sub/budget.txt": "budget for the observatory"}
	src, tree := studioTree(t, bin, files, nil, nil)
	sub := filepath.Join(tree, "sub", "db.db")
	lock, err := sql.Open("sqlite", sqliteuri.File(sub, "_pragma=busy_timeout(0)&_txlock=immediate"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	tx, err := lock.Begin()
	if err != nil {
		t.Fatal(err)
	}
	lib := filepath.Join(t.TempDir(), ".extdb")
	o := ConvertOptions{Dir: lib, Source: src, GufiBin: bin}
	rep, err := ConvertTree(context.Background(), tree, o)
	if err != nil || rep.Format != Prefix || rep.Dropped != 1 || rep.Error != BusyNote(1) {
		t.Fatalf("%v: %+v", err, rep)
	}
	if len(rep.Kept) != 1 || rep.Kept[0].Path != "sub" || rep.Kept[0].Why != WhyBusy {
		t.Errorf("kept %+v", rep.Kept)
	}
	if got := tablesOf(t, sub); !slices.Contains(got, "words") {
		t.Errorf("sub/db.db lost its words while it was being written: %v", got)
	}
	tx.Rollback()
	lock.Close()
	rep, err = ConvertTree(context.Background(), tree, o)
	if err != nil || rep.Error != "" || len(rep.Kept) != 0 {
		t.Fatalf("again: %v: %+v", err, rep)
	}
	if got := tablesOf(t, sub); slices.Contains(got, "words") {
		t.Errorf("sub/db.db keeps %v", got)
	}
}

func TestBusyNote(t *testing.T) {
	if got := BusyNote(1); got != "1 folder was being written and was left; Write now takes it" {
		t.Error(got)
	}
	if got := BusyNote(3); got != "3 folders were being written and were left; Write now takes them" {
		t.Error(got)
	}
}

// A db.db in WAL mode with no log beside it is done, and left with none.
func TestDropTablesDoesAWALDB(t *testing.T) {
	for how, bin := range dropBins(t) {
		t.Run(how, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "a", "db.db")
			studioDB(t, p, 0o644)
			db, err := sql.Open("sqlite", sqliteuri.File(p, "_pragma=journal_mode(WAL)"))
			if err != nil {
				t.Fatal(err)
			}
			var mode string
			db.QueryRow("PRAGMA journal_mode").Scan(&mode)
			db.Close()
			if mode != "wal" || journalBeside(p) {
				t.Fatalf("journal mode %q, beside: %v", mode, journalBeside(p))
			}
			n, busy, err := dropTables(context.Background(), bin, []string{p}, []string{"words"}, 1)
			if err != nil || n != 1 || len(busy) != 0 {
				t.Fatalf("dropped %d, left %v: %v", n, busy, err)
			}
			if es, _ := os.ReadDir(filepath.Dir(p)); len(es) != 1 {
				t.Errorf("beside it: %v", es)
			}
			if words, entries, ok := dbState(t, p); words != 0 || entries != 1 || ok != "ok" {
				t.Errorf("words tables %d, entries %d, integrity %q", words, entries, ok)
			}
		})
	}
}
