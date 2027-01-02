package extract

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// entriesLockFile is the file in a cache's top folder whose lock keeps
// ReadRest's write of an entry apart from every other: a pass, a person's
// Re-read, the look, a file dropped. The others take it shared, around
// their write alone, so they never wait for each other; ReadRest takes it
// alone, around the check that the entry is still the one it read and the
// rename. So an entry is never made of two readings: a write that comes
// first is seen by ReadRest's check, which then writes nothing, and one
// that comes after replaces ReadRest's entry whole.
const entriesLockFile = ".entries.lock"

// cacheRoots are the caches this process writes entries in, whose lock
// a write of a file under them takes (Update, NotePages and ReadRest add
// theirs).
var cacheRoots sync.Map

// useCache notes cacheRoot as a cache whose entries this process writes.
func useCache(cacheRoot string) {
	if cacheRoot != "" {
		cacheRoots.Store(filepath.Clean(cacheRoot), true)
	}
}

// cacheOf is the cache entry file is in, "" where none is noted.
func cacheOf(file string) string {
	found := ""
	cacheRoots.Range(func(k, _ any) bool {
		root := k.(string)
		if strings.HasPrefix(file, root+string(filepath.Separator)) && len(root) > len(found) {
			found = root
		}
		return true
	})
	return found
}

// makeEntriesLock makes cacheRoot's lock file where there is none.
func makeEntriesLock(cacheRoot string) {
	if f, err := os.OpenFile(filepath.Join(cacheRoot, entriesLockFile), os.O_RDWR|os.O_CREATE, 0o600); err == nil {
		f.Close()
	}
}

// entriesLockWait is how long ReadRest waits for the lock between tries.
const entriesLockWait = 20 * time.Millisecond

// withEntries runs fn holding the lock of the cache file is in: shared,
// waiting for it, or with alone, tried until ctx ends. Where the lock
// cannot be had (no cache noted, a file system that takes no locks, a
// lock file that cannot be opened), fn runs without it, as every write
// did before the lock; a ctx that ends first is the error.
func withEntries(ctx context.Context, file string, alone bool, fn func() error) error {
	root := cacheOf(file)
	if root == "" {
		return fn()
	}
	// Only ReadRest makes the lock file, when a batch begins (makeEntriesLock):
	// a cache whose pages no one asked for has none, and its writes take
	// none. A write begun before the file was made ends long before the
	// batch's check, which sees it.
	flag := os.O_RDONLY
	if alone {
		flag = os.O_RDWR | os.O_CREATE
	}
	f, err := os.OpenFile(filepath.Join(root, entriesLockFile), flag, 0o600)
	if err != nil {
		return fn()
	}
	defer f.Close()
	if !alone {
		if lockEntries(f, false, true) != nil {
			return fn()
		}
		defer unlockEntries(f)
		return fn()
	}
	for {
		held, err := tryEntries(f)
		if err != nil {
			return fn()
		}
		if held {
			defer unlockEntries(f)
			return fn()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(entriesLockWait):
		}
	}
}

// tryEntries takes f's lock alone if no one holds it.
func tryEntries(f *os.File) (bool, error) {
	err := lockEntries(f, true, false)
	if err == errEntriesHeld {
		return false, nil
	}
	return err == nil, err
}
