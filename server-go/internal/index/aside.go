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
		if err := os.Rename(p, q); err != nil {
			return "", err
		}
		return q, nil
	}
	return "", fmt.Errorf("%s: no free name to set it aside", p)
}

// dropStaging removes a job's staging copy of the index once the job is
// over. Cut off by the Studio's stop, it sets the copy aside instead, at
// once, and the next start removes it (removeStaging): the stop does not
// wait for a large tree, and the name is free for that start's jobs.
func (c *jobCtx) dropStaging(p string) {
	if c.ix.App != nil && c.ix.App.Stopping() {
		if _, err := os.Lstat(p); err != nil {
			return
		}
		if _, err := setAside(p); err == nil {
			return
		}
	}
	rmTree(p)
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
	// between, for tests, is called before each folder is removed.
	between func()
}

// start runs fn in the background with a context that ends at the stop;
// false, and fn does not run, once the stop has begun.
func (r *removals) start(fn func(ctx context.Context)) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped {
		return false
	}
	if r.ctx == nil {
		r.ctx, r.cancel = context.WithCancel(context.Background())
	}
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		fn(r.ctx)
	}()
	return true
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
// start. A folder its owner may not list or change is opened first.
func (r *removals) removeUntil(ctx context.Context, p string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.between != nil {
		r.between()
	}
	st, err := os.Lstat(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if !st.IsDir() {
		return os.Remove(p)
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		openDir(filepath.Dir(p))
		openDir(p)
		if entries, err = os.ReadDir(p); err != nil {
			return err
		}
	}
	for _, e := range entries {
		q := filepath.Join(p, e.Name())
		if e.IsDir() {
			if err := r.removeUntil(ctx, q); err != nil {
				return err
			}
			continue
		}
		if err := os.Remove(q); err != nil && !errors.Is(err, fs.ErrNotExist) {
			openDir(p)
			if err := os.Remove(q); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		openDir(filepath.Dir(p))
		return os.Remove(p)
	}
	return nil
}

// removeAside removes the set aside trees in the background (removals),
// with this process holding the index lock, and says in the index log what
// it removed, or that the stop cut it off.
func (ix *Indexer) removeAside(trees []string) {
	if len(trees) == 0 {
		return
	}
	ix.removals.start(func(ctx context.Context) {
		var gone []string
		for _, p := range trees {
			if err := ix.removals.removeUntil(ctx, p); err != nil {
				if ctx.Err() != nil {
					ix.Log.Write(fmt.Sprintf("index: the Studio stopped while the staging copies of jobs a stop cut off were removed; the next start goes on (%s)", strings.Join(names(trees), ", ")))
					return
				}
				ix.Log.Write(fmt.Sprintf("index: a staging copy of a job a stop cut off could not be removed: %s: %v", filepath.Base(p), err))
				continue
			}
			gone = append(gone, stagingBase(p))
		}
		if len(gone) > 0 {
			ix.Log.Write(fmt.Sprintf("index: removed the staging copies of jobs a stop cut off: %s", strings.Join(gone, ", ")))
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
