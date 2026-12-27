package kb

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
)

// What each error a file operation meets is, in libuv's words, after the
// file's name in a reason shown for a skipped item.
var uvMessages = map[syscall.Errno]string{
	syscall.ENOENT: "no such file or directory", syscall.EACCES: "permission denied",
	syscall.EEXIST: "file already exists", syscall.ENOTDIR: "not a directory",
	syscall.EISDIR: "illegal operation on a directory", syscall.EXDEV: "cross-device link not permitted",
	syscall.ENOTEMPTY: "directory not empty", syscall.EPERM: "operation not permitted",
	syscall.EROFS: "read-only file system", syscall.EBUSY: "resource busy or locked",
	syscall.EINVAL: "invalid argument", syscall.ENAMETOOLONG: "name too long",
	syscall.ELOOP: "too many symbolic links encountered", syscall.ENOSPC: "no space left on device",
	syscall.EIO: "i/o error", syscall.EMFILE: "too many open files",
}

// errMessage is what a person reads for err: a KbError's message, and a
// file error in words that name the file by its name alone, never by the
// server's path to it ("a.md is not there; it may have been moved or
// deleted", "a.md: permission denied").
func errMessage(err error) string {
	var kb *apierr.Error
	if errors.As(err, &kb) {
		return kb.Message
	}
	name := ""
	var pe *fs.PathError
	var le *os.LinkError
	switch {
	case errors.As(err, &le):
		name, err = filepath.Base(le.Old), le.Err
	case errors.As(err, &pe):
		name, err = filepath.Base(pe.Path), pe.Err
	}
	if name == "" {
		return err.Error()
	}
	if missing(err) {
		return name + " is not there; it may have been moved or deleted"
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		if msg, ok := uvMessages[errno]; ok {
			return name + ": " + msg
		}
	}
	return name + ": " + err.Error()
}

// notThere is the 404 for a file or folder a change names that is not
// there, by its name.
func notThere(rel string) error {
	return Error(404, "%s", NotThere(rel))
}

// NotThere is the reason a skipped item that is not there is given, by
// its name.
func NotThere(rel string) string {
	return jsBasename(rel) + " is not there; it may have been moved or deleted"
}

// missing says whether err is a file that is not there, or one whose
// folder is now a file.
func missing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// notFound is err as a viewing route answers it: a file that is not
// there is a 404 the client may read, as ReadFileContent answers it;
// anything else is err unchanged.
func notFound(err error) error {
	if missing(err) {
		return Error(404, "no such file")
	}
	return err
}

// missingSince is the 404 when the file at abs went away while a helper
// program was reading it: the helper's own message says only that it
// could not open the file. Any other failure is err unchanged.
func missingSince(abs string, err error) error {
	if _, serr := os.Stat(abs); missing(serr) {
		return Error(404, "no such file")
	}
	return notFound(err)
}

// PastLastPage is a page asked for beyond the end of a PDF, as happens
// when a file is rewritten shorter while its pages are on screen.
type PastLastPage struct{ Page, Pages int }

func (e *PastLastPage) Error() string {
	if e.Pages == 1 {
		return fmt.Sprintf("page %d is past the end: this file has 1 page", e.Page)
	}
	return fmt.Sprintf("page %d is past the end: this file has %d pages", e.Page, e.Pages)
}
