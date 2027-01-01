package sqliteuri

import (
	"errors"
	"io/fs"
	"os"
)

// Immediate, in a File query, has a transaction take the database's write
// lock as it begins.
const Immediate = "_txlock=immediate"

// PrivateJournal has the journal of the write that a transaction on db, begun
// with Immediate, is about to make readable by this account alone. SQLite
// makes the journal with the mode of the database and not its access list, so
// the list's mask becomes what the database's own group may do, with the pages
// as they were. One that is there with something in it keeps its mode, and a
// first byte of 0 is no journal to play back. Call unused before the
// transaction ends: it removes the file where nothing was written.
func PrivateJournal(db string) (unused func(), err error) {
	name := db + "-journal"
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if err := f.Chmod(0o600); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if st.Size() == 0 {
		if _, err := f.Write([]byte{0}); err != nil {
			return nil, err
		}
	}
	return func() {
		if st, err := os.Stat(name); err == nil && st.Size() <= 1 {
			if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return // the next write takes it as it is
			}
		}
	}, nil
}
