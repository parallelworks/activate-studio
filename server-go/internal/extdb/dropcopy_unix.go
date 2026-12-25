//go:build !windows

package extdb

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/unix"
)

// fileID is what says a file is the one it was: where it is, its size,
// time and links.
type fileID struct {
	dev, ino, links uint64
	size, mtime     int64
	regular         bool
}

// fileMeta is who may read a file: its mode, owner and group, and its
// ctime, which moves when those or its extended attributes change.
type fileMeta struct {
	mode     os.FileMode
	uid, gid int64
	ctime    int64
}

func idOfStat(st *unix.Stat_t) (fileID, fileMeta) {
	mode := os.FileMode(st.Mode & 0o777)
	if st.Mode&unix.S_ISUID != 0 {
		mode |= os.ModeSetuid
	}
	if st.Mode&unix.S_ISGID != 0 {
		mode |= os.ModeSetgid
	}
	if st.Mode&unix.S_ISVTX != 0 {
		mode |= os.ModeSticky
	}
	return fileID{dev: uint64(st.Dev), ino: uint64(st.Ino), links: uint64(st.Nlink), size: st.Size, mtime: st.Mtim.Nano(),
			regular: st.Mode&unix.S_IFMT == unix.S_IFREG},
		fileMeta{mode: mode, uid: int64(st.Uid), gid: int64(st.Gid), ctime: st.Ctim.Nano()}
}

func fstatID(f *os.File) (fileID, fileMeta, error) {
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return fileID{}, fileMeta{}, err
	}
	id, meta := idOfStat(&st)
	return id, meta, nil
}

// statAt is name in dir as it is, a link not followed.
func statAt(dir *os.File, name string) (fileID, fileMeta, error) {
	var st unix.Stat_t
	if err := unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return fileID{}, fileMeta{}, err
	}
	id, meta := idOfStat(&st)
	return id, meta, nil
}

// statPathID is the file at p, a link followed.
func statPathID(p string) (fileID, error) {
	var st unix.Stat_t
	if err := unix.Stat(p, &st); err != nil {
		return fileID{}, err
	}
	id, _ := idOfStat(&st)
	return id, nil
}

func openDir(p string) (*os.File, error) {
	return os.OpenFile(p, os.O_RDONLY|unix.O_DIRECTORY, 0)
}

func openAtFlags(dir *os.File, name string, flags int, perm uint32) (*os.File, error) {
	fd, err := unix.Openat(int(dir.Fd()), name, flags|unix.O_CLOEXEC|unix.O_NOFOLLOW, perm)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	return os.NewFile(uintptr(fd), filepath.Join(dir.Name(), name)), nil
}

// openAt opens name in dir to read, failing where it is a link.
func openAt(dir *os.File, name string) (*os.File, error) {
	return openAtFlags(dir, name, unix.O_RDONLY, 0)
}

// openAtRW opens name in dir to write, failing where it is a link.
func openAtRW(dir *os.File, name string) (*os.File, error) {
	return openAtFlags(dir, name, unix.O_RDWR, 0)
}

// createExclAt makes a new file in dir readable by its owner alone,
// failing where anything, a link included, is there.
func createExclAt(dir *os.File, name string) (*os.File, error) {
	return openAtFlags(dir, name, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL, 0o600)
}

func renameAt(dir *os.File, from, to string) error {
	return unix.Renameat(int(dir.Fd()), from, int(dir.Fd()), to)
}

func unlinkAt(dir *os.File, name string) error {
	return unix.Unlinkat(int(dir.Fd()), name, 0)
}

// chownTo gives f the owner and group of meta, where it has not them.
func chownTo(f *os.File, meta fileMeta) error {
	if _, now, err := fstatID(f); err == nil && now.uid == meta.uid && now.gid == meta.gid {
		return nil
	}
	return f.Chown(int(meta.uid), int(meta.gid))
}

func xattrNames(fd int) ([]string, error) {
	for {
		n, err := unix.Flistxattr(fd, nil)
		if err != nil || n == 0 {
			return nil, err
		}
		buf := make([]byte, n)
		m, err := unix.Flistxattr(fd, buf)
		if errors.Is(err, unix.ERANGE) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var names []string
		for _, s := range strings.Split(string(buf[:m]), "\x00") {
			if s != "" {
				names = append(names, s)
			}
		}
		sort.Strings(names)
		return names, nil
	}
}

func xattrValue(fd int, name string) ([]byte, error) {
	for {
		n, err := unix.Fgetxattr(fd, name, nil)
		if err != nil {
			return nil, err
		}
		buf := make([]byte, n)
		m, err := unix.Fgetxattr(fd, name, buf)
		if errors.Is(err, unix.ERANGE) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return buf[:m], nil
	}
}

// copyXattrs makes dst's extended attributes (ACLs among them) those of
// src: each src has that dst has not, set, and each dst has that src has
// not (one a folder's default ACL gave it), removed. A file system with
// none has nothing to copy.
func copyXattrs(src, dst *os.File) error {
	sfd, dfd := int(src.Fd()), int(dst.Fd())
	names, err := xattrNames(sfd)
	if errors.Is(err, unix.ENOTSUP) {
		names, err = nil, nil
	}
	if err != nil {
		return err
	}
	have, err := xattrNames(dfd)
	if errors.Is(err, unix.ENOTSUP) {
		have, err = nil, nil
	}
	if err != nil {
		return err
	}
	want := map[string]bool{}
	for _, name := range names {
		want[name] = true
		v, err := xattrValue(sfd, name)
		if err != nil {
			return err
		}
		if cur, err := xattrValue(dfd, name); err == nil && bytes.Equal(cur, v) {
			continue
		}
		if err := unix.Fsetxattr(dfd, name, v, 0); err != nil {
			return err
		}
	}
	for _, name := range have {
		if !want[name] {
			if err := unix.Fremovexattr(dfd, name); err != nil {
				return err
			}
		}
	}
	return nil
}
