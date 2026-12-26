// Package unread says when a file the Studio keeps is there but cannot be
// read, which is never taken as the file being missing: read as missing,
// the defaults could read more than the person chose, and a write would
// replace their file with them.
package unread

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
)

// Error is a file that is there but cannot be read: its name and why.
type Error struct {
	File string
	Why  string
	// Content: it can be read but does not hold what the Studio writes
	// there; else its mode or owner keeps the Studio's account out.
	Content bool
}

func (e *Error) Error() string { return e.File + " cannot be read (" + e.Why + ")" }

// Fix is what makes err's file readable again.
func Fix(err error) string {
	var e *Error
	if errors.As(err, &e) && e.Content {
		return "Correct or remove it"
	}
	return "Make it readable by the Studio's account"
}

// File is why file, there, cannot be read, nil where it can, is empty or
// is not there. ok, where given, says whether what it holds is the file's
// kind.
func File(file string, ok func([]byte) bool) error {
	if file == "" {
		return nil
	}
	b, err := os.ReadFile(file)
	return Of(file, b, err, ok)
}

// Of is File for a read already made (b, err), so a loader checks and
// parses the same bytes.
func Of(file string, b []byte, err error, ok func([]byte) bool) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		return &Error{File: file, Why: err.Error()}
	}
	if ok != nil && len(bytes.TrimSpace(b)) > 0 && !ok(b) {
		return &Error{File: file, Why: "it does not hold what the Studio writes there", Content: true}
	}
	return nil
}
