//go:build windows

package extdb

import (
	"errors"
	"os"
)

// On Windows a db.db is done in place: it has no owner or mode here to
// give a copy, and a file open elsewhere is not renamed over.

type fileID struct {
	size, mtime int64
	mode        os.FileMode
	uid, gid    int64
	links       uint64
	regular     bool
}

var errInPlace = errors.New("done in place on Windows")

func fileIDOfInfo(fi os.FileInfo) (fileID, bool) { return fileID{}, false }
func fileIDOf(f *os.File) (fileID, bool)         { return fileID{}, false }
func openNoFollow(p string) (*os.File, error)    { return nil, errInPlace }
func createExcl(p string) (*os.File, error)      { return nil, errInPlace }
func chownTo(f *os.File, id fileID) error        { return errInPlace }
func copyXattrs(src, dst *os.File) error         { return errInPlace }
