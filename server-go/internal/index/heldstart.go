package index

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/skipfile"
	"github.com/parallelworks/activate-studio/server-go/internal/staging"
)

// startLookWait bounds the look at start (LookAtStart): a drive that does
// not answer in that time is left to the first sync.
var startLookWait = 3 * time.Second

// startLookAt, in a test, is called as the look at start begins on a
// folder, as a drive that does not answer would hold it.
var startLookAt func(rel string)

// startLookBegins, in a test, is called as the bounded part of the look
// at start begins, before anything there touches the main folder.
var startLookBegins func()

// LookAtStart finds again, as the Studio starts, the holds of the main
// library that live in memory only (folderEmpty, heldFolders), before the
// server takes a write: until the first sync, which scans the whole folder
// first, a write into a folder held would be taken, land beside the
// mount, and its follow would replace that folder's part of the index.
//
// It looks only where the record says a drive may be gone, so it costs a
// stat or two. The main folder: its inode against the one recorded, and
// where it changed, whether it holds a file now and its index does
// (HoldOf's rule, HoldOther only; a hold of a folder whose inode is not
// known lets writes go on, and is the first sync's). A folder below the
// top: only one the last pass recorded as a mount, its inode against the
// one recorded (heldBelow), and where heldBelow keeps it, whether it holds
// a file now and its index does (IndexHolds). Each is looked at on its
// own. Only where the main folder was indexed before, as for the sync,
// and that is part of the look: the whole look ends after startLookWait,
// a drive that does not answer by then is left to the first sync, and
// what it finds later is not used.
func (ix *Indexer) LookAtStart() {
	if ix.library != "" {
		return
	}
	var (
		mu    sync.Mutex
		done  bool
		got   []startHold
		ended = make(chan struct{})
	)
	// The test hooks are read here, so that a look left behind reads no
	// variable a test sets after it.
	begins, at := startLookBegins, startLookAt
	go func() {
		defer close(ended)
		ix.lookAtStart(begins, at, func(f startHold) {
			mu.Lock()
			defer mu.Unlock()
			if !done {
				got = append(got, f)
			}
		})
	}()
	select {
	case <-ended:
	case <-time.After(startLookWait):
	}
	mu.Lock()
	done = true
	got = slices.Clone(got)
	mu.Unlock()
	top, held := outermost(got)
	if !top && len(held) == 0 {
		return
	}
	ix.mu.Lock()
	if top {
		ix.folderEmpty, ix.folderOther = true, true
	} else {
		ix.heldFolders = held
	}
	ix.mu.Unlock()
	if top {
		ix.note("index: " + ix.P.KBRoot + " is empty as the Studio starts and is not the folder indexed; the index is kept as it was until it has files again or is rebuilt")
		return
	}
	for _, h := range held {
		ix.note("index: " + filepath.Join(ix.P.KBRoot, h.Rel) + " is empty as the Studio starts; its part of the index is kept as it was until it has files again or the index is rebuilt")
	}
}

// startHold is a folder LookAtStart found held.
type startHold struct {
	rel   string
	other bool
}

// lookAtStart is LookAtStart's look, all of it under its bound: whether
// the main folder was indexed before touches the main folder's path
// (config.SameFolder), and each folder is looked at on its own; add is
// called for each folder found held. begins and at are the test hooks.
func (ix *Indexer) lookAtStart(begins func(), at func(rel string), add func(startHold)) {
	if begins != nil {
		begins()
	}
	if !ix.IndexedBefore() {
		return
	}
	ct := LoadCtimes(ix.P.SweepState)
	if ct.inos == nil {
		return
	}
	skip := ix.SkipDirs()
	var wg sync.WaitGroup
	for rel := range ct.inos {
		if rel != "" && ct.MountOf(rel) != AMount {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if at != nil {
				at(rel)
			}
			if hold, other := ix.heldAtStart(ct, rel, skip); hold {
				add(startHold{rel, other})
			}
		}()
	}
	wg.Wait()
}

// outermost is what LookAtStart holds of the folders it found: the main
// folder (top), or else each folder found that no other folder found
// holds, outer folders first.
func outermost(got []startHold) (top bool, held []HeldFolder) {
	got = slices.Clone(got)
	slices.SortFunc(got, func(a, b startHold) int {
		if c := cmp.Compare(strings.Count(a.rel, "/"), strings.Count(b.rel, "/")); c != 0 {
			return c
		}
		return cmp.Compare(a.rel, b.rel)
	})
	for _, f := range got {
		if f.rel == "" {
			top = true
			continue
		}
		if slices.ContainsFunc(held, func(h HeldFolder) bool { return strings.HasPrefix(f.rel, h.Rel+"/") }) {
			continue
		}
		held = append(held, HeldFolder{Rel: f.rel, Other: f.other})
	}
	return top, held
}

// heldAtStart is LookAtStart's look at one folder: the main folder ("")
// by HoldOf's rule, held only as another folder, or a folder below it by
// heldBelow.
func (ix *Indexer) heldAtStart(ct Ctimes, rel string, skip []string) (hold, other bool) {
	abs := filepath.Join(ix.P.KBRoot, filepath.FromSlash(rel))
	st, err := os.Stat(abs)
	if err != nil || !st.IsDir() {
		return false, false
	}
	now := inodeOf(abs, st)
	if rel == "" {
		was := ct.inos[""]
		if was == 0 || now == 0 || was == now {
			return false, false
		}
		hold, other = true, true
	} else {
		hold, other = ct.heldBelow(Scan{Ino: map[string]uint64{rel: now}}, rel)
	}
	if !hold || !nothingIn(abs, skip) || !IndexHolds(filepath.Join(ix.P.GufiIndex, filepath.FromSlash(rel))) {
		return false, false
	}
	return hold, other
}

// nothingIn is EmptyNow for the tree at root without a whole scan: root
// can be listed and has no file in it or below it but a file manager's
// own, in folders it can list. It stops at the first file.
func nothingIn(root string, skip []string) bool {
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	passOver := skipfile.Set(skip)
	found := errors.New("found")
	listed := false
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if p == root {
			listed = true
			return nil
		}
		if d.IsDir() {
			if passOver[d.Name()] || staging.Name(d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if !finderFiles[d.Name()] {
			return found
		}
		return nil
	})
	return err == nil && listed
}
