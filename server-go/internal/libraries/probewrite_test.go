package libraries_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// gateExec runs GUFI's programs here, and lets a test hold the first run
// once its answer is read.
type gateExec struct {
	gufi.Executor
	once sync.Once
	hold func()
}

func (g *gateExec) Exec(ctx context.Context, c gufi.Command) (gufi.Result, error) {
	res, err := g.Executor.Exec(ctx, c)
	if g.hold != nil {
		g.once.Do(g.hold)
	}
	return res, err
}

func probeBed(t *testing.T) (*libraries.Registry, *gateExec, string, *sql.DB) {
	t.Helper()
	bin := os.Getenv("STUDIO_GUFI_BIN")
	if bin == "" {
		bin = "/opt/gufi/bin"
	}
	local := gufi.NewLocal(bin)
	if _, err := local.Exec(context.Background(), gufi.Command{Tool: gufi.ToolSQLite3, Args: []string{":memory:", "SELECT 1"}}); err != nil {
		t.Skipf("no %s in %s: %v", gufi.ToolSQLite3, bin, err)
	}
	dir := t.TempDir()
	// Characters a file: URI gives a meaning.
	root := filepath.Join(dir, "a 100% C# index")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(root, "db.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("CREATE TABLE entries (name TEXT, inode TEXT); CREATE TABLE summary (name TEXT, inode TEXT); INSERT INTO entries VALUES ('a.txt', '1')"); err != nil {
		t.Fatal(err)
	}
	x := &gateExec{Executor: local}
	reg := libraries.New(libraries.Options{KBRoot: filepath.Join(dir, "kb"), IndexBase: filepath.Join(dir, "ix"),
		GufiIndex: filepath.Join(dir, "ix", "gufi", "kb"), GufiBin: bin,
		Runner: gufi.NewRunner(x, nil, gufi.RunnerOptions{Concurrency: 4, Threads: 2}),
		Getenv: func(string) string { return "" }})
	t.Cleanup(reg.CountedForTests)
	return reg, x, root, db
}

// GUFI's programs open databases without locks, so a probe cannot see that
// a build is writing one. A probe that opened it for writing took the open
// transaction's journal for one a crash left, rolled the write back and
// deleted the journal: the build ended without its words, with an error on
// Windows and with none elsewhere.
func TestAProbeLeavesAWriteAlone(t *testing.T) {
	reg, _, root, db := probeBed(t)
	// As the text and meaning passes write: the journal's header is whole
	// from the start, which is what makes it look like a crash's.
	if _, err := db.Exec("PRAGMA synchronous=OFF"); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("CREATE VIRTUAL TABLE words USING fts5(wordf); INSERT INTO words VALUES ('quillwort')"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "db.db-journal")); err != nil {
		t.Fatalf("the write has no journal, so this checks nothing: %v", err)
	}
	caps, err := reg.Probe(context.Background(), root)
	if err != nil || !caps.Index || caps.FullText {
		t.Errorf("during the write: %+v, %v", caps, err)
	}
	if _, err := os.Stat(filepath.Join(root, "db.db-journal")); err != nil {
		t.Errorf("the probe deleted the write's journal: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("the write failed after the probe: %v", err)
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM words WHERE words MATCH 'quillwort'").Scan(&n); err != nil || n != 1 {
		t.Errorf("after the write: %d rows, %v", n, err)
	}
	reg.StaleProbe(root)
	if caps, err = reg.Probe(context.Background(), root); err != nil || !caps.FullText {
		t.Errorf("after the write: %+v, %v", caps, err)
	}
}

// A build calls StaleProbe once it has written, then Probe. One that began
// before the write must not answer for it: its "no words" was kept for five
// minutes, and search left the library's words out for as long.
func TestAProbeBegunBeforeTheWriteDoesNotAnswerForIt(t *testing.T) {
	reg, x, root, db := probeBed(t)
	read, goOn := make(chan struct{}), make(chan struct{})
	x.hold = func() { close(read); <-goOn }
	early := make(chan struct{})
	go func() {
		defer close(early)
		reg.Probe(context.Background(), root)
	}()
	<-read
	if _, err := db.Exec("CREATE VIRTUAL TABLE words USING fts5(wordf)"); err != nil {
		t.Fatal(err)
	}
	reg.StaleProbe(root)
	got := make(chan libraries.Caps)
	go func() {
		caps, _ := reg.Probe(context.Background(), root)
		got <- caps
	}()
	close(goOn)
	if caps := <-got; !caps.FullText {
		t.Errorf("the probe asked for after the write answers %+v", caps)
	}
	<-early
	if caps, _ := reg.Probe(context.Background(), root); !caps.FullText {
		t.Errorf("a later probe answers %+v", caps)
	}
}
