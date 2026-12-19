//go:build !linux

package reach

import (
	"os"
	"path/filepath"
	"syscall"
)

var notADir error = syscall.ENOTDIR

// held is an opened file and where the system says it is; f is nil for one
// this account may look at and not read.
type held struct {
	f    *os.File
	real string
	st   os.FileInfo
	err  error
}

func (h *held) close() {
	if h.f != nil {
		h.f.Close()
	}
}

func hold(abs string) (*held, error) {
	f, err := openQuiet(abs)
	if err != nil {
		st, serr := os.Stat(abs)
		if serr != nil {
			return nil, serr
		}
		real, rerr := filepath.EvalSymlinks(abs)
		if rerr != nil {
			return nil, rerr
		}
		return &held{real: real, st: st, err: err}, nil
	}
	h := &held{f: f}
	if h.st, err = f.Stat(); err != nil {
		f.Close()
		return nil, err
	}
	if h.real, err = placeOf(f); err != nil {
		f.Close()
		return nil, err
	}
	return h, nil
}

// enter is h: it was opened for reading.
func enter(h *held, _ string) (*held, error) { return h, nil }

// reader is the file held.
func (h *held) reader(string) (*os.File, error) {
	if h.f == nil {
		return nil, h.err
	}
	if !h.st.IsDir() && !h.st.Mode().IsRegular() {
		h.close()
		return nil, apiNotPlain()
	}
	return h.f, nil
}

func handlePath(_ *os.File, real string) string { return real }
