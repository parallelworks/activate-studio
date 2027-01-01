package index

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// The journal SQLite writes beside a database in use is the Studio's alone,
// and brings the database back after a stop in the middle of a write.
func TestTheJournalOfALabelIsClosed(t *testing.T) {
	f := newSignedIn(t)
	passed(filepath.Dir(f.kb))
	alpha := filepath.Join(f.kb, "alpha")
	os.Chmod(f.kb, 0o755)
	os.Chmod(filepath.Join(alpha, "note.md"), 0o644)
	os.Chmod(alpha, 0o700)
	if b, err := exec.Command("setfacl", "-m", "u:54321:rx", alpha).CombinedOutput(); err != nil {
		t.Skipf("%s", b)
	}
	os.Chmod(filepath.Join(alpha, "note.md"), 0o644)
	f.build()
	f.setAccess(true, "")
	db := filepath.Join(f.ix.P.GufiIndex, "alpha", "db.db")
	r := kb.Roots{KBRoot: f.kb, IndexBase: f.base, IndexDir: f.ix.P.IndexDir, GufiIndex: f.ix.P.GufiIndex}
	tags := &kb.Tags{Roots: r, Overlay: &kb.Overlay{Roots: r}, Indexer: kb.NoIndexer{}}
	label := func(v ...string) {
		if _, err := tags.Apply(context.Background(), []string{"alpha/note.md"}, v, nil); err != nil {
			t.Error(err)
		}
	}
	label("first")
	// A reader in the middle of a read holds the write at its end, with the
	// journal there.
	h, err := sql.Open("sqlite", sqliteuri.File(db, "mode=ro"))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	rows, err := h.Query("SELECT name FROM sqlite_master")
	if err != nil || !rows.Next() {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { label("second"); close(done) }()
	journal := db + "-journal"
	var st os.FileInfo
	for range 400 {
		if st, err = os.Stat(journal); err == nil && st.Size() >= 512 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err != nil || st.Size() < 512 {
		t.Fatalf("no journal to look at: %v %v", st, err)
	}
	if got := access(t, journal); got != closed {
		t.Errorf("the journal is %s", got)
	}
	// As a stop here leaves the two.
	cut := filepath.Join(t.TempDir(), "db.db")
	for from, to := range map[string]string{db: cut, journal: cut + "-journal"} {
		b, err := os.ReadFile(from)
		if err != nil {
			t.Fatal(err)
		}
		write(t, to, string(b))
	}
	rows.Close()
	<-done
	if exists(journal) {
		t.Error("the journal is still there")
	}
	for file, want := range map[string]string{db: "first,second", cut: "first"} {
		c, _ := sql.Open("sqlite", sqliteuri.File(file, ""))
		var ok, v string
		c.QueryRow("PRAGMA integrity_check").Scan(&ok)
		c.QueryRow("SELECT CAST(value AS TEXT) FROM xattrs_pwd WHERE CAST(name AS TEXT) = 'user.studio.tags'").Scan(&v)
		c.Close()
		if ok != "ok" || v != want {
			t.Errorf("%s: %s, the label %q, not %q", file, ok, v, want)
		}
	}
	// A label put on again as it is writes nothing more, and leaves nothing.
	if label("second"); exists(journal) {
		t.Error("a journal is left")
	}
}
