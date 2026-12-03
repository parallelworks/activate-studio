//go:build darwin

package index

import "golang.org/x/sys/unix"

// cloneFile makes dst a copy of src, an APFS clone where the volume can.
func cloneFile(src, dst string) error {
	if err := unix.Clonefile(src, dst, 0); err == nil {
		return nil
	}
	return copyFile(src, dst)
}
