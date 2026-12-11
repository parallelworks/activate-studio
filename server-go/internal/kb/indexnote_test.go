package kb

import (
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// The index is read at any path, also one with a character a file: URI
// gives a meaning. what? cannot exist on Windows, and 100%20 starts a
// valid escape, which the bug decodes.
func TestEntryOfReadsAnIndexAtAnyPath(t *testing.T) {
	names := []string{"ix", "C#", "100%", "100%20"}
	if runtime.GOOS != "windows" {
		names = append(names, "what?")
	}
	for _, name := range names {
		root := filepath.Join(t.TempDir(), name)
		if err := os.MkdirAll(filepath.Join(root, "reports"), 0o755); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", sqliteuri.File(filepath.Join(root, "reports", "db.db"), ""))
		if err != nil {
			t.Fatal(err)
		}
		_, err = db.Exec("CREATE TABLE entries (name TEXT, type TEXT, inode TEXT, mtime INT64); INSERT INTO entries VALUES ('seen.xlsx', 'f', '1', 100)")
		db.Close()
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			rel   string
			mtime int64
			want  int
		}{
			{"reports/seen.xlsx", 100, entryCurrent},
			{"reports/seen.xlsx", 200, entryOlder},
			{"reports/new.xlsx", 100, entryMissing},
		} {
			if got := entryOf(root, c.rel, c.mtime); got != c.want {
				t.Errorf("%s: %s at %d is %d, want %d", name, c.rel, c.mtime, got, c.want)
			}
		}
	}
}
