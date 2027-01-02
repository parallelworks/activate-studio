package extract

import (
	"context"
	"fmt"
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
// theirs), each with where to log a lock waited for too long.
var cacheRoots sync.Map

// useCache notes cacheRoot as a cache whose entries this process writes,
// and log (nil keeps the one noted).
func useCache(cacheRoot string, log func(string)) {
	if cacheRoot == "" {
		return
	}
	root := filepath.Clean(cacheRoot)
	if log != nil {
		cacheRoots.Store(root, log)
		return
	}
	cacheRoots.LoadOrStore(root, func(string) {})
}

// cacheOf is the cache entry file is in, "" where none is noted, and its log.
func cacheOf(file string) (string, func(string)) {
	found, log := "", func(string) {}
	cacheRoots.Range(func(k, v any) bool {
		root := k.(string)
		if strings.HasPrefix(file, root+string(filepath.Separator)) && len(root) > len(found) {
			found, log = root, v.(func(string))
		}
		return true
	})
	return found, log
}

// makeEntriesLock makes cacheRoot's lock file where there is none.
func makeEntriesLock(cacheRoot string) {
	if f, err := os.OpenFile(filepath.Join(cacheRoot, entriesLockFile), os.O_RDWR|os.O_CREATE, 0o600); err == nil {
		f.Close()
	}
}

// entriesLockWait is how long a write waits for the lock between tries.
const entriesLockWait = 20 * time.Millisecond

// entriesSharedMost is the most a shared write waits for the lock: past
// it, the one that holds it alone is taken to be stopped or its file
// system to hang, and the write goes on without the lock, as every write
// did before it, rather than hold up the library's build.
var entriesSharedMost = 10 * time.Second

// withEntries runs fn holding the lock of the cache file is in: shared,
// waited for at most entriesSharedMost or until ctx ends, or with alone,
// tried until ctx ends. Where the lock cannot be had (no cache noted, a
// file system that takes no locks, a lock file that cannot be opened, a
// shared wait past its limit), fn runs without it, as every write did
// before the lock; a ctx that ends first is the error.
func withEntries(ctx context.Context, file string, alone bool, fn func() error) error {
	root, log := cacheOf(file)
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
	var most <-chan time.Time
	if !alone {
		t := time.NewTimer(entriesSharedMost)
		defer t.Stop()
		most = t.C
	}
	for {
		held, err := tryEntries(f, alone)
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
		case <-most:
			log(fmt.Sprintf("the lock of the extraction cache's entries was held for more than %s; %s is written without it", entriesSharedMost, filepath.Base(file)))
			return fn()
		case <-time.After(entriesLockWait):
		}
	}
}

// tryEntries takes f's lock, alone or shared, where it can be had now.
func tryEntries(f *os.File, alone bool) (bool, error) {
	err := lockEntries(f, alone, false)
	if err == errEntriesHeld {
		return false, nil
	}
	return err == nil, err
}
