package search

import (
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// countedTTL is how long a tree's folder count is kept once it is big enough
// that counting it again would cost more than a better thread count saves.
const countedTTL = 5 * time.Minute

// countedFloor is the fewest folders whose count is kept: a smaller tree is
// counted again on every walk, in microseconds, so one that grows is never
// walked with too few threads, however few processors set the limit.
const countedFloor = 16

type counted struct {
	n  int
	at time.Time
}

var folderCounts sync.Map // index root -> counted

// walkThreads is how many threads a walk over local index roots gets.
// gufi_query sets each thread up one after another before the walk starts,
// at about the cost of searching one folder, so a tree of f folders is
// walked fastest by about √f threads: 1 for one folder, all of them from
// threads² folders on.
func walkThreads(roots []string) int {
	most := localThreads()
	f := 0
	for _, r := range roots {
		f += treeFolders(r, most*most)
	}
	return min(most, max(1, int(math.Ceil(math.Sqrt(float64(f))))))
}

// treeFolders counts the folders of an index tree, up to limit. A count of
// at least a quarter of limit, and at least countedFloor, is kept for
// countedTTL; a smaller tree is counted on every walk, for less than a
// millisecond, so it is never walked with too few threads after it grows.
func treeFolders(root string, limit int) int {
	if c, ok := folderCounts.Load(root); ok && time.Since(c.(counted).at) < countedTTL {
		return min(c.(counted).n, limit)
	}
	n := 0
	queue := []string{root}
	for len(queue) > 0 && n < limit {
		dir := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		n++
		for _, e := range entries {
			if e.IsDir() {
				queue = append(queue, filepath.Join(dir, e.Name()))
			}
		}
	}
	if n >= countedFloor && n*4 >= limit {
		folderCounts.Store(root, counted{n, time.Now()})
	}
	return n
}
