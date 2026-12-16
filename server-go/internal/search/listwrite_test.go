package search

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
)

// A search by meaning without the walk lists the databases with vectors in
// one gufi_sqlite3 script, which ends at the first statement that fails. A
// folder being written as it runs keeps its write, and does not cost the
// folders after it.
func TestListingVectorsLeavesAWriteAlone(t *testing.T) {
	bin := os.Getenv("STUDIO_GUFI_BIN")
	if bin == "" {
		bin = "/opt/gufi/bin"
	}
	local := gufi.NewLocal(bin)
	if _, err := local.Exec(context.Background(), gufi.Command{Tool: gufi.ToolSQLite3, Args: []string{":memory:", "SELECT 1"}}); err != nil {
		t.Skipf("no %s in %s: %v", gufi.ToolSQLite3, bin, err)
	}
	root := t.TempDir()
	folder := func(name string) *sql.DB {
		t.Helper()
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", filepath.Join(dir, "db.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		db.SetMaxOpenConns(1)
		if _, err := db.Exec("PRAGMA synchronous=OFF; CREATE TABLE gvec (cid INTEGER); CREATE TABLE gvecmodel (model TEXT); INSERT INTO gvecmodel VALUES ('m1')"); err != nil {
			t.Fatal(err)
		}
		return db
	}
	folder("")
	busy := folder("a")
	folder("b")
	tx, err := busy.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("CREATE TABLE words (wordf TEXT); INSERT INTO words VALUES ('quillwort')"); err != nil {
		t.Fatal(err)
	}
	e := &Engine{Local: gufi.NewRunner(local, nil, gufi.RunnerOptions{Concurrency: 2, Threads: 2}), GufiBin: bin, Getenv: func(string) string { return "" }}
	if got := e.listVectorDbs(context.Background(), root); len(got) != 3 {
		t.Errorf("databases with vectors: %+v, want all 3", got)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("the write failed after the listing: %v", err)
	}
	var n int
	if err := busy.QueryRow("SELECT count(*) FROM words").Scan(&n); err != nil || n != 1 {
		t.Errorf("after the write: %d rows, %v", n, err)
	}
}
