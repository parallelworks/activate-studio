//go:build linux

package config

import (
	"golang.org/x/sys/unix"
)

// fileID is the device, inode and birth time of the folder at p, which a
// rename keeps and a folder made later with the inode of one removed does
// not. ok false where the file system does not keep the birth time.
func fileID(p string) (dev, ino uint64, born int64, ok bool) {
	var st unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, p, 0, unix.STATX_INO|unix.STATX_BTIME, &st); err != nil {
		return 0, 0, 0, false
	}
	if st.Mask&unix.STATX_BTIME == 0 || st.Mask&unix.STATX_INO == 0 {
		return 0, 0, 0, false
	}
	return unix.Mkdev(st.Dev_major, st.Dev_minor), st.Ino, st.Btime.Sec*1e9 + int64(st.Btime.Nsec), true
}

// folderID is the inode and birth time of the folder at p; born 0 where
// the file system does not keep the birth time. ok false where p cannot
// be read.
func folderID(p string) (ino uint64, born int64, ok bool) {
	var st unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, p, 0, unix.STATX_INO|unix.STATX_BTIME, &st); err != nil || st.Mask&unix.STATX_INO == 0 {
		return 0, 0, false
	}
	if st.Mask&unix.STATX_BTIME != 0 {
		born = st.Btime.Sec*1e9 + int64(st.Btime.Nsec)
	}
	return st.Ino, born, true
}
