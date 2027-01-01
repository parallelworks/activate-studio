package index

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/embedendpoint"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// What is indexed is said by files a person or the Studio wrote:
// indexing.json (the depth and the rest), skip-dirs.txt and skip-types.txt
// (what is left out), the depth record (what the index was built at),
// indexed-root (which folder the index is of) and embed-endpoint.json
// (where search by meaning sends text). One that is there but cannot be
// read (its mode, its owner, or what it holds) is never taken as missing:
// read as missing, the defaults could read more than the person chose, and
// a write would replace their file with them. So while one cannot be read
// no index pass runs, the sync says why, and nothing writes over it. An
// empty file is read as empty, as before.

// UnreadFile is unread.File.
func UnreadFile(file string, ok func([]byte) bool) error { return unread.File(file, ok) }

// JSONObject is whether b is a JSON object.
func JSONObject(b []byte) bool {
	var m map[string]any
	return json.Unmarshal(b, &m) == nil && m != nil
}

// depthRecord is whether b is a depth record.
func depthRecord(b []byte) bool {
	var m map[string]any
	return json.Unmarshal(b, &m) == nil && IsDepth(m["depth"])
}

// Unread is the refusal of index work while a file of what is indexed
// cannot be read: its name and why, and that indexing waits.
func Unread(err error) error {
	return apierr.New(409, "%s", UnreadWait(err))
}

// UnreadWait is what the sync says while it waits for err's file.
func UnreadWait(err error) string {
	return fmt.Sprintf("%s, so nothing is indexed until it can be read, and the Studio does not write over it. %s.", err.Error(), unread.Fix(err))
}

// NotWrittenOver is the refusal of a write over a file that cannot be
// read (err, from UnreadFile): writing would replace what is not known.
func NotWrittenOver(err error) error {
	return apierr.New(409, "%s, so it is not written over. %s, then try again.", err.Error(), unread.Fix(err))
}

// UnreadSkip is why the skip file at file cannot be written: it is there
// but cannot be read.
func UnreadSkip(file string) error {
	if err := UnreadFile(file, nil); err != nil {
		return NotWrittenOver(err)
	}
	return nil
}

// unreadFirst is the first of the files of what is indexed that cannot be
// read, nil where all can: the shared ones (indexing.json, the embedding
// endpoint) and, for one index, its skip files and depth record.
func (ix *Indexer) unreadFirst(skipDirs, skipTypes, depth string) error {
	if err := ix.Settings.Unread(); err != nil {
		return err
	}
	for _, f := range []string{skipDirs, skipTypes} {
		if err := UnreadFile(f, nil); err != nil {
			return err
		}
	}
	if err := UnreadFile(depth, depthRecord); err != nil {
		return err
	}
	return embedendpoint.Of(ix.P.IndexBase).Unread()
}

// UnreadFiles is why this index's passes wait, nil where they need not:
// a file of what is indexed that cannot be read (unreadFirst), or, for the
// main folder, its indexed-root.
func (ix *Indexer) UnreadFiles() error {
	err := ix.unreadFirst(ix.P.SkipFile, ix.P.SkipTypesFile, ix.P.DepthState)
	if err == nil && ix.library == "" {
		_, err = ix.readMark()
	}
	return err
}

// UnreadLibrary is UnreadFiles for a library built here, as a refusal: its
// skip files and depth record, and the shared files.
// The main folder's lists, which a library's follow, are among them.
func (ix *Indexer) UnreadLibrary(skipDirs, skipTypes, depth string) error {
	if err := ix.LibraryUnread(skipDirs, skipTypes, depth); err != nil {
		return Unread(err)
	}
	return nil
}

// LibraryUnread is why UnreadLibrary refuses: the file's own error (an
// *unread.Error, or the settings' or endpoint's), nil where none.
func (ix *Indexer) LibraryUnread(skipDirs, skipTypes, depth string) error {
	err := ix.unreadFirst(skipDirs, skipTypes, depth)
	for _, f := range []string{ix.P.SkipFile, ix.P.SkipTypesFile} {
		if err == nil {
			err = UnreadFile(f, nil)
		}
	}
	return err
}

// indexes is whether a job of kind reads the library's files into the
// index, and so waits while a file of what is indexed cannot be read.
func indexes(kind string) bool { return kind == "build" || kind == "folder" || kind == "sweep" }

// unreadWaits is whether the sync waits for a file of what is indexed that
// cannot be read: it then says why (the footer's Sync failed) and the log
// says so once for each reason, until it can be read.
func (ix *Indexer) unreadWaits() bool {
	err := ix.UnreadFiles()
	ix.hold(err)
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if err == nil {
		if ix.unreadSaid != "" {
			ix.unreadSaid = ""
			if ix.status.LastError != nil && *ix.status.LastError == ix.unreadShown {
				ix.status.LastError = nil
			}
		}
		return false
	}
	msg := UnreadWait(err)
	say := msg != ix.unreadSaid
	ix.unreadSaid, ix.unreadShown = msg, msg
	ix.status.LastError = &msg
	if say {
		ix.mu.Unlock()
		ix.Log.Write("index: " + msg)
		ix.mu.Lock()
	}
	return true
}

// readMark is the folder the main folder's index is of (indexed-root): ""
// where neither mark is there, and an error where one is there but cannot
// be read, which is never taken as no mark: the index in place may be
// another folder's.
func (ix *Indexer) readMark() (string, error) {
	for _, f := range []string{ix.P.RootMark, ix.P.OldRootMark} {
		if f == "" {
			continue
		}
		b, err := os.ReadFile(f)
		if err == nil {
			return strings.TrimSpace(string(b)), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", UnreadFile(f, nil)
		}
	}
	return "", nil
}

// hold puts the file the passes wait for (err, from UnreadFiles) on the
// Notices page for administrators, with what the sync says (UnreadWait),
// and takes it off once the files read (unread.Show). The page looks again
// through unreadWaits.
func (ix *Indexer) hold(err error) {
	source := "index:" + ix.P.DepthState
	if err == nil {
		unread.Show(source, nil)
		return
	}
	file := source
	var ue *unread.Error
	if errors.As(err, &ue) {
		file = ue.File
	}
	unread.Show(source, []unread.Held{{File: file, Why: err.Error(), Title: filepath.Base(file) + " could not be read",
		Admin: UnreadWait(err), Again: func() { ix.unreadWaits() }}})
}
