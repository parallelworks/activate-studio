package extdb

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/mounts"
)

// FsidEnv names the site's file system id for the files of this
// computer's file systems, as the site writes it in extra_info.
const FsidEnv = "STUDIO_FSID"

// Mount is one mounted file system (package mounts).
type Mount = mounts.Mount

// mountOf is the mount that holds an absolute path, with false where it
// cannot be told (mounts.Lookup). Tests replace it.
var mountOf = mounts.Lookup

// Fsid is the extra_info of the files at path: the site's id where it set
// one (FsidEnv); for a file system many computers mount (NFS, Lustre,
// GPFS, BeeGFS, CephFS and the like), what is mounted, the same on every
// node of a cluster ("server:/export", "mgs@tcp:/scratch"); otherwise
// this computer's name and the mount point of the file system path is on
// ("host:/mnt/data"). An inode is unique within one file system, so each
// qualifies it.
func Fsid(path string) string {
	if v := strings.TrimSpace(os.Getenv(FsidEnv)); v != "" {
		return v
	}
	m := mountAt(path)
	if id := sharedFsid(m); id != "" {
		return id
	}
	host, _ := os.Hostname()
	if host == "" {
		host = "localhost"
	}
	return host + ":" + m.Point
}

// sharedTypes are the types of file systems that many computers mount,
// so a computer's name does not belong in their id.
var sharedTypes = map[string]bool{
	"nfs": true, "nfs4": true, "lustre": true, "gpfs": true, "beegfs": true, "ceph": true, "fuse.ceph-fuse": true,
	"cifs": true, "smb3": true, "smbfs": true, "panfs": true, "wekafs": true, "glusterfs": true, "fuse.glusterfs": true,
	"afs": true, "orangefs": true, "pvfs2": true, "gfs2": true, "ocfs2": true, "afpfs": true, "webdav": true,
}

// sharedFsid is the id of a file system many computers mount: its source
// where that names a remote ("server:/export", "mgs@tcp:/scratch"), its
// type and source where the source is a bare name ("gpfs:fs1"), and its
// type and mount point where the source says nothing ("beegfs:/mnt/beegfs"
// for beegfs_nodev); "" for a file system of this computer.
func sharedFsid(m Mount) string {
	if !sharedTypes[m.Type] || m.Point == "" {
		return ""
	}
	src := m.Source
	if len(src) > 1 {
		src = strings.TrimRight(src, "/")
	}
	switch {
	case src == "", src == "none", src == m.Type, strings.HasSuffix(src, "nodev"):
		return m.Type + ":" + m.Point
	case !strings.ContainsAny(src, ":/@"):
		return m.Type + ":" + src
	}
	return src
}

// MountPoint is the mount point of the file system path is on, "/" where
// none is known.
func MountPoint(path string) string {
	return mountAt(path).Point
}

// mountAt is the mount path is on, with the point "/" where none is
// known.
func mountAt(path string) Mount {
	abs, err := filepath.Abs(path)
	if err != nil {
		return Mount{Point: "/"}
	}
	// The path may name a file that is not there yet (an index is opened
	// before its first write), so links are resolved down to its directory
	// and the base kept as written: EvalSymlinks refuses a missing last
	// component.
	dir, base := filepath.Split(abs)
	if r, err := filepath.EvalSymlinks(filepath.Clean(dir)); err == nil {
		abs = filepath.Join(r, base)
	}
	if m, ok := mountOf(abs); ok && m.Point != "" {
		return m
	}
	return Mount{Point: "/"}
}

// longestMount, mountInfo and unescapeMount are the mounts package's,
// under the names this package's tests use.
func longestMount(abs string, table []Mount) (Mount, bool) { return mounts.Longest(abs, table) }
func mountInfo(file string) []Mount                        { return mounts.Table(file) }
func unescapeMount(s string) string                        { return mounts.Unescape(s) }
