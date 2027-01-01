package transfers

import (
	"bytes"
	"context"
	"path"
	"sort"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
)

// Access is whose permissions reach a library's files.
type Access int

const (
	// AccessNone: Studio cannot reach the files (an index only).
	AccessNone Access = iota
	// AccessServer: the account the Studio runs as reaches them on another
	// host: a library over ssh with that account's keys, or a read-through
	// host.
	AccessServer
	// AccessViewer: the viewer's own platform key reaches them, so the
	// viewer's own permissions on that host apply.
	AccessViewer
	// AccessHere: they are in a folder on this computer, reached with the
	// account the Studio runs as.
	AccessHere
)

// ServerAccountReadOnly is why a library reached with the server
// account's own access is read only with sign-in on.
const ServerAccountReadOnly = "read only for transfers: its files are reached with the account the Studio runs as, whose permissions are not yours"

// HereReadOnly is why a folder library on this computer whose card says
// Read only is read only for transfers with sign-in off; libraryLocs says
// which kind of Read only it is where it knows.
const HereReadOnly = "it is Read only in Settings, Indexing, Libraries"

// ChosenReadOnly is why a folder library on this computer that the person
// left Read only, where its card offers Read and write, is read only for
// transfers.
const ChosenReadOnly = "it is Read only; choose Read and write on its card in Settings, Indexing, Libraries"

// LibraryWritable is whether a transfer may copy into a library and move
// out of it, and if not, why (for the location's Detail).
//
// The registry's own Writable (indexWritable) says Studio may change the
// library's files here: the main library, and a library built here of a
// folder on this computer that the person made Read and write on its card
// (sign-in off only). Transfers write the files and the index catches up,
// so beyond that, writing follows who reaches the files:
//
//   - A folder on this computer follows its card: written only where the
//     registry says so. A folder the person left Read only, one that can
//     only be Read only (an app's store, or a folder the account cannot
//     write), an index connected as it is and a library the deployment
//     gives take no transfer and give nothing up to a move; they can still
//     be copied out of.
//   - Sign-in off, another host: there is one user, and the account the
//     Studio runs as is theirs, so a library on another host reached with
//     that account's keys or the user's own, or a read-through host, is
//     writable.
//   - Sign-in on: a library reached with the server account's own access
//     (ssh and read-through libraries are not offered at all, see
//     readThroughOff) is read only, since that account's permissions are
//     not the viewer's. A library on a host reached with the viewer's own
//     platform key is writable, because the viewer's own permissions apply
//     there.
//
// Spaces, copies and buckets have rules of their own (libraryLocs). In
// every case the file system decides in the end: a plan checks that the
// folders it writes in can be written (checkWritable) before it is offered,
// and a transfer asks again when it leaves the queue (stillWritable).
func LibraryWritable(indexWritable bool, by Access, authOn bool) (bool, string) {
	switch {
	case by == AccessNone:
		return false, ""
	case indexWritable, by == AccessViewer:
		return true, ""
	case authOn:
		return false, ServerAccountReadOnly
	case by == AccessHere:
		return false, HereReadOnly
	}
	return true, ""
}

// probesMax caps the folders a move's source is checked in, two calls each
// on a host; folders past it are found out when the originals are removed,
// after the copy is in place, so nothing is lost.
const probesMax = 8

// checkWritable checks that the account can write in each folder of l by
// making and removing a staging-named folder there, as the Settings
// connection test does; it works the same on this computer, over a shell
// on a host, and over SFTP. An rclone remote with no real folders (an
// object store) makes nothing for a folder, so there it writes and
// deletes a zero-byte staging-named object instead; read-only credentials
// are refused at that write. what says what the write is for.
func (s *Service) checkWritable(ctx context.Context, l *loc, dirs []string, what string) error {
	objects := noFolders(ctx, l.fs)
	for _, d := range dirs {
		probe := join(d, stagingPrefix+"probe-"+newID())
		var err error
		if objects {
			_, err = l.fs.Write(ctx, probe, bytes.NewReader(nil), 0, 0o644)
		} else {
			err = l.fs.Mkdir(ctx, probe)
		}
		if err != nil {
			s.d.Log.Info("transfers: write check failed", "location", l.ID, "folder", d, "error", messageOf(err))
			return apierr.New(400, "you cannot write in %s on %s (%s), so %s", folderName(d, l.fs), l.fs.Where(), l.Label, what)
		}
		// The probe goes even where the request ended meanwhile: its own
		// time, not the request's.
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanWait)
		if objects {
			removed, err := l.fs.Remove(c, []string{probe}, nil)
			cancel()
			if err == nil && len(removed) != 1 {
				err = apierr.New(502, "it is still there")
			}
			if err != nil {
				s.d.Log.Warn("transfers: a write check's object was not removed", "location", l.ID, "object", probe, "error", messageOf(err))
			}
			continue
		}
		err = l.fs.RemoveStaging(c, probe)
		cancel()
		if err != nil {
			s.d.Log.Warn("transfers: a write check's folder was not removed", "location", l.ID, "folder", probe, "error", messageOf(err))
		}
	}
	return nil
}

// folderName is a folder of a location as a person knows it: its path on
// the host, or as rclone names it on a remote ("remote:folder").
func folderName(rel string, fs FS) string {
	if r, ok := asRclone(fs); ok {
		return r.spec(rel)
	}
	return path.Join(fs.Root(), rel)
}

// moveDirs are the folders a move removes from: the folder holding each
// item named, and each folder named (its files are removed from it). Only
// the top of the move is checked; folders below are found out as the
// originals are removed.
func moveDirs(items, srcDirs []string) []string {
	isDir := map[string]bool{}
	for _, d := range srcDirs {
		isDir[d] = true
	}
	seen := map[string]bool{}
	var out []string
	add := func(d string) {
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	for _, it := range items {
		add(parentOf(it))
		if isDir[it] {
			add(it)
		}
	}
	sort.Strings(out)
	if len(out) > probesMax {
		out = out[:probesMax]
	}
	return out
}
