package index

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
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
// own, and the whole look ends after startLookWait: a drive that does not
// answer by then is left to the first sync, and what it finds later is
// not used. Only where the main folder was indexed before, as for the
// sync.
func (ix *Indexer) LookAtStart() {
	if ix.library != "" || !ix.IndexedBefore() {
		return
	}
	ct := LoadCtimes(ix.P.SweepState)
	if ct.inos == nil {
		return
	}
	skip := ix.SkipDirs()
	var rels []string
	if _, recorded := ct.inos[""]; recorded {
		rels = append(rels, "")
	}
	for rel := range ct.inos {
		if rel != "" && ct.MountOf(rel) == AMount {
			rels = append(rels, rel)
		}
	}
	if len(rels) == 0 {
		return
	}
	type found struct {
		rel         string
		hold, other bool
	}
	var (
		mu    sync.Mutex
		done  bool
		got   []found
		wg    sync.WaitGroup
		ended = make(chan struct{})
	)
	for _, rel := range rels {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if startLookAt != nil {
				startLookAt(rel)
			}
			hold, other := ix.heldAtStart(ct, rel, skip)
			mu.Lock()
			defer mu.Unlock()
			if !done && hold {
				got = append(got, found{rel, hold, other})
			}
		}()
	}
	go func() { wg.Wait(); close(ended) }()
	select {
	case <-ended:
	case <-time.After(startLookWait):
	}
	mu.Lock()
	done = true
	got = slices.Clone(got)
	mu.Unlock()
	sort.Slice(got, func(i, j int) bool {
		return strings.Count(got[i].rel, "/") < strings.Count(got[j].rel, "/") || got[i].rel < got[j].rel
	})
	var held []HeldFolder
	top := false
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
