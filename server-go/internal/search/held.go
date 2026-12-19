package search

import (
	"database/sql"
	"os"
	"path/filepath"
	"slices"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// showsText answers whether the text an index holds for rel may be shown:
// in the main library, not that of a link leading where its files are not
// opened (internal/reach), which stays in the index until it is written
// again. Until then (app.LinksInStep) the path alone does not say whose
// text it is, as the link may be gone or a file in its place: text is also
// kept back of what the index has as a link, and of what is not there now.
//
// It is asked for before the index is read, so that rows read of an index
// not yet in step are judged as such.
func (e *Engine) showsText() func(indexRoot, rel string) bool {
	inStep := e.KBRoot == "" || app.LinksInStep(e.IndexBase)
	links := map[string]map[string]bool{} // by folder
	return func(indexRoot, rel string) bool {
		if indexRoot != "" && indexRoot != e.GufiIndex || e.KBRoot == "" {
			return true
		}
		at := filepath.Join(e.KBRoot, filepath.FromSlash(rel))
		if reach.Refused(reach.Check(e.KBRoot, at)) {
			return false
		}
		if inStep {
			return true
		}
		if _, err := os.Lstat(at); err != nil {
			return false
		}
		dir, name := filepath.Split(filepath.FromSlash(rel))
		was, ok := links[dir]
		if !ok {
			was = linksIn(filepath.Join(e.GufiIndex, dir, "db.db"))
			links[dir] = was
		}
		return was != nil && !was[name]
	}
}

// linksIn are the names one folder's index has as links, nil where it
// cannot be read.
func linksIn(file string) map[string]bool {
	if _, err := os.Stat(file); err != nil {
		return nil
	}
	db, err := sql.Open("sqlite", sqliteuri.Reader(file))
	if err != nil {
		return nil
	}
	defer db.Close()
	rows, err := db.Query("SELECT name FROM entries WHERE type = 'l'")
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var n string
		if rows.Scan(&n) != nil {
			return nil
		}
		out[n] = true
	}
	if rows.Err() != nil {
		return nil
	}
	return out
}

// shownRows is rows without the text that shows does not answer for.
func (e *Engine) shownRows(rows []gufi.WalkRow, shows func(indexRoot, rel string) bool) []gufi.WalkRow {
	return slices.DeleteFunc(rows, func(r gufi.WalkRow) bool {
		return (r.Kind == gufi.KindFTS || r.Kind == gufi.KindVector) && r.Root == e.GufiIndex && !shows(r.Root, r.Path)
	})
}
