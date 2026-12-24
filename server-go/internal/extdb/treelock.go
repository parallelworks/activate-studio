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
}

// ErrTreeLocked is the error of LockTree where another holds the lock.
var ErrTreeLocked = errors.New("another write of this index is running")

// LockTree takes tree's write lock, not waited for. Where another process
// holds it, the error says which. Where the tree's file system has no
// locks, or the lock file cannot be made there, the write goes on without
// one, as before.
func LockTree(tree string) (*TreeLock, error) {
	p := filepath.Join(tree, TreeLockFile)
	for range 3 {
		f, err := openLockFile(p)
		if err != nil {
			return &TreeLock{}, nil
		}
		held, err := tryLock(f)
		if err != nil {
			f.Close()
			return &TreeLock{}, nil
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
		host, _ := os.Hostname()
		f.Truncate(0)
		f.WriteAt([]byte(fmt.Sprintf("process %d on %s since %s\n", os.Getpid(), host, time.Now().UTC().Format(time.RFC3339))), 0)
		return &TreeLock{f: f, path: p}, nil
	}
	return &TreeLock{}, nil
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
