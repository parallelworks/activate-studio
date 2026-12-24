//go:build windows

package extdb

import (
	"errors"
	"os"
)

// On Windows a db.db is done in place: it has no owner or mode here to
// give a copy, and a file open elsewhere is not renamed over.

type fileID struct {
	dev, ino, links uint64
	size, mtime     int64
	regular         bool
}

type fileMeta struct {
	mode     os.FileMode
	uid, gid int64
	ctime    int64
}

var errInPlace = errors.New("done in place on Windows")

func fstatID(f *os.File) (fileID, fileMeta, error) { return fileID{}, fileMeta{}, errInPlace }
func statAt(dir *os.File, name string) (fileID, fileMeta, error) {
	return fileID{}, fileMeta{}, errInPlace
}
func statPathID(p string) (fileID, error)                      { return fileID{}, errInPlace }
func openDir(p string) (*os.File, error)                       { return nil, errInPlace }
func openAt(dir *os.File, name string) (*os.File, error)       { return nil, errInPlace }
func openAtRW(dir *os.File, name string) (*os.File, error)     { return nil, errInPlace }
func createExclAt(dir *os.File, name string) (*os.File, error) { return nil, errInPlace }
func renameAt(dir *os.File, from, to string) error             { return errInPlace }
func unlinkAt(dir *os.File, name string) error                 { return errInPlace }
func chownTo(f *os.File, meta fileMeta) error                  { return errInPlace }
func copyXattrs(src, dst *os.File) error                       { return errInPlace }
