package extdb

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// FsidEnv names the site's file system id for the files of this
// computer's file systems, as the site writes it in extra_info.
const FsidEnv = "STUDIO_FSID"

// Mount is one mounted file system: where it is mounted, what is mounted
// there (a device, a volume or a remote) and its type (ext4, nfs4, lustre).
type Mount struct {
	Point, Source, Type string
}

// mountOf is the mount that holds an absolute path, with false where it
// cannot be told: from /proc/self/mountinfo on Linux, statfs on macOS
// (fsid_darwin.go). Tests replace it.
var mountOf = systemMountOf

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
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		abs = r
	}
	if m, ok := mountOf(abs); ok && m.Point != "" {
		return m
	}
	return Mount{Point: "/"}
}

// longestMount is the mount of a table whose point holds abs, the longest
// such point winning.
func longestMount(abs string, table []Mount) (Mount, bool) {
	var best Mount
	found := false
	for _, m := range table {
		mp := m.Point
		if (abs == mp || mp == "/" || strings.HasPrefix(abs, strings.TrimSuffix(mp, "/")+"/")) && (!found || len(mp) > len(best.Point)) {
			best, found = m, true
		}
	}
	return best, found
}

// mountInfo reads a /proc/self/mountinfo table.
func mountInfo(file string) []Mount {
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []Mount
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		// id parent major:minor root mountpoint options [optional...] - fstype source superoptions
		fields := strings.Fields(sc.Text())
		if len(fields) < 5 {
			continue
		}
		m := Mount{Point: unescapeMount(fields[4])}
		for i, f := range fields {
			if f == "-" && i+2 < len(fields) {
				m.Type, m.Source = fields[i+1], unescapeMount(fields[i+2])
				break
			}
		}
		out = append(out, m)
	}
	return out
}

// unescapeMount undoes mountinfo's octal escapes (\040 for a space).
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			n := 0
			ok := true
			for _, c := range s[i+1 : i+4] {
				if c < '0' || c > '7' {
					ok = false
					break
				}
				n = n*8 + int(c-'0')
			}
			if ok {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
