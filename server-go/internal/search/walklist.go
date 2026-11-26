package search

import (
	"context"
	"math"
	"runtime"
	"strings"
	"sync"
	"time"
)

// unlistedFor is how long a tree whose folders can't be given as a list
// (not plain, past the cache's folders, unreadable) keeps the whole walk
// before it is listed again.
const unlistedFor = 10 * time.Minute

// fillEvery spaces a root's reads of missing counts, so a cache that keeps
// starting over (more folders across libraries than it holds) costs a
// read a minute, not one a search.
var fillEvery = time.Minute

type walkLists struct {
	mu sync.Mutex
	// filled is when a root's folders' counts were last read for a list;
	// unlisted, when a root was last found unable to take a list.
	filled   map[string]time.Time
	unlisted map[string]time.Time
	bg       sync.WaitGroup
}

// walkList is the folders a local walk from root has to open, those with
// entries, for gufi_query's --path-list, when the per-folder cache knows
// every folder's counts (ok); else the walk goes over the whole tree. A
// cache that lacks some folder's counts reads them after this walk, for
// the next, at most once a minute a root.
func (e *Engine) walkList(root string) (dirs []string, ok bool) {
	if e.Tags == nil || runtime.GOOS == "windows" {
		return nil, false
	}
	w := &e.walkLists
	w.mu.Lock()
	skip := time.Since(w.unlisted[root]) < unlistedFor
	w.mu.Unlock()
	if skip {
		return nil, false
	}
	dirs, fill, ok := e.Tags.FoldersWithEntries(root)
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case ok:
	case !fill:
		if w.unlisted == nil || len(w.unlisted) >= keptRoots {
			w.unlisted = map[string]time.Time{}
		}
		w.unlisted[root] = time.Now()
	case time.Since(w.filled[root]) >= fillEvery:
		if w.filled == nil || len(w.filled) >= keptRoots {
			w.filled = map[string]time.Time{}
		}
		w.filled[root] = time.Now()
		w.bg.Go(func() { e.Tags.FolderTotals(context.Background(), root, "") })
	}
	return dirs, ok
}

// keptRoots bounds the roots remembered as unable to take a list.
const keptRoots = 64

// listArgs are gufi_query's options to walk only dirs, read from stdin,
// none descended into, and that list.
func listArgs(dirs []string) ([]string, []byte) {
	var b strings.Builder
	for _, d := range dirs {
		b.WriteString(d)
		b.WriteByte('\n')
	}
	return []string{"--path-list", "/dev/stdin", "--max-level", "0"}, []byte(b.String())
}

// listThreads is walkThreads for a walk over n listed folders.
func listThreads(n int) int {
	return min(localThreads(), max(1, int(math.Ceil(math.Sqrt(float64(n))))))
}
