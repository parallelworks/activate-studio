package libraries

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/parallelworks/activate-studio/server-go/internal/appstore"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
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

// NotTheFolderIndexed is why nothing is written in a library's folder, or
// a folder in it, that a sync found empty and another than the one indexed
// (index.HoldOther): it would land beside the mount of a drive not
// connected, and the next sync would take it for all there is. rebuild
// names the button that builds the index of the folder as it is; where
// people sign in, only an administrator has it, so signIn says to ask one.
func NotTheFolderIndexed(folder, rebuild string, signIn bool) string {
	then := "press " + rebuild + " to use the folder as it is."
	if signIn {
		then = "ask an administrator to rebuild its index to use the folder as it is."
	}
	return folder + " is empty and is not the folder that was indexed, so its drive is probably not connected. Connect it, or " + then
}

// HeldWhy is why nothing may be written in library id's folder now, ""
// where it may: a folder a sync found empty and another than the one
// indexed, or the main library's folder not there at all (a write would
// make it again, empty but for what was written). Every write here asks
// it: the libraries the Library writes in (kb, through its hooks) and the
// places transfers write to.
func (r *Registry) HeldWhy(id string) string {
	if id == PrimaryID {
		l := Library{Primary: true}
		if r.mainGone() {
			l.Missing = r.o.KBRoot
		} else if empty, other := PrimaryEmpty(); empty {
			l.Empty, l.EmptyOther = r.o.KBRoot, other
		}
		return r.heldWhy(l)
	}
	d := r.AddedDef(id)
	if d == nil || d.Build == nil || d.SourceRoot == nil || !d.Build.FolderEmpty || d.CopyOf != nil || d.Bucket != nil {
		return ""
	}
	// A folder not there is refused by FolderWriteWhy already.
	if root := abs(*d.SourceRoot); !Gone(root) {
		return r.heldWhy(Library{Empty: root, EmptyOther: d.Build.FolderOther})
	}
	return ""
}

// mainGone says the main folder is not there and was indexed before
// (config.MainIndexedBefore): Folder not found, and nothing written, since a
// write would make it again with only that in it. One never indexed lost
// nothing, and its first write makes it.
func (r *Registry) mainGone() bool {
	return Gone(r.o.KBRoot) && config.MainIndexedBefore(r.o.KBRoot, r.o.GufiIndex, r.o.IndexDir, r.o.IndexBase)
}

func (r *Registry) heldWhy(l Library) string {
	switch {
	case l.Primary && l.Missing != "":
		return FolderGone
	case l.EmptyOther:
		return r.notIndexed(l.Empty, l.Primary)
	}
	return ""
}

func (r *Registry) notIndexed(folder string, primary bool) string {
	if primary {
		return NotTheFolderIndexed(folder, "Update index", r.o.AuthEnabled)
	}
	return NotTheFolderIndexed(folder, "Rebuild", r.o.AuthEnabled)
}

// HeldWhyAt is HeldWhy for a write at rel, a path in library id's folder:
// also a folder in it that a sync keeps and found another than the one
// indexed (LocalBuild.HeldFolders), such as a drive mounted inside the
// library that is not connected. The refusal names that folder, and the
// rest of the library takes writes as before. kb's writes ask it where
// they resolve the path they write at.
func (r *Registry) HeldWhyAt(id, rel string) string {
	if why := r.HeldWhy(id); why != "" {
		return why
	}
	var held []index.HeldFolder
	var root string
	if id == PrimaryID {
		held, root = PrimaryHeld(), r.o.KBRoot
	} else {
		d := r.AddedDef(id)
		if d == nil || d.Build == nil || d.SourceRoot == nil || d.CopyOf != nil || d.Bucket != nil {
			return ""
		}
		held, root = d.Build.HeldFolders, abs(*d.SourceRoot)
	}
	rel = strings.Trim(path.Clean("/"+filepath.ToSlash(rel)), "/")
	for _, h := range held {
		if h.Other && (rel == h.Rel || strings.HasPrefix(rel, h.Rel+"/")) {
			return r.notIndexed(filepath.Join(root, filepath.FromSlash(h.Rel)), id == PrimaryID)
		}
	}
	return ""
}

// heldPaths are the full paths of the folders held, below root.
func heldPaths(root string, held []index.HeldFolder) []string {
	var out []string
	for _, h := range held {
		out = append(out, filepath.Join(root, filepath.FromSlash(h.Rel)))
	}
	return out
}
