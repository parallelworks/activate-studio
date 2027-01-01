package kb

import (
	"errors"

	"golang.org/x/sys/unix"
)

// xattrsSupported: labels go on the files as user.studio.tags where the
// filesystem takes user xattrs.
const xattrsSupported = true

// getXattr is getfattr --only-values: the value, or ok false when the
// file has none or it cannot be read.
func getXattr(abs, name string) (string, bool) {
	v, ok, _ := readXattr(abs, name)
	return v, ok
}

// readXattr is getXattr, with why the value could not be read where the
// file may have one: a filesystem without user xattrs has none.
func readXattr(abs, name string) (string, bool, error) {
	buf := make([]byte, 4096)
	for {
		n, err := unix.Getxattr(abs, name, buf)
		if errors.Is(err, unix.ERANGE) {
			buf = make([]byte, len(buf)*4)
			continue
		}
		if errors.Is(err, unix.ENODATA) || errors.Is(err, unix.ENOTSUP) {
			return "", false, nil
		}
		if err != nil {
			return "", false, err
		}
		return string(buf[:n]), true, nil
	}
}

// setXattr is setfattr -n name -v value: false when the filesystem refuses
// (NFS and EFS answer ENOTSUP), which sends the label to the overlay.
func setXattr(abs, name, value string) bool {
	return unix.Setxattr(abs, name, []byte(value), 0) == nil
}

// removeXattr is setfattr -x; like Node, a failure is not reported.
func removeXattr(abs, name string) { unix.Removexattr(abs, name) }
