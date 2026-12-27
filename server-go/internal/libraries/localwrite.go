package libraries

import (
	"errors"
	"io/fs"
	"os"
	"syscall"

	"github.com/parallelworks/activate-studio/server-go/internal/appstore"
)

// WriteChoice is, for a library the Studio builds of a folder on this
// computer on a Studio nobody signs in to, whether its files may be
// changed here: read only unless the person chose Read and write
// (Def.Write), and never where Why says why not. nil for every other
// library, which is written as it always was.
type WriteChoice struct {
	// On: the person chose Read and write.
	On bool `json:"on"`
	// Why is why the folder cannot be written here; "" where it can.
	Why string `json:"why,omitempty"`
}

// NotWritable is why a folder the Studio's account cannot write is read
// only.
const NotWritable = "The account Studio runs as cannot change files in this folder."

// LocalWriteOffered: d is a library the Studio builds here of a folder on
// this computer, of its own, on a Studio nobody signs in to. A copy, a
// bucket, an index read through another host, a connected index and a
// library the deployment gives (STUDIO_LIBRARIES) are not.
func LocalWriteOffered(d Def, pinned, authEnabled bool) bool {
	return !authEnabled && !pinned && d.Build != nil && d.CopyOf == nil && d.Bucket == nil && d.ReadThrough == nil &&
		d.Owner == "" && d.SourceRoot != nil && *d.SourceRoot != ""
}

// FolderGone is why a library whose folder is not there any more is read
// only.
const FolderGone = "Its folder is not there now: it was moved, renamed or deleted, or its drive is not connected."

// Gone: dir is not a folder now, nothing being there, or a file. A folder
// that cannot be looked at for another reason (permissions) is not gone.
func Gone(dir string) bool {
	st, err := os.Stat(dir)
	if err != nil {
		return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
	}
	return !st.IsDir()
}

// NotAFolderAnyMore is what a build or a sync records of a library whose
// folder root is not there (libapi).
func NotAFolderAnyMore(root string) string { return root + " is not a folder any more" }

// FolderWriteWhy is why the folder dir cannot be written here: not there
// any more, an app's own store, or a folder the account cannot write. ""
// where it can.
func FolderWriteWhy(dir string) string {
	if Gone(dir) {
		return FolderGone
	}
	if why := appstore.Store(dir); why != "" {
		return why
	}
	if !writableDir(dir) {
		return NotWritable
	}
	return ""
}

// writeChoice is d's WriteChoice, nil where the choice is not offered.
func (r *Registry) writeChoice(d Def, pinned bool) *WriteChoice {
	if !LocalWriteOffered(d, pinned, r.o.AuthEnabled) {
		return nil
	}
	return &WriteChoice{On: d.Write, Why: FolderWriteWhy(abs(*d.SourceRoot))}
}
