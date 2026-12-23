//go:build !windows

package extdb

import (
	"bytes"
	"errors"
	"os"
	"sort"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// fileID is what says a file is the one it was: where it is, its size,
// time, mode, owner, group and links.
type fileID struct {
	dev, ino, links uint64
	size, mtime     int64
	mode            os.FileMode
	uid, gid        int64
	regular         bool
}

const permBits = os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky

func fileIDOfInfo(fi os.FileInfo) (fileID, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fileID{}, false
	}
	return fileID{dev: uint64(st.Dev), ino: uint64(st.Ino), links: uint64(st.Nlink), size: fi.Size(), mtime: fi.ModTime().UnixNano(),
		mode: fi.Mode() & permBits, uid: int64(st.Uid), gid: int64(st.Gid), regular: fi.Mode().IsRegular()}, true
}

func fileIDOf(f *os.File) (fileID, bool) {
	fi, err := f.Stat()
	if err != nil {
		return fileID{}, false
	}
	return fileIDOfInfo(fi)
}

// openNoFollow opens a file to read, failing where it is a link.
func openNoFollow(p string) (*os.File, error) {
	return os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
}

// createExcl makes a new file readable by its owner alone, failing where
// anything, a link included, is there.
func createExcl(p string) (*os.File, error) {
	return os.OpenFile(p, os.O_RDWR|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
}

// chownTo gives f the owner and group of id, where it has not them.
func chownTo(f *os.File, id fileID) error {
	now, ok := fileIDOf(f)
	if ok && now.uid == id.uid && now.gid == id.gid {
		return nil
	}
	return f.Chown(int(id.uid), int(id.gid))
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
