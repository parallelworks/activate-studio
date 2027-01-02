package index

import (
	"database/sql"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// PagesTable is the Studio's table, in a folder's db.db beside words, of
// the folder's files whose pages were not all read (long scanned
// documents): one row a file, with the record its cache entry keeps
// (pagesread), written with the folder's words from the entries. A folder
// whose files were all read whole has none. An earlier Studio reading the
// index does not know the table; one rewriting a folder leaves it out, and
// the next update by this version writes it again.
const PagesTable = "studio_pages"

const pagesTableDef = "CREATE TABLE " + PagesTable + " (tinode TEXT, fname TEXT, pages INTEGER, unread INTEGER, record TEXT)"

type pagesRow struct {
	ino, name string
	rec       pagesread.Record
}

// putPages writes a folder's pages table afresh in tx: none where rows is
// empty.
func putPages(tx *sql.Tx, rows []pagesRow) error {
	if _, err := tx.Exec("DROP TABLE IF EXISTS " + PagesTable); err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	if _, err := tx.Exec(pagesTableDef); err != nil {
		return err
	}
	st, err := tx.Prepare("INSERT INTO " + PagesTable + " (tinode, fname, pages, unread, record) VALUES (?, ?, ?, ?, ?)")
	if err != nil {
		return err
	}
	defer st.Close()
	for _, r := range rows {
		if _, err := st.Exec(r.ino, r.name, r.rec.Pages, r.rec.Unread(), r.rec.Comment(1<<20)); err != nil {
			return err
		}
	}
	return nil
}

// writePagesTable writes a folder's pages table in its db.db.
func writePagesTable(db string, rows []pagesRow) error {
	d, err := sql.Open("sqlite", sqliteuri.File(db, "_pragma=busy_timeout(60000)"))
	if err != nil {
		return err
	}
	defer d.Close()
	d.SetMaxOpenConns(1)
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := putPages(tx, rows); err != nil {
		return err
	}
	return tx.Commit()
}
