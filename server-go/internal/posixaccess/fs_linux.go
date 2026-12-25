package posixaccess

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// FileSystemOf says what kind of file system the folder dir is on and
// where it is mounted, as /proc/self/mountinfo has it: "ext4, mounted at
// /". "" where that cannot be read.
func FileSystemOf(dir string) string {
	m, ok := MountOf(dir)
	if !ok {
		return ""
	}
	return m.Kind + ", mounted at " + m.Point
}

// Mount is the mount a folder is on: its file system's kind, its source as
// mountinfo has it (server:/export for NFS), where it is mounted, and its
// device (major:minor).
type Mount struct{ Kind, Source, Point, Dev string }

// MountOf is the mount the folder dir, its links followed, is on: the one
// mounted deepest above it. false where that cannot be read.
func MountOf(dir string) (Mount, bool) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return Mount{}, false
	}
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return Mount{}, false
	}
	defer f.Close()
	var best Mount
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		// id parent major:minor root mountpoint options ... - type source super
		pre, post, ok := strings.Cut(sc.Text(), " - ")
		fields, after := strings.Fields(pre), strings.Fields(post)
		if !ok || len(fields) < 5 || len(after) < 1 {
			continue
		}
		mp := unescapeMount(fields[4])
		if (real == mp || mp == "/" || strings.HasPrefix(real, mp+"/")) && len(mp) >= len(best.Point) {
			best = Mount{Kind: after[0], Point: mp, Dev: fields[2]}
			if len(after) > 1 {
				best.Source = unescapeMount(after[1])
			}
		}
	}
	return best, best.Point != ""
}

// OverNetwork is whether a file system of kind comes over the network,
// and so is named by its source.
func OverNetwork(kind string) bool { return sharedTypes[kind] }

// WithContainer is whether a file system of kind goes with the container
// or the machine it is in: what is kept there is not there after.
func WithContainer(kind string) bool {
	switch kind {
	case "overlay", "tmpfs", "ramfs", "aufs", "devtmpfs":
		return true
	}
	return false
}

// sharedTypes are file systems that several hosts mount as one.
var sharedTypes = map[string]bool{
	"nfs": true, "nfs4": true, "cifs": true, "smb3": true, "smbfs": true, "lustre": true, "gpfs": true,
	"ceph": true, "beegfs": true, "glusterfs": true, "afs": true, "panfs": true, "9p": true, "ocfs2": true,
	"gfs2": true, "wekafs": true, "fuse.sshfs": true, "fuse.s3fs": true, "fuse.glusterfs": true,
	"fuse.ceph": true, "fuse.cephfs": true, "fuse.gcsfuse": true, "fuse.rclone": true, "fuse.juicefs": true,
}

// OnSharedFileSystem is whether dir is on a file system that other hosts may mount as
// the same one; false where that cannot be told.
func OnSharedFileSystem(dir string) bool {
	kind, _, _ := strings.Cut(FileSystemOf(dir), ",")
	return sharedTypes[kind]
}

// unescapeMount undoes mountinfo's octal escapes of space, tab, newline
// and backslash.
func unescapeMount(s string) string {
	return strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(s)
}
