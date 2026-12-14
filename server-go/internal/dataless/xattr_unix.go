//go:build unix && !darwin

package dataless

import "golang.org/x/sys/unix"

func hasXattr(path, name string) bool {
	_, err := unix.Getxattr(path, name, nil)
	return err == nil
}

func xattrValue(path, name string) string {
	b := make([]byte, 64)
	n, err := unix.Getxattr(path, name, b)
	if err != nil {
		return ""
	}
	return string(b[:n])
}
