//go:build unix && !darwin

package dataless

import "golang.org/x/sys/unix"

func hasXattr(path, name string) bool {
	_, err := unix.Getxattr(path, name, nil)
	return err == nil
}
