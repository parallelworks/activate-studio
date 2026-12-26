package index

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// stopKillGrace is the time a program of a job has between TERM and KILL
// when the job is cut off by the Studio's stop (app.Stopping): the desktop
// window kills the server 5 s after its TERM, and on macOS nothing would
// end a program left past that. Stopped by a person, a program keeps 5 s.
const stopKillGrace = 2 * time.Second

// setAside renames the tree p to a name of its own that ends in ".gone"
// (stagingName), the first of p.gone, p.gone-1, p.gone-2, ... that is not
// there: a set aside tree an earlier stop left keeps its name, and p is
// free for the next job that builds there. It returns the new name.
func setAside(p string) (string, error) {
	return setAsideAs(p, p)
}

// setAsideAs is setAside, with the new name made from like (freeAside).
func setAsideAs(p, like string) (string, error) {
	q, err := freeAside(like)
	if err != nil {
		return "", err
	}
	if err := renameTree(p, q); err != nil {
		return "", err
	}
	return q, nil
}

// freeAside is the first of p.gone, p.gone-1, p.gone-2, ... not there.
func freeAside(p string) (string, error) {
	for n := 0; n < 10000; n++ {
		q := p + ".gone"
		if n > 0 {
			q = fmt.Sprintf("%s.gone-%d", p, n)
		}
		if _, err := os.Lstat(q); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		return q, nil
	}
	return "", fmt.Errorf("%s: no free name to set it aside", p)
}

// dropStaging removes a job's staging copy of the index once the job is
// over. It sets the copy aside first (setAside), so that the name is free
// for the next job here, or for the next Studio's, whatever comes after.
// Cut off by the Studio's stop, it leaves the copy there for the next
// start (removeStaging), so the stop does not wait for a large tree;
// otherwise it removes it from its new name before the job ends, and a
// stop that comes meanwhile ends that removal between folders.
//
// A library's build (LibraryWork) removes its copy as before: no start
// looks for copies in a library's folders.
func (c *jobCtx) dropStaging(p string) {
	if c.ix.library != "" {
		rmTree(p)
		return
	}
	if _, err := os.Lstat(p); err != nil {
		return
	}
	q, err := setAside(p)
	if err != nil {
		rmTree(p)
		return
	}
	if c.ix.App != nil && c.ix.App.Stopping() {
		return
	}
	c.ix.removals.removeUntil(c.ix.removals.context(), q)
}

// removals is the removal of set aside trees in the background: the
// Studio's stop ends it between folders and waits for it before the index
// lock is released (StopJobs).
type removals struct {
	mu      sync.Mutex
	ctx     context.Context
	cancel  context.CancelFunc
	stopped bool
	wg      sync.WaitGroup
}

// removeBetween, for tests, is called before each folder or file is
// removed (removeUntil); removeEntry removes one, renameTree sets a tree
// aside, and removeWhole removes one at once (removeTree).
var (
	removeBetween func()
	removeEntry   = os.Remove
	renameTree    = os.Rename
	removeWhole   = rmTree
)

// start runs fn in the background with a context that ends at the stop;
// false, and fn does not run, once the stop has begun.
func (r *removals) start(fn func(ctx context.Context)) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped {
		return false
	}
	ctx := r.ctxLocked()
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		fn(ctx)
	}()
	return true
}

// context ends at the stop: already ended once it has begun.
func (r *removals) context() context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ctxLocked()
}

func (r *removals) ctxLocked() context.Context {
	if r.ctx == nil {
		r.ctx, r.cancel = context.WithCancel(context.Background())
		if r.stopped {
			r.cancel()
		}
	}
	return r.ctx
}

// stop ends the removals under way, between folders; none starts after.
func (r *removals) stop() {
	r.mu.Lock()
	r.stopped = true
	if r.cancel != nil {
		r.cancel()
	}
	r.mu.Unlock()
}

// removeUntil removes the tree p as rmTree does, one folder at a time,
// and stops between folders once ctx ends, leaving the rest for the next
// start (it returns ctx's error then). A folder its owner may not list or
// change is opened first. What cannot be removed (a file held open on a
// file server, a folder another account owns) is left, the rest is
// removed all the same, and the first such error is returned.
func (r *removals) removeUntil(ctx context.Context, p string) error {
	var first error
	keep := func(err error) {
		if err != nil && !errors.Is(err, fs.ErrNotExist) && first == nil {
			first = err
		}
	}
	var walk func(p string) bool
	walk = func(p string) bool {
		if ctx.Err() != nil {
			return false
		}
		if removeBetween != nil {
			removeBetween()
		}
		st, err := os.Lstat(p)
		if err != nil {
			keep(err)
			return true
		}
		if !st.IsDir() {
			keep(removeEntry(p))
			return true
		}
		entries, err := os.ReadDir(p)
		if err != nil {
			openDir(filepath.Dir(p))
			openDir(p)
			if entries, err = os.ReadDir(p); err != nil {
				keep(err)
				return true
			}
		}
		for _, e := range entries {
			q := filepath.Join(p, e.Name())
			if e.IsDir() {
				if !walk(q) {
					return false
				}
				continue
			}
			if err := removeEntry(q); err != nil && !errors.Is(err, fs.ErrNotExist) {
				openDir(p)
				keep(removeEntry(q))
			}
		}
		if err := removeEntry(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			openDir(filepath.Dir(p))
			keep(removeEntry(p))
		}
		return true
	}
	if !walk(p) {
		return ctx.Err()
	}
	return first
}

// removeAside removes the set aside trees in the background (removals),
// with this process holding the index lock, and says in the index log what
// it removed, or that the stop cut it off; what names them there.
func (ix *Indexer) removeAside(trees []string, what string) {
	if len(trees) == 0 {
		return
	}
	ix.removals.start(func(ctx context.Context) {
		var gone []string
		for _, p := range trees {
			if err := ix.removals.removeUntil(ctx, p); err != nil {
				if ctx.Err() != nil {
					ix.Log.Write(fmt.Sprintf("index: the Studio stopped while %s were removed; the next start goes on (%s)", what, strings.Join(names(trees), ", ")))
					return
				}
				ix.Log.Write(fmt.Sprintf("index: of %s, %s could not be removed: %v", what, filepath.Base(p), err))
				continue
			}
			gone = append(gone, stagingBase(p))
		}
		if len(gone) > 0 {
			ix.Log.Write(fmt.Sprintf("index: removed %s: %s", what, strings.Join(gone, ", ")))
		}
	})
}

// stagingBase is a staging copy's name without what setAside added.
func stagingBase(p string) string {
	n := filepath.Base(p)
	if i := strings.LastIndex(n, ".gone"); i > 0 {
		return n[:i]
	}
	return n
}

func names(trees []string) []string {
	out := make([]string, len(trees))
	for i, p := range trees {
		out[i] = stagingBase(p)
	}
	return out
}
