//go:build !linux

package posixaccess

import (
	"context"
	"errors"
	"os"
)

// CanMirror reports whether an index here can take its source's permissions.
const CanMirror = false

// Mirror is Linux's: elsewhere an index keeps the permissions it has.
type Mirror struct {
	// Foreign, where set, says whether the database at p, as st finds it,
	// holds what the Studio never writes in one, as GUFI's rollup does:
	// a pass closes it and its folder is read again (Report.Stale).
	Foreign func(p string, st os.FileInfo) bool
	Src     string
	Dry     bool
	Made    func(index string) (Folder, bool)
	Left    map[uint32]bool

	AllLeft bool
	Ctx     context.Context
}

// Report is what a pass over an index found.
type Report struct {
	Folders  int      `json:"folders"`
	Open     int      `json:"open"`
	Closed   int      `json:"closed"`
	Narrowed int      `json:"narrowed"`
	Unlisted int      `json:"unlisted,omitempty"`
	Examples []string `json:"examples,omitempty"`

	Restricted int    `json:"restricted"`
	Shut       []Shut `json:"shut,omitempty"`

	ModesOnly bool     `json:"modesOnly,omitempty"`
	Stale     []string `json:"-"`
	Held      bool     `json:"-"`
}

var errNotHere = errors.New("an index takes the permissions of its source on Linux only")

func (m *Mirror) Judged(string, Access) {}

func (m *Mirror) Tree(context.Context, string, string, bool, bool) (Report, error) {
	return Report{}, errNotHere
}

func (m *Mirror) Relied() map[uint32][]uint32 { return nil }

func (m *Mirror) Missed() map[uint32][]uint32 { return nil }

// GroupsOf are accounts' groups, asked on Linux only.
func GroupsOf(context.Context, []uint32) (map[uint32][]uint32, bool) { return nil, false }

func (m *Mirror) CoversFile(dir, file Access) bool { return false }

func (m *Mirror) CoversDatabase(db string, file *os.File) bool { return false }

// OfOpened is the access of a file or folder, read on Linux only.
func OfOpened(string) (Access, Folder, os.FileMode, error) {
	return Access{}, Folder{}, 0, errNotHere
}

// Opened is the access of a file or folder and its stat, read on Linux only.
func Opened(string) (Access, Folder, os.FileInfo, error) {
	return Access{}, Folder{}, nil, errNotHere
}

// OfFile is the access of an open file or folder, read on Linux only.
func OfFile(*os.File) (Access, error) { return Access{}, errNotHere }

// Of is the access of a folder or file, read on Linux only.
func Of(string) (Access, os.FileMode, error) { return Access{}, 0, errNotHere }

// OfStat is Of for a file stat'ed already.
func OfStat(string, os.FileInfo) (Access, error) { return Access{}, errNotHere }

func Blocked(string) (string, error) { return "", errNotHere }

func Loose(dir string) (at, why string) { return dir, errNotHere.Error() }

// FileSystemOf is Linux's.
func FileSystemOf(string) string { return "" }

// Mount is Linux's.
type Mount struct{ Kind, Source, Point, Dev string }

// MountOf is never known here.
func MountOf(string) (Mount, bool) { return Mount{}, false }

// OverNetwork is Linux's.
func OverNetwork(string) bool { return false }

// WithContainer is Linux's.
func WithContainer(string) bool { return false }

// OnSharedFileSystem is never known here.
func OnSharedFileSystem(string) bool { return false }

// Named is Linux's.
func Named(context.Context, *Report) {}

// GufiPrograms are the GUFI programs people run themselves on the index.
var GufiPrograms = []string{"gufi_query", "gufi_sqlite3"}

// GufiChangeable is Linux's: elsewhere no loader is run to list what a
// program loads.
func GufiChangeable(string) string { return "" }

// RunnableByAll is Linux's: elsewhere no index is read by people's own
// accounts.
func RunnableByAll(dir string) string { return errNotHere.Error() }

// A Lib is a library a program loads.
type Lib struct{ Name, Path string }

// Loads is Linux's.
func Loads(string) ([]Lib, error) { return nil, errNotHere }

// GufiCopyName is Linux's.
const GufiCopyName = "gufi-bin"

// CopyGufi is Linux's.
func CopyGufi(context.Context, string, string) (bool, error) { return false, errNotHere }

// GufiCopyCurrent is Linux's.
func GufiCopyCurrent(string, string) bool { return false }

// GufiCopySize is Linux's.
func GufiCopySize(string) int64 { return 0 }

// RemoveGufiCopy is Linux's.
func RemoveGufiCopy(string) error { return nil }

// GufiCopied is Linux's.
func GufiCopied(string) string { return errNotHere.Error() }
