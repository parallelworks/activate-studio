package sqliteuri

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestFileOpensPathsWithURICharacters(t *testing.T) {
	for _, name := range []string{"C#", "what?", "100%", "a%23b", "plain"} {
		dir := filepath.Join(t.TempDir(), name)
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "db.db")
		db, err := sql.Open("sqlite", File(file, "_pragma=busy_timeout(1000)"))
		if err != nil {
			t.Fatal(err)
		}
		_, err = db.Exec("CREATE TABLE t (x)")
		db.Close()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := os.Stat(file); err != nil {
			t.Fatalf("%s: database not at its path: %v", name, err)
		}
	}
}
