package extdb

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// TreeLockFile is the file at the top of an index tree whose lock a write
// of the tree in GUFI's format holds: a conversion, here or by
// studio-remote, or the Studio's own write. It says who holds it.
const TreeLockFile = ".extdb-write.lock"

// TreeLock is an index tree's write lock, held by this process until
// Unlock or its end.
type TreeLock struct {
	f    *os.File
	path string
	// Missing says why the write goes on with no lock, where it does.
	Missing string
}

// ErrTreeLocked is the error of LockTree where another holds the lock.
var ErrTreeLocked = errors.New("another write of this index is running")

// LockTree takes tree's write lock, not waited for. Where another process
// holds it, the error says which. A lock that cannot be taken is an error,
// and the write does not run: a link or a folder at the lock's name, a
// lock file that cannot be opened. A lock file this account may only read
// (another account's) is locked through a read: any account that can read
// the index can take it. Where the tree's file system takes no locks at
// all (flock(2) is not there), the write goes on, and the lock's Missing
// says so for the caller to show.
func LockTree(tree string) (*TreeLock, error) {
	p := filepath.Join(tree, TreeLockFile)
	for range 3 {
		f, writable, err := openLockFile(p)
		if err != nil {
			return nil, fmt.Errorf("the write lock %s cannot be opened, so the write does not run: %w", p, err)
		}
		if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
			f.Close()
			return nil, fmt.Errorf("the write lock %s is not a file, so the write does not run", p)
		}
		held, err := tryLock(f)
		if err != nil {
			f.Close()
			if lockUnsupported(err) {
				return &TreeLock{Missing: fmt.Sprintf("the file system of %s takes no locks (%v), so two writes of it at once are not kept apart", tree, err)}, nil
			}
			return nil, fmt.Errorf("the write lock %s cannot be taken, so the write does not run: %w", p, err)
		}
		if !held {
			b := make([]byte, 200)
			n, _ := f.ReadAt(b, 0)
			f.Close()
			if who := strings.TrimSpace(string(b[:max(n, 0)])); who != "" {
				return nil, fmt.Errorf("%w (%s)", ErrTreeLocked, who)
			}
			return nil, ErrTreeLocked
		}
		// The file locked must be the one at its name: one that a holder
		// removed as it let go is locked again from the top.
		a, aerr := f.Stat()
		b, berr := os.Lstat(p)
		if aerr != nil || berr != nil || !os.SameFile(a, b) {
			f.Close()
			continue
		}
		if writable {
			host, _ := os.Hostname()
			f.Truncate(0)
			f.WriteAt([]byte(fmt.Sprintf("process %d on %s since %s\n", os.Getpid(), host, time.Now().UTC().Format(time.RFC3339))), 0)
		}
		return &TreeLock{f: f, path: p}, nil
	}
	return nil, fmt.Errorf("the write lock %s was replaced each time it was taken, so the write does not run", p)
}

// Unlock removes the lock file and lets the lock go.
func (l *TreeLock) Unlock() {
	if l == nil || l.f == nil {
		return
	}
	os.Remove(l.path)
	l.f.Close()
	l.f = nil
}
