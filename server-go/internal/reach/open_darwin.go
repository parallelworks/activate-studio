package reach

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"syscall"
	"unsafe"
)

// openQuiet opens abs for reading without waiting on a pipe or a device.
func openQuiet(abs string) (*os.File, error) {
	fd, err := syscall.Open(abs, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: abs, Err: err}
	}
	syscall.SetNonblock(fd, false)
	return os.NewFile(uintptr(fd), abs), nil
}

// placeOf is F_GETPATH.
func placeOf(f *os.File) (string, error) {
	buf := make([]byte, 1024)
	if _, _, e := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), syscall.F_GETPATH, uintptr(unsafe.Pointer(&buf[0]))); e != 0 {
		return "", errors.New("the place of an opened file cannot be read: " + e.Error())
	}
	return string(buf[:bytes.IndexByte(buf, 0)]), nil
}
