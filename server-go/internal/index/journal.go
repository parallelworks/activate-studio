package index

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// journalMagic begins a rollback journal that holds pages to play back;
// one whose header is zeroed or cut short holds none.
var journalMagic = []byte{0xd9, 0xd5, 0x05, 0xf9, 0x20, 0xa1, 0x63, 0xd7}

// leftWrite reports whether the database at db has a write beside it that
// SQLite would finish at its next open for writing: a rollback journal with
// pages in it, or a write-ahead log with frames. Each is kept by the path,
// not the file, so it would be played over a new database put in its place.
func leftWrite(db string) bool {
	if f, err := os.Open(db + "-journal"); err == nil {
		head := make([]byte, len(journalMagic))
		_, err := io.ReadFull(f, head)
		f.Close()
		if err == nil && bytes.Equal(head, journalMagic) {
			return true
		}
	}
	st, err := os.Stat(db + "-wal")
	return err == nil && st.Size() > 0
}

// settleJournal has SQLite finish, on the database at db, a write a stop
// left in the middle (a label's, as the Studio or its host stopped): opened
// for writing, with the write lock taken and given back, it plays the
// journal back, or the log into the file, and removes them. nil where
// nothing is left beside it.
func settleJournal(db string) error {
	if !leftWrite(db) {
		return nil
	}
	if settleHook != nil {
		if err := settleHook(db); err != nil {
			return err
		}
	}
	h, err := sql.Open("sqlite", sqliteuri.File(db, "mode=rw&_pragma=busy_timeout(5000)"))
	if err != nil {
		return err
	}
	defer h.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := h.Conn(ctx)
	if err != nil {
		return err
	}
	// The write lock waits for a write that is still going on, so the
	// journal of one is never taken for one left behind.
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		conn.Close()
		return err
	}
	_, err = conn.ExecContext(ctx, "SELECT count(*) FROM sqlite_master")
	conn.ExecContext(ctx, "ROLLBACK")
	conn.Close()
	if err != nil {
		return err
	}
	if err := h.Close(); err != nil {
		return err
	}
	if leftWrite(db) {
		return errors.New("its journal or log is still there after SQLite opened it")
	}
	return nil
}

// settleHook stands in for SQLite failing to finish a write, in tests.
var settleHook func(db string) error

// dropJournal removes what SQLite keeps beside the database at db. Only
// once a new database is in place: the old one would be left half written.
func dropJournal(db string) error {
	var errs []error
	for _, s := range []string{"-journal", "-wal", "-shm"} {
		if err := os.Remove(db + s); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// placeDatabase puts the database built at built in place of the one at
// live. A write a stop left in the middle of the old one is finished on it
// first, so that SQLite never plays it over the new one. Where that cannot
// be done, what SQLite keeps beside it is removed once the new one is in
// place, and the error says so: a sync then keeps the folder's old record,
// and reads it again at the next.
func placeDatabase(built, live string) error {
	settled := settleJournal(live)
	if err := os.Rename(built, live); err != nil {
		return err
	}
	if settled == nil {
		return nil
	}
	if err := dropJournal(live); err != nil {
		return fmt.Errorf("a write stopped in the middle of the database it replaced could not be finished (%v), nor what it left removed (%v)", settled, err)
	}
	return fmt.Errorf("a write stopped in the middle of the database it replaced could not be finished (%v); what it left was removed, and the folder is read again at the next sync", settled)
}
