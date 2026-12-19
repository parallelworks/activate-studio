package reach

import (
	"errors"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

var notADir error = syscall.ENOTDIR

var self = "/proc/" + strconv.Itoa(os.Getpid()) + "/fd/"

// held is a handle on a file that has not been opened for reading, and
// where the kernel says the file is.
type held struct {
	f    *os.File
	real string
	st   os.FileInfo
}

func (h *held) close() { h.f.Close() }

// enter is h, a folder about to be read or written in, held by what is in
// it: a handle on a folder not mounted yet (automount) is on the empty
// folder under it, and asking for what is in it mounts it. One this
// account may not enter stays as it is held. It closes h where it gives
// another.
func enter(h *held, abs string) (*held, error) {
	if !h.st.IsDir() || strings.HasSuffix(abs, "/.") {
		return h, nil
	}
	in, err := hold(strings.TrimSuffix(abs, "/") + "/.")
	if errors.Is(err, fs.ErrPermission) {
		return h, nil
	}
	h.close()
	return in, err
}

func hold(abs string) (*held, error) {
	var fd int
	var err error
	for {
		if fd, err = unix.Open(abs, unix.O_PATH|unix.O_CLOEXEC, 0); err != unix.EINTR {
			break
		}
	}
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: abs, Err: err}
	}
	f := os.NewFile(uintptr(fd), abs)
	h := &held{f: f}
	if h.st, err = f.Stat(); err != nil {
		f.Close()
		return nil, err
	}
	if h.real, err = placeOf(f); err != nil {
		f.Close()
		return nil, err
	}
	gone := !strings.HasPrefix(h.real, "/")
	if strings.HasSuffix(h.real, " (deleted)") {
		// Removed since, or a file of that very name.
		now, err := os.Lstat(h.real)
		gone = err != nil || !os.SameFile(now, h.st)
	}
	if gone {
		f.Close()
		return nil, &fs.PathError{Op: "open", Path: abs, Err: fs.ErrNotExist}
	}
	return h, nil
}

// reader opens the file held for reading, and lets the handle go.
func (h *held) reader(name string) (*os.File, error) {
	defer h.close()
	if !h.st.IsDir() && !h.st.Mode().IsRegular() {
		return nil, apiNotPlain()
	}
	for {
		fd, err := unix.Open(self+strconv.Itoa(int(h.f.Fd())), unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return nil, &fs.PathError{Op: "open", Path: name, Err: err}
		}
		return os.NewFile(uintptr(fd), name), nil
	}
}

func handlePath(f *os.File, _ string) string { return self + strconv.Itoa(int(f.Fd())) }

// placeOf is where f is.
func placeOf(f *os.File) (string, error) {
	real, err := os.Readlink(self + strconv.Itoa(int(f.Fd())))
	if err != nil {
		return "", errors.New("the place of an opened file cannot be read from /proc")
	}
	return real, nil
}
