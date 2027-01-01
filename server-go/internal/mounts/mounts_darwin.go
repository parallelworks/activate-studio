//go:build darwin

package mounts

import "golang.org/x/sys/unix"

// statfs is unix.Statfs; tests replace it.
var statfs = unix.Statfs

// systemMountOf asks statfs for the file system that holds abs: macOS
// has no /proc, and its firmlinks (/Users is on /System/Volumes/Data)
// make a path's longest mount point prefix the wrong one.
func systemMountOf(abs string) (Mount, bool) {
	var st unix.Statfs_t
	if err := statfs(abs, &st); err != nil {
		return Mount{}, false
	}
	return Mount{Point: cString(st.Mntonname[:]), Source: cString(st.Mntfromname[:]), Type: cString(st.Fstypename[:])}, true
}

// cString is the text of a NUL-ended byte array.
func cString(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}
