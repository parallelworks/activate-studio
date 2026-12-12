// Package dbstamp is the stamp the Studio writes into each folder database
// it builds (db.db) and into the external database files it writes beside
// one. A sync that sees a database changed underneath reads it to tell a
// database the Studio wrote for this folder (restored, copied back) from one
// something else wrote or one from another folder.
package dbstamp

import (
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"slices"
	"strings"

	_ "modernc.org/sqlite"

	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// Table is the stamp's table.
const Table = "studio_stamp"

// Stamp is what a folder database says about how the Studio wrote it.
type Stamp struct {
	// Dev and Ino are its source folder's, which a rename keeps.
	Dev, Ino uint64
	// Settings is a digest of the settings that decided what it holds.
	Settings string
	// Build numbers this write; the external files written from it carry
	// the same one.
	Build int64
	// Ext names the external database files written from it, sorted; none
	// until they are written.
	Ext []string
}

// NewBuild is a number for one write.
func NewBuild() int64 {
	var b [8]byte
	rand.Read(b[:])
	return int64(binary.LittleEndian.Uint64(b[:])>>1) | 1
}

type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func create(h execer) error {
	_, err := h.Exec("CREATE TABLE IF NOT EXISTS " + Table + " (dev INTEGER, ino INTEGER, settings TEXT, build INTEGER, ext TEXT)")
	return err
}

// Put writes s as h's stamp, in place of any it had.
func Put(h *sql.DB, s Stamp) error {
	tx, err := h.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := create(tx); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM " + Table); err != nil {
		return err
	}
	if _, err := tx.Exec("INSERT INTO "+Table+" VALUES (?, ?, ?, ?, ?)", int64(s.Dev), int64(s.Ino), s.Settings, s.Build, strings.Join(s.Ext, "/")); err != nil {
		return err
	}
	return tx.Commit()
}

// Get is h's stamp; ok is false for a database with none.
func Get(h *sql.DB) (s Stamp, ok bool, err error) {
	var n int
	if err := h.QueryRow("SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?", Table).Scan(&n); err != nil {
		return s, false, err
	}
	if n == 0 {
		return s, false, nil
	}
	var dev, ino, build int64
	var settings, ext sql.NullString
	err = h.QueryRow("SELECT dev, ino, settings, build, ext FROM "+Table+" LIMIT 1").Scan(&dev, &ino, &settings, &build, &ext)
	if err == sql.ErrNoRows {
		return s, false, nil
	}
	if err != nil {
		return s, false, err
	}
	s = Stamp{Dev: uint64(dev), Ino: uint64(ino), Settings: settings.String, Build: build}
	if ext.String != "" {
		s.Ext = strings.Split(ext.String, "/")
	}
	return s, true, nil
}

// Open opens the database at file to write its stamp.
func Open(file string) (*sql.DB, error) {
	// No sync to disk: a stamp a power cut loses only has its folder
	// judged again, and the wait cost each changed folder milliseconds.
	return sql.Open("sqlite", sqliteuri.File(file, "_pragma=busy_timeout(60000)&_pragma=synchronous(OFF)"))
}

// OpenRead opens the database at file read-only.
func OpenRead(file string) (*sql.DB, error) {
	return sql.Open("sqlite", sqliteuri.File(file, "mode=ro&_pragma=busy_timeout(10000)"))
}

// Write stamps the database at file.
func Write(file string, s Stamp) error {
	h, err := Open(file)
	if err != nil {
		return err
	}
	defer h.Close()
	return Put(h, s)
}

// Read is the stamp of the database at file.
func Read(file string) (Stamp, bool, error) {
	h, err := OpenRead(file)
	if err != nil {
		return Stamp{}, false, err
	}
	defer h.Close()
	return Get(h)
}

// SetExt records in the stamp of the database at file the external files
// written from it, and returns its build number; 0 when it has no stamp.
func SetExt(file string, names []string) (int64, error) {
	h, err := Open(file)
	if err != nil {
		return 0, err
	}
	defer h.Close()
	s, ok, err := Get(h)
	if err != nil || !ok {
		return 0, err
	}
	s.Ext = slices.Clone(names)
	slices.Sort(s.Ext)
	s.Ext = slices.Compact(s.Ext)
	return s.Build, Put(h, s)
}

// PutBuild stamps an external database file with the build of the folder
// database it was written from.
func PutBuild(h *sql.DB, build int64) error {
	return Put(h, Stamp{Build: build})
}
