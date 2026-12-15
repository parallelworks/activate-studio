package extdb

import (
	"context"
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// A library's vectors carry the name of the model that made them, and the
// walk compares a query vector only with passages of the same name. A model
// the library no longer uses (another endpoint model was chosen, or the
// endpoint was removed) leaves vectors nothing matches; they are dropped so
// the index holds what search reads and no more.

// DropModelVectors removes every vector of model from an artifact and a
// spread tree, and returns how many rows it removed. An artifact or spread
// that is not there is passed over; so is a spread db written before it had
// studio_vectors.
func DropModelVectors(ctx context.Context, artifact string, s Spread, model string) (int, error) {
	if model == "" {
		return 0, nil
	}
	n := 0
	if artifact != "" {
		if _, err := os.Stat(artifact); err == nil {
			a, err := Create(artifact)
			if err != nil {
				return n, err
			}
			k, err := dropModel(ctx, a.db, model)
			a.Close()
			n += k
			if err != nil {
				return n, err
			}
		}
	}
	if s.Top == "" {
		return n, nil
	}
	dir := filepath.Join(s.Top, s.Prefix, s.Fsid)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".db") {
			return nil
		}
		db, err := sql.Open("sqlite", sqliteuri.File(p, "_pragma=busy_timeout(60000)&_txlock=immediate"))
		if err != nil {
			return err
		}
		defer db.Close()
		var has int
		if db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'studio_vectors'").Scan(&has) != nil || has == 0 {
			return nil
		}
		k, err := dropModel(ctx, db, model)
		n += k
		return err
	})
	return n, err
}

func dropModel(ctx context.Context, db *sql.DB, model string) (int, error) {
	res, err := db.ExecContext(ctx, "DELETE FROM studio_vectors WHERE vector_model_name = ?", model)
	if err != nil {
		return 0, err
	}
	k, _ := res.RowsAffected()
	return int(k), nil
}

// artifactVectors counts the vectors an artifact holds; 0 where there is
// no artifact.
func artifactVectors(artifact string) int {
	if _, err := os.Stat(artifact); err != nil {
		return 0
	}
	a, err := Create(artifact)
	if err != nil {
		return 0
	}
	defer a.Close()
	var n int
	a.db.QueryRow("SELECT count(*) FROM studio_vectors").Scan(&n)
	return n
}

// endpointBase is an endpoint's base URL as a record keeps it: trimmed, with
// no trailing slash.
func endpointBase(e *embed.OpenAI) string {
	if e == nil {
		return ""
	}
	return strings.TrimRight(strings.TrimSpace(e.BaseURL), "/")
}
