package index

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/semanticmap"
)

// ---- the background sync ----

// pruneStarted, where a test sets it, runs as a sweep's prune of the
// whole caches starts.
var pruneStarted func()

// pruneAllEvery is how often a sync prunes the whole caches and not just
// its folders': for temporary files an hour old, and previews of files no
// sync covers (a folder left out of the index).
const pruneAllEvery = time.Hour

// pruneCaches prunes the extract, preview and model caches of the folder
// rel, and of every folder below it where deep.
func (ix *Indexer) pruneCaches(ctx context.Context, rel string, deep bool) {
	// The first tidy of the whole extract cache compresses the entries
	// written before compression (extract.CompressEntry), once: a marker
	// file says it is done, so later tidies read no entry. A tidy cut
	// short by ctx leaves no marker, so the next one finishes the job.
	marker := filepath.Join(ix.P.ExtractCache, compressedMarker)
	compress := rel == "" && deep && !exists(marker)
	ix.pruneCache(ctx, ix.P.ExtractCache, ".txt", rel, deep, compress)
	if compress && ctx.Err() == nil {
		if f, err := os.Create(marker); err == nil {
			f.Close()
		}
	}
	made := kb.Roots{IndexBase: ix.P.IndexBase}.Renderings("")
	ix.pruneCache(ctx, filepath.Join(made, "office"), ".pdf", rel, deep, false)
	ix.pruneCache(ctx, filepath.Join(made, "models"), ".json", rel, deep, false)
}

// compressedMarker is the file in the extract cache that says its entries
// from before compression have been compressed.
const compressedMarker = ".compressed"

// pruneCache removes cache entries whose source file no longer exists,
// compressing those it keeps where compress is set, until ctx ends.
func (ix *Indexer) pruneCache(ctx context.Context, cacheRoot, kind, rel string, deep, compress bool) {
	var walk func(dir, rel string)
	walk = func(dir, rel string) {
		if ctx.Err() != nil {
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		var long map[string]bool
		// An extract entry is kept while the file it is named for exists,
		// one with a long name by its cut-short name (kb.ExtractName).
		hasSource := func(entry string) bool {
			name := strings.TrimSuffix(entry, ".txt")
			if exists(filepath.Join(ix.P.KBRoot, rel, name)) && kb.ExtractName(name) == entry {
				return true
			}
			if long == nil {
				long = map[string]bool{}
				files, _ := os.ReadDir(filepath.Join(ix.P.KBRoot, rel))
				for _, f := range files {
					if n := kb.ExtractName(f.Name()); n != f.Name()+".txt" {
						long[n] = true
					}
				}
			}
			return long[entry]
		}
		for _, e := range entries {
			if ctx.Err() != nil {
				return
			}
			abs := filepath.Join(dir, e.Name())
			childRel := e.Name()
			if rel != "" {
				childRel = rel + "/" + e.Name()
			}
			if e.IsDir() {
				if deep {
					walk(abs, childRel)
				}
				continue
			}
			keep := false
			switch {
			case strings.HasSuffix(e.Name(), ".tmp"):
				var age time.Duration
				if st, err := os.Stat(abs); err == nil {
					age = time.Since(st.ModTime())
				}
				keep = age < time.Hour
			case kind == ".txt" && strings.HasSuffix(e.Name(), ".txt"):
				keep = hasSource(e.Name())
				if keep && compress {
					extract.CompressEntry(abs)
				}
			case kind == ".pdf" && strings.HasSuffix(e.Name(), ".pdf"):
				base := filepath.Join(ix.P.KBRoot, filepath.Dir(childRel), strings.TrimSuffix(e.Name(), ".pdf"))
				for _, ext := range []string{".docx", ".pptx", ".xlsx", ".doc", ".ppt", ".xls", ".odt", ".odp", ".ods"} {
					if exists(base + ext) {
						keep = true
						break
					}
				}
			default:
				keep = true
			}
			if !keep {
				os.Remove(abs)
			}
		}
	}
	walk(filepath.Join(cacheRoot, rel), rel)
}

// scanKbDirs is each folder's latest change, and the folders denied.
func (ix *Indexer) scanKbDirs() Scan {
	return ix.scanKbDirsProgress(nil)
}

// scanKbDirsProgress is scanKbDirs, reporting how many folders the walk has
// read as it goes.
func (ix *Indexer) scanKbDirsProgress(progress func(done int)) Scan {
	return ix.scanKbDirsUntil(context.Background(), progress)
}

// scanKbDirsUntil is scanKbDirsProgress, cut short once ctx ends: nothing
// of such a scan is noted, and it is not to be used.
func (ix *Indexer) scanKbDirsUntil(ctx context.Context, progress func(done int)) Scan {
	s := ScanLatestUntil(ctx, ix.P.KBRoot, ix.SkipDirs(), progress)
	if ctx.Err() != nil {
		return s
	}
	ix.mu.Lock()
	ix.kbDenied = s.Denied
	ix.mu.Unlock()
	var abs []string
	for _, rel := range s.Denied {
		if rel == "" {
			abs = append(abs, ix.P.KBRoot)
		} else {
			abs = append(abs, filepath.Join(ix.P.KBRoot, rel))
		}
	}
	ix.recordDenied(abs)
	return s
}

func (ix *Indexer) underDenied(rel string) bool {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	for _, d := range ix.kbDenied {
		if d == "" || rel == d || strings.HasPrefix(rel, d+"/") {
			return true
		}
	}
	return false
}

// sweepState is sweep-state.json: each folder's latest change as the sync
// recorded it ("." for the root), in the order it was written.
type sweepState struct {
	keys []string
	m    map[string]float64
}

func (s *sweepState) set(k string, v float64) {
	if _, ok := s.m[k]; !ok {
		s.keys = append(s.keys, k)
	}
	s.m[k] = v
}

// MarshalJSON writes it as JSON.stringify does: keys that are array
// indexes first, ascending, then the rest in order.
func (s sweepState) MarshalJSON() ([]byte, error) {
	var idx, rest []string
	for _, k := range s.keys {
		if isArrayIndex(k) {
			idx = append(idx, k)
		} else {
			rest = append(rest, k)
		}
	}
	sort.Slice(idx, func(i, j int) bool {
		a, _ := strconv.ParseUint(idx[i], 10, 32)
		b, _ := strconv.ParseUint(idx[j], 10, 32)
		return a < b
	})
	var b strings.Builder
	b.WriteByte('{')
	for i, k := range append(idx, rest...) {
		if i > 0 {
			b.WriteByte(',')
		}
		kj, _ := json.Marshal(k)
		b.Write(kj)
		b.WriteByte(':')
		b.WriteString(strconv.FormatFloat(s.m[k], 'f', -1, 64))
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

func isArrayIndex(k string) bool {
	if k == "" || (len(k) > 1 && k[0] == '0') {
		return false
	}
	n, err := strconv.ParseUint(k, 10, 32)
	return err == nil && n < 1<<32-1
}

func (ix *Indexer) loadSweepState() sweepState {
	s := sweepState{m: map[string]float64{}}
	b, err := os.ReadFile(ix.P.SweepState)
	if err != nil {
		return s
	}
	var m map[string]float64
	if json.Unmarshal(b, &m) != nil {
		return s
	}
	for _, k := range objectKeys(b) {
		if v, ok := m[k]; ok {
			s.set(k, v)
		}
	}
	return s
}

// sweepSnapshot is each folder's latest change, keyed as the sync records
// them, and the scan it came from.
func (ix *Indexer) sweepSnapshot() (sweepState, Scan) {
	scan := ix.scanKbDirs()
	s := sweepState{m: map[string]float64{}}
	for _, rel := range scan.Order {
		k := rel
		if k == "" {
			k = "."
		}
		s.set(k, float64(scan.Latest[rel]))
	}
	return s, scan
}

func (ix *Indexer) saveSweepState(s sweepState, scan Scan) error {
	return ix.writeSyncState(sweepWrite(s, LoadCtimes(ix.P.SweepState), scan, nil))
}

// nextSyncDir holds the sync state of a tree built apart (jobCtx.apart)
// until the start that puts it in use: kept over the tree in use, it would
// say that tree has what only the new one has.
func (ix *Indexer) nextSyncDir() string { return filepath.Join(ix.P.IndexBase, "sync-next") }

// syncFiles are the sync state's files in dir, by their names there, with
// where the tree in use keeps each.
func (ix *Indexer) syncFiles(dir string) [][2]string {
	state := filepath.Join(dir, "sweep-state.json")
	return [][2]string{
		{state, ix.P.SweepState},
		{CtimePath(state), CtimePath(ix.P.SweepState)},
		{InoPath(state), InoPath(ix.P.SweepState)},
		{filepath.Join(dir, "index-depth.json"), ix.P.DepthState},
		{filepath.Join(dir, config.IndexSealName), filepath.Join(ix.P.IndexBase, config.IndexSealName)},
	}
}

// saveNextSync keeps the sync state w of the tree being built for tree;
// with gen, sealed with it at gen (the tree with the folders'
// permissions, whose mark carries gen once it is built).
func (ix *Indexer) saveNextSync(tree string, gen int64, w syncWrite) error {
	d := ix.nextSyncDir()
	if err := rmTree(d); err != nil {
		return err
	}
	var err error
	if gen != 0 {
		err = ix.sealedWrite(d, tree, gen, w)
	} else {
		err = w.writePlain(filepath.Join(d, "sweep-state.json"), filepath.Join(d, "index-depth.json"))
	}
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(d, "tree"), []byte(tree+"\n"), posixaccess.OwnFile(0o644))
}

// settleNextSync, as the server starts, puts in place the sync state of
// the tree built apart where that tree is the one now in use, and drops it
// otherwise. The protected tree's, where it cannot all be put in place, is
// kept for the next start, and this run is not known (notKnownNow): a sync
// on the state in INDEX_BASE would trust a record that is not the tree's.
// The seal goes last, so it never comes in without the rest.
func (ix *Indexer) settleNextSync() {
	d := ix.nextSyncDir()
	b, err := os.ReadFile(filepath.Join(d, "tree"))
	// The protected tree's comes in only where config.ResolveIndex found it
	// sealed for that tree there; the plain tree's where it is that tree's.
	mine := ix.inUse.SyncFrom == d
	if ix.inUse.State == config.IndexOff {
		mine = err == nil && strings.TrimSpace(string(b)) == ix.P.GufiIndex
	}
	if mine {
		// Both in INDEX_BASE: each file is replaced whole.
		for _, f := range ix.syncFiles(d) {
			err := os.Rename(f[0], f[1])
			if errors.Is(err, fs.ErrNotExist) {
				err = os.Remove(f[1])
			}
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				ix.Log.Write("index: the sync state of the index now in use could not be put in place: " + err.Error())
				if ix.inUse.SyncFrom == d {
					ix.notKnownNow("the record of what the index's syncs have seen could not be put in place: " + err.Error())
					return
				}
			}
		}
	} else if ix.inUse.State == config.IndexNotKnown || ix.inUse.Other {
		// Kept for the start that puts its tree in use: one whose place's
		// disk is not mounted yet, or after another main folder.
		return
	}
	if err := rmTree(d); err != nil {
		ix.Log.Write("index: " + err.Error())
	}
}

// pendingDepthChange is the depth change the next sync applies; nil when
// there is nothing to run.
func (ix *Indexer) pendingDepthChange(s Settings) *DepthChange {
	if !exists(filepath.Join(ix.P.GufiIndex, "db.db")) {
		return nil
	}
	if ix.UnreadFiles() != nil {
		// The record is not written over, nor written from settings or
		// lists that were not read (unread.go).
		return nil
	}
	now := DepthRecordOf(s, ix.P.IndexBase).With(ix.SkipDirs(), ix.SkipTypes())
	was := ReadDepthRecord(ix.P.DepthState)
	var ch *DepthChange
	if was != nil {
		ch = DepthChangeOf(*was, now)
	}
	if was == nil || (ch != nil && !ch.Work()) {
		if err := ix.writeSyncState(depthWrite(now)); err != nil {
			ix.Log.Write("index: the depth record could not be written: " + err.Error())
		}
	}
	if ch.Work() {
		return ch
	}
	return nil
}

// applyDepthChange applies a change of depth over the whole folder, on the
// index in place: only the phases the new depth adds.
func (c *jobCtx) applyDepthChange() (*DepthChange, error) {
	ix := c.ix
	ch := ix.pendingDepthChange(c.settings)
	if ch == nil {
		return nil, nil
	}
	c.with(func(j *IndexJob) {
		j.Phases = newPhases()
		j.Label = "Applying the new index depth: " + ch.Label
		if ch.Lists {
			j.Label = "Applying " + ch.Label
		}
	})
	if ch.Lists {
		c.log(fmt.Sprintf("left out: applying %s over the whole folder", ch.Label))
	} else {
		c.log(fmt.Sprintf("depth: applying %s (%s) over the whole folder", c.settings.Depth, ch.Label))
	}
	if c.mirror != nil {
		// Built beside and swapped in: its databases are not written in place,
		// where a new file would not have its folder's permissions yet.
		return ch, c.buildWholeFolder()
	}
	if len(ch.LeftOut) > 0 {
		if n, found := PruneLeftOut(ix.P.GufiIndex, ch.LeftOut); n > 0 {
			c.log("left out: " + PrunedLine(n, found))
		}
	}
	c.phase("names").skip("unchanged")
	if ch.Text {
		if err := c.documents(scope{}, nil); err != nil {
			return nil, err
		}
		if err := c.text(textScope{kbRoot: ix.P.KBRoot, index: ix.P.GufiIndex, cache: ix.P.ExtractCache}); err != nil {
			return nil, err
		}
	} else {
		c.phase("documents").skip("unchanged")
		c.phase("text").skip("unchanged")
	}
	if ch.Meaning {
		if err := c.meaning(meaningScope{index: ix.P.GufiIndex, prune: true}, nil); err != nil {
			return nil, err
		}
	} else {
		c.phase("meaning").skip("unchanged")
	}
	if c.aborted() {
		return nil, ErrCancelled
	}
	ix.afterChange("")
	return ch, ix.writeSyncState(depthWrite(DepthRecordOf(c.settings, ix.P.IndexBase).With(ix.SkipDirs(), ix.SkipTypes())))
}

func (ix *Indexer) sweepInterval() float64 {
	if ix.App != nil && ix.App.Settings != nil {
		return float64(ix.App.Settings.Effective().SweepIntervalSec)
	}
	return ix.status.SweepIntervalSec
}

// SyncsByItself is whether the background sync runs: started here, on an
// interval above 0. What a job cut off by a stop left undone is taken up
// by it, or else by Sync now only.
func (ix *Indexer) SyncsByItself() bool {
	ix.mu.Lock()
	on := ix.sweepTimerOn
	ix.mu.Unlock()
	return on && ix.sweepInterval() > 0
}

// RequestSweep asks for a sync soon, as a change of depth does: after a
// short wait, and after the job running or waiting. Only where the
// background sync runs and is not paused.
func (ix *Indexer) RequestSweep(delay time.Duration) {
	if !ix.SyncsByItself() {
		return
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.sweepWanted = true
	if ix.kickTimer != nil {
		ix.kickTimer.Stop()
	}
	ix.kickTimer = time.AfterFunc(delay, ix.runWantedSweep)
}

func (ix *Indexer) runWantedSweep() {
	ix.mu.Lock()
	ix.kickTimer = nil
	if !ix.sweepWanted || ix.sweeping || ix.current != nil || len(ix.queue) > 0 {
		ix.mu.Unlock()
		return
	}
	ix.sweepWanted = false
	ix.mu.Unlock()
	ix.Sweep(context.Background(), ix.Log.Write)
}

// Sweep is sweep(): re-indexes the folders whose content is newer than the
// last sync, and applies a change of depth since. Skipped while another
// index job is running or waiting, and once the Studio's stop has begun,
// which ends one that runs (syncing).
func (ix *Indexer) Sweep(ctx context.Context, log func(string)) []string {
	out := []string{}
	ix.syncing(ctx, func(ctx context.Context) { out = ix.sweepOnce(ctx, log) })
	return out
}

// syncing runs fn, a sync or what comes with it, with ctx ended at the
// Studio's stop too (cutJobs), which waits for it (waitJobs); false, and fn
// does not run, once the stop has begun.
func (ix *Indexer) syncing(ctx context.Context, fn func(ctx context.Context)) bool {
	ix.mu.Lock()
	if ix.stopped {
		ix.mu.Unlock()
		return false
	}
	ix.syncs.Add(1)
	ix.mu.Unlock()
	defer ix.syncs.Done()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(ix.removals.context(), cancel)()
	fn(ctx)
	return true
}

func (ix *Indexer) sweepOnce(ctx context.Context, log func(string)) []string {
	ix.mu.Lock()
	if ix.sweeping || ix.access.moved || ix.unknown != "" || ix.current != nil || len(ix.queue) > 0 {
		ix.mu.Unlock()
		return []string{}
	}
	if err := ix.refusesIndexWork(); err != nil {
		ix.mu.Unlock()
		return []string{}
	}
	ix.mu.Unlock()
	if ix.unreadWaits() {
		return []string{}
	}
	ix.mu.Lock()
	if ix.sweeping || ix.access.moved || ix.unknown != "" || ix.current != nil || len(ix.queue) > 0 {
		ix.mu.Unlock()
		return []string{}
	}
	ix.sweeping = true
	// This sweep reads the settings now, so it covers a sync asked for
	// before it started; one asked for while it runs sets the flag again.
	ix.sweepWanted = false
	if ix.kickTimer != nil {
		ix.kickTimer.Stop()
		ix.kickTimer = nil
	}
	ix.mu.Unlock()
	t0 := time.Now()
	defer func() {
		ix.mu.Lock()
		ix.sweeping = false
		now := isoNow()
		ms := time.Since(t0).Milliseconds()
		ix.status.LastSweepAt, ix.status.LastSweepMs = &now, &ms
		again := ix.sweepWanted
		ix.mu.Unlock()
		if again {
			go ix.runWantedSweep()
		}
	}()
	if why := ix.treeBehind(); why != "" {
		ix.treePutBack(why)
		return []string{}
	}
	state := ix.loadSweepState()
	ctimes := LoadCtimes(ix.P.SweepState)
	ix.mu.Lock()
	ix.status.Scan = &sweepScan{Since: isoNow()}
	ix.mu.Unlock()
	defer func() {
		ix.mu.Lock()
		ix.status.Scan = nil
		ix.mu.Unlock()
	}()
	if ix.FollowsFiles() {
		ix.gufiInStep(ctx)
	}
	// Before the folders are scanned and anything is indexed again, so one
	// made narrower closes in the index first.
	stale := ix.mirrorAll(ctx, log)
	scan := ix.scanKbDirsUntil(ctx, func(done int) {
		ix.mu.Lock()
		if ix.status.Scan != nil {
			ix.status.Scan.Folders = done
		}
		ix.mu.Unlock()
	})
	if ctx.Err() != nil {
		return []string{}
	}
	// A main folder not there now, that was indexed before, is most likely
	// a drive not connected, or not mounted yet: nothing of the index is
	// taken for removed. One with nothing at all in it is kept as HoldOf
	// says. One never indexed (config.MainIndexedBefore) has nothing to keep, and
	// its first write makes it. One the Studio may not list is Denied, and
	// kept below.
	before := ix.IndexedBefore()
	if _, listed := scan.Latest[""]; !listed && !slices.Contains(scan.Denied, "") {
		if before {
			log("sweep: " + ix.P.KBRoot + " is not there now; the index is kept as it was")
		}
		ix.mu.Lock()
		ix.status.LastChanges = []string{}
		ix.mu.Unlock()
		return []string{}
	}
	hold := NoHold
	if before {
		hold = HoldOf(scan, ctimes, ix.P.GufiIndex)
	}
	empty := hold != NoHold
	ix.mu.Lock()
	was := ix.folderEmpty
	ix.folderEmpty, ix.folderOther = empty, hold == HoldOther
	if empty {
		ix.status.LastChanges = []string{}
	}
	ix.mu.Unlock()
	if empty {
		if !was {
			log("sweep: " + ix.P.KBRoot + " is empty now; the index is kept as it was until it has files again or is rebuilt")
		}
		return []string{}
	}
	// The same rule for a folder in it, such as a drive mounted inside the
	// main folder: that folder is kept as the last pass indexed it, and the
	// rest syncs as always.
	var held []HeldFolder
	if before {
		held = HeldFolders(scan, ctimes, ix.P.GufiIndex)
	}
	scan.Keep(held)
	ix.mu.Lock()
	wasHeld := ix.heldFolders
	ix.heldFolders = held
	ix.mu.Unlock()
	for _, h := range held {
		if !slices.ContainsFunc(wasHeld, func(w HeldFolder) bool { return w.Rel == h.Rel }) {
			log("sweep: " + filepath.Join(ix.P.KBRoot, h.Rel) + " is empty now; its part of the index is kept as it was until it has files again or the index is rebuilt")
		}
	}
	rootChanged := false
	var changed []string
	for _, rel := range scan.Order {
		k := rel
		if k == "" {
			k = "."
		}
		if state.m[k] < float64(scan.Latest[rel]) || ctimes.Moved(scan, rel) || stale[rel] {
			if rel == "" {
				rootChanged = true
			} else {
				changed = append(changed, rel)
			}
		}
	}
	var removed []string
	for _, rel := range state.keys {
		if rel == "" || rel == "." {
			continue
		}
		if _, ok := scan.Latest[rel]; !ok && !ix.underDenied(rel) && !underAny(rel, scan.Kept) {
			removed = append(removed, rel)
		}
	}
	sort.Strings(changed)
	synced := slices.Clone(changed)
	steps := MergeSyncSteps(SyncSteps(changed, func(rel string) bool { return exists(filepath.Join(ix.P.GufiIndex, rel, "db.db")) }), scan)
	changed = changed[:0]
	for _, st := range steps {
		changed = append(changed, st.Covers...)
	}
	depth := ix.pendingDepthChange(ix.Settings.Get("kb"))
	filesChanged := rootChanged || len(changed) > 0 || len(removed) > 0
	tidy := TextCleanNeeded(ix.P.GufiIndex)
	if !filesChanged && depth == nil && !tidy {
		ix.syncedWhole()
		if !ctimes.Recorded() {
			ct, ino := ctimes.encode(scan, nil)
			if err := ix.writeSyncState(syncWrite{ctime: ct, ino: ino}); err != nil {
				ix.Log.Write("index: the sync state could not be written: " + err.Error())
			}
		}
		ix.mu.Lock()
		ix.status.LastChanges = []string{}
		ix.mu.Unlock()
		return []string{}
	}
	var failures, indexed []string
	rootIndexed := false
	depthApplied := ""
	label := "Tidying the indexed text"
	if filesChanged {
		label = "Syncing changes"
	} else if depth != nil {
		label = "Applying the new index depth: " + depth.Label
		if depth.Lists {
			label = "Applying " + depth.Label
		}
	}
	rec, err := ix.enqueue("sweep", "", label, func(c *jobCtx) (err error) {
		for _, rel := range removed {
			rmTree(filepath.Join(ix.P.GufiIndex, rel))
		}
		// A file removed changes its folder, so the caches of the folders
		// changed and gone hold every entry of a file gone. The whole
		// caches are pruned hourly beside the folders, which never write
		// what a prune removes: entries whose file is gone, and temporary
		// files an hour old. The job ends once they are pruned.
		if rootChanged {
			ix.pruneCaches(c.ctx, "", false)
		}
		for _, rel := range append(synced, removed...) {
			ix.pruneCaches(c.ctx, rel, false)
		}
		pruned := make(chan error, 1)
		ix.mu.Lock()
		prev := ix.prunedAll
		all := time.Since(prev) >= pruneAllEvery
		if all {
			ix.prunedAll = time.Now()
		}
		ix.mu.Unlock()
		if !all {
			pruned <- nil
		} else {
			// A stopped job stops its prune, and the next sweep that syncs
			// a change prunes the whole caches again.
			go func() {
				pruned <- safeErr(func() error {
					if pruneStarted != nil {
						pruneStarted()
					}
					ix.pruneCaches(c.ctx, "", true)
					if c.aborted() {
						ix.mu.Lock()
						ix.prunedAll = prev
						ix.mu.Unlock()
					}
					return nil
				})
			}()
		}
		defer func() {
			if perr := <-pruned; err == nil {
				err = perr
			}
		}()
		var todo []string
		if rootChanged {
			todo = append(todo, "")
		}
		alone := map[string]bool{}
		covers := map[string][]string{}
		for _, st := range steps {
			todo = append(todo, st.Rel)
			alone[st.Rel] = st.Alone
			covers[st.Rel] = st.Covers
		}
		c.with(func(j *IndexJob) {
			if j.Progress != nil {
				j.Progress.Total = len(todo)
			}
		})
		for i, rel := range todo {
			if c.aborted() {
				return ErrCancelled
			}
			name := rel
			if name == "" {
				name = "files at the top"
			}
			c.with(func(j *IndexJob) {
				j.Phases = newPhases()
				j.Label = fmt.Sprintf("Syncing changes (%d of %d): %s", i+1, len(todo), name)
			})
			if rel == "" {
				log("sweep: re-indexing root files")
			} else {
				log("sweep: re-indexing " + rel)
			}
			var err error
			switch {
			case rel == "":
				if err = c.indexRootFiles(); err == nil {
					rootIndexed = true
				}
			case alone[rel]:
				if err = c.indexAlone(rel); err == nil {
					indexed = append(indexed, covers[rel]...)
				}
			default:
				if err = c.indexSubtree(rel); err == nil {
					indexed = append(indexed, covers[rel]...)
				}
			}
			if err != nil {
				if errors.Is(err, ErrCancelled) || c.aborted() {
					return err
				}
				who := rel
				if who == "" {
					who = "(root files)"
				}
				failures = append(failures, who+": "+err.Error())
				c.with(func(j *IndexJob) {
					if j.Progress != nil {
						j.Progress.Failed = append(j.Progress.Failed, who+": "+err.Error())
					}
				})
				if rel == "" {
					log("sweep: FAILED root files: " + err.Error())
				} else {
					log("sweep: FAILED " + rel + ": " + err.Error())
				}
			}
			c.with(func(j *IndexJob) {
				if j.Progress != nil {
					j.Progress.Done = i + 1
				}
			})
		}
		if rootIndexed || len(indexed) > 0 || len(removed) > 0 {
			failed := map[string]bool{}
			for _, rel := range changed {
				if !containsStr(indexed, rel) {
					failed[rel] = true
				}
			}
			keepOld := func(rel string) bool {
				if rel == "" {
					return rootChanged && !rootIndexed
				}
				return failed[rel]
			}
			next := sweepState{m: map[string]float64{}}
			for _, rel := range scan.Order {
				key := rel
				if key == "" {
					key = "."
				}
				if keepOld(rel) {
					if v, ok := state.m[key]; ok {
						next.set(key, v)
					}
				} else {
					next.set(key, float64(scan.Latest[rel]))
				}
			}
			// What is below a folder that cannot be listed now, or is kept,
			// is kept as it was recorded, so that one gone meanwhile is
			// removed once the folder is listed again.
			for _, rel := range state.keys {
				if _, ok := scan.Latest[rel]; !ok && (ix.underDenied(rel) || underAny(rel, scan.Kept)) {
					next.set(rel, state.m[rel])
				}
			}
			if err := ix.writeSyncState(sweepWrite(next, ctimes, scan, keepOld)); err != nil {
				return err
			}
		}
		ch, err := c.applyDepthChange()
		if err != nil {
			return err
		}
		if ch != nil {
			depthApplied = "index depth: " + string(c.settings.Depth)
			if ch.Lists {
				depthApplied = "what is left out"
			}
		}
		if tidy && TextCleanNeeded(ix.P.GufiIndex) {
			c.with(func(j *IndexJob) { j.Label = "Tidying the indexed text" })
			dbs, rows, err := CleanIndexedText(ix.P.GufiIndex, c.mirror != nil, c.aborted)
			if err != nil {
				return err
			}
			MarkTextClean(ix.P.GufiIndex)
			log(fmt.Sprintf("sweep: took the converter's provenance line out of %s files' text in %s folders", enUS(rows), enUS(dbs)))
		}
		if filesChanged {
			c.with(func(j *IndexJob) { j.Label = "Syncing changes" })
		}
		return nil
	}, "")
	if err != nil {
		ix.mu.Lock()
		e := err.Error()
		ix.status.LastError = &e
		ix.mu.Unlock()
		return []string{}
	}
	<-rec.done
	ix.mu.Lock()
	whole := rec.pub.State == "done" && len(failures) == 0
	ix.mu.Unlock()
	if whole {
		ix.syncedWhole()
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	lc := []string{}
	if rootIndexed {
		lc = append(lc, "(root files)")
	}
	lc = append(lc, indexed...)
	for _, r := range removed {
		lc = append(lc, r+" (removed)")
	}
	if depthApplied != "" && rec.pub.State == "done" {
		lc = append(lc, "("+depthApplied+")")
	}
	ix.status.LastChanges = lc
	switch {
	case len(failures) > 0:
		e := strings.Join(failures, "; ")
		ix.status.LastError = &e
	case rec.pub.State == "error":
		ix.status.LastError = rec.pub.Error
	default:
		ix.status.LastError = nil
	}
	if indexed == nil {
		indexed = []string{}
	}
	return indexed
}

// SyncStep is one folder a sync indexes again: Alone, its own files only;
// otherwise it and every folder in it. Covers are the changed folders it
// brings up to date (MergeSyncSteps); nil means Rel alone.
type SyncStep struct {
	Rel    string
	Alone  bool
	Covers []string
}

// What a sync's jobs cost, in thousandths of a one-folder job's fixed cost
// (its child processes, staging tree and swap, ~0.2 s): a job over a
// subtree pays it once, and each folder and file in it a little. A file is
// costed as a long PDF (~8 ms here), so a job takes in unchanged folders
// only where that clearly pays. Whole numbers, so Go and dirScan.ts agree.
const (
	syncJobCost    = 1000
	syncFolderCost = 50
	syncFileCost   = 40
)

// MergeSyncSteps makes one job of a subtree whose steps one by one cost
// more than a job over all of it, as when an untar or a checkout changed
// every folder in it; a lone change stays a step of its own. The costs are
// rough, so a merge must save more than a job. Either way the same folders
// end up indexed from the same files. Never at the top, nor over a folder
// the scan could not read or keeps (Scan.Kept), which a job over it would
// drop.
func MergeSyncSteps(steps []SyncStep, scan Scan) []SyncStep {
	out := make([]SyncStep, 0, len(steps))
	if len(steps) < 2 {
		for _, st := range steps {
			st.Covers = []string{st.Rel}
			out = append(out, st)
		}
		return out
	}
	n := len(scan.Order)
	at := make(map[string]int, n)
	parent := make([]int, n)
	for i, rel := range scan.Order {
		at[rel] = i
		parent[i] = -1
		if rel != "" {
			p := ""
			if j := strings.LastIndexByte(rel, '/'); j >= 0 {
				p = rel[:j]
			}
			if pi, ok := at[p]; ok {
				parent[i] = pi
			}
		}
	}
	stepAt := make(map[int]int, len(steps))
	for k, st := range steps {
		if i, ok := at[st.Rel]; ok {
			stepAt[i] = k
		}
	}
	keep := make([]bool, n)
	for _, d := range scan.Untouched() {
		for p := d; p != ""; {
			j := strings.LastIndexByte(p, '/')
			if j < 0 {
				p = ""
			} else {
				p = p[:j]
			}
			if i, ok := at[p]; ok {
				keep[i] = true
			}
		}
	}
	whole := make([]int64, n) // a job over the subtree, less its fixed cost
	split := make([]int64, n) // the cheapest jobs for the steps in it
	has := make([]bool, n)
	merge := make([]bool, n)
	for i := n - 1; i >= 0; i-- {
		own := syncFolderCost + syncFileCost*int64(scan.Files[scan.Order[i]])
		whole[i] += own
		if k, ok := stepAt[i]; ok {
			has[i] = true
			if steps[k].Alone {
				split[i] += syncJobCost + own
			} else {
				split[i] = syncJobCost + whole[i]
			}
		}
		if has[i] && scan.Order[i] != "" && !keep[i] && 2*syncJobCost+whole[i] < split[i] {
			merge[i], split[i] = true, syncJobCost+whole[i]
		}
		if p := parent[i]; p >= 0 {
			whole[p] += whole[i]
			split[p] += split[i]
			has[p] = has[p] || has[i]
		}
	}
	top := make([]int, n) // the outermost merged folder over each, or -1
	for i := range n {
		top[i] = -1
		if p := parent[i]; p >= 0 && top[p] >= 0 {
			top[i] = top[p]
		} else if merge[i] {
			top[i] = i
		}
	}
	job := map[int]int{}
	for _, st := range steps {
		i, ok := at[st.Rel]
		if !ok || top[i] < 0 {
			st.Covers = []string{st.Rel}
			out = append(out, st)
			continue
		}
		m, seen := job[top[i]]
		if !seen {
			m = len(out)
			job[top[i]] = m
			out = append(out, SyncStep{Rel: scan.Order[top[i]]})
		}
		out[m].Covers = append(out[m].Covers, st.Rel)
	}
	return out
}

// SyncSteps is what a sync indexes again, from the folders whose own files
// changed, sorted. A folder that has an index is indexed alone, since the
// folders in it keep theirs and are listed themselves when they changed; a
// folder with no index yet is indexed with everything in it.
func SyncSteps(changed []string, hasIndex func(rel string) bool) []SyncStep {
	var steps []SyncStep
	var whole []string
	for _, rel := range changed {
		if slices.ContainsFunc(whole, func(w string) bool { return strings.HasPrefix(rel, w+"/") }) {
			continue
		}
		alone := hasIndex(rel)
		if !alone {
			whole = append(whole, rel)
		}
		steps = append(steps, SyncStep{Rel: rel, Alone: alone})
	}
	return steps
}

// atStart is what Start does before the sync timer: a swap a stop cut off
// restored, what turning the permissions on or off left settled, the
// staging copies of the jobs it cut off set aside and removed in the
// background, the folder reconciled, the
// sync state and the depth record primed, links applied, and the launch's
// build started.
func (ix *Indexer) atStart(ctx context.Context) {
	log := ix.Log.Write
	ix.beginLooking()
	if back := recoverSwap(ix.P.GufiIndex, swapLeftovers(ix.P.GufiIndex)); back != "" {
		log(fmt.Sprintf("index: restored the index from %s, a swap that a stop cut off", filepath.Base(back)))
	}
	ix.writeRecord()
	ix.removeLeftover()
	ix.removeStaging()
	if err := ix.ReconcileFolder(nil); err != nil {
		log("index: " + err.Error())
		if ix.protected && ix.unknown == "" {
			// What the syncs have seen may be another folder's, or part of
			// it: a sync would seal it with this tree, and a file closed
			// meanwhile would not be read again.
			ix.notKnownNow("the main folders could not be reconciled as the Studio started (" + err.Error() + "), so the record of what the syncs have seen may not be this folder's")
		}
	}
	// Only a tree not known to be short is taken as it is: never one a
	// build left before its end (buildmark.go).
	prime, resume := ix.unknown == "", false
	earlier := false
	if ix.unknown == "" && ix.library == "" {
		prime, resume = ix.atStartMark()
		earlier = ix.readBuildMark().State == "" && exists(filepath.Join(ix.P.GufiIndex, "db.db"))
	}
	if prime && !exists(ix.P.SweepState) {
		// Never for a protected tree: its state is sealed with it, and one
		// not there is not of it (config.ResolveIndex).
		ix.saveSweepState(ix.sweepSnapshot())
	}
	if prime && !exists(ix.P.DepthState) {
		ix.pendingDepthChange(ix.Settings.Get("kb"))
	}
	// First, so it does not wait for a long sync.
	if err := ix.applyLinks(ctx); err != nil {
		log("index: links that lead outside the library: " + err.Error())
	}
	ix.rebuildAtStart()
	ix.indexOnLaunch()
	if resume {
		ix.resumeAtStart()
	}
	if earlier {
		ix.earlier.Add(1)
		go func() {
			defer ix.earlier.Done()
			ix.checkEarlierIndex(ctx)
		}()
	}
}

// Start is startSweepTimer, run where this process holds the index lock:
// a swap a stop cut off restored and the staging copies of the jobs it cut
// off removed, the folder reconciled, the sync state and the depth record
// primed, then the sync on its interval, with the history snapshot after
// each.
func (ix *Indexer) Start(ctx context.Context, afterSweep func(ctx context.Context, log func(string))) {
	ix.mu.Lock()
	ix.sweepTimerOn = true
	ix.mu.Unlock()
	log := ix.Log.Write
	ix.atStart(ctx)
	// A file of what is indexed that cannot be read is said at once
	// (Notices, the status), not first at the first sweep.
	ix.unreadWaits()
	go ix.syncing(ctx, ix.openAtStart)
	wait := func() time.Duration { return time.Duration(max(ix.sweepInterval(), 60) * float64(time.Second)) }
	ix.mu.Lock()
	ix.status.SweepIntervalSec = ix.sweepInterval()
	ix.mu.Unlock()
	t := time.NewTimer(wait())
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		sec := ix.sweepInterval()
		ix.mu.Lock()
		ix.status.SweepIntervalSec = sec
		ix.mu.Unlock()
		ix.syncing(ctx, func(ctx context.Context) {
			// Again, where a folder could not be written at the start.
			if err := ix.applyLinks(ctx); err != nil {
				log("index: links that lead outside the library: " + err.Error())
			}
			if sec > 0 && !ix.Running() {
				ix.Sweep(ctx, log)
				if afterSweep != nil && ctx.Err() == nil {
					afterSweep(ctx, log)
				}
			}
		})
		t.Reset(wait())
	}
}

// stagingName is a copy of the index a job builds before it swaps it in
// (indexSubtree, indexAlone, buildWholeFolder), named by the job's id, or
// one set aside (setAside: ".gone", or ".gone-N" where that was taken).
// One beside a tree outside the index folder begins with a dot
// (stagingAt); in the index folder none does.
var stagingName = regexp.MustCompile(`^\.?(?:inc-(?:alone-)?(\d+)-\d+|gufi\.staging-(\d+))(\.gone(?:-\d+)?)?$`)

// removeStaging sets aside, at once, the staging copies in the index
// folder that no job queued or running here owns, and removes them in the
// background (removeAside), so that a large one does not hold the start.
func (ix *Indexer) removeStaging() {
	var aside []string
	for _, dir := range ix.stagingDirs() {
		aside = append(aside, ix.setAsideIn(dir)...)
	}
	ix.removeAside(aside, "the staging copies of jobs a stop cut off")
}

func (ix *Indexer) setAsideIn(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var aside []string
	// Set aside under the lock: a job that takes an id after the check
	// builds in a copy of its own.
	ix.mu.Lock()
	defer ix.mu.Unlock()
	for _, e := range entries {
		m := stagingName.FindStringSubmatch(e.Name())
		if m == nil || !e.IsDir() || dir == ix.P.IndexDir && strings.HasPrefix(e.Name(), ".") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if m[3] != "" {
			aside = append(aside, p)
			continue
		}
		id, _ := strconv.Atoi(m[1] + m[2])
		if r := ix.recs[id]; r != nil && (r.pub.State == "queued" || r.pub.State == "running") {
			continue
		}
		if q, err := setAside(p); err == nil {
			aside = append(aside, q)
		}
	}
	return aside
}

// ---- the semantic map, by default ----

type mapState struct {
	mu      sync.Mutex
	running bool
	again   bool
	timer   *time.Timer
	dueAt   time.Time
}

// scheduleMap is semanticMap.ts's scheduleSemanticMapRebuild for the main
// folder, building in this process: calls close together make one build,
// the earliest time asked for wins, and a call while a build runs makes
// one more after it.
func (ix *Indexer) scheduleMap(delay time.Duration) {
	st := &ix.mapState
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.running {
		st.again = true
		return
	}
	due := time.Now().Add(delay)
	if st.timer != nil && !st.dueAt.After(due) {
		return
	}
	if st.timer != nil {
		st.timer.Stop()
	}
	st.dueAt = due
	st.timer = time.AfterFunc(delay, ix.rebuildMap)
}

func (ix *Indexer) rebuildMap() {
	st := &ix.mapState
	st.mu.Lock()
	st.timer = nil
	if st.running {
		st.again = true
		st.mu.Unlock()
		return
	}
	st.running = true
	st.mu.Unlock()
	defer func() {
		st.mu.Lock()
		st.running = false
		again := st.again
		st.again = false
		st.mu.Unlock()
		if again {
			ix.scheduleMap(time.Minute)
		}
	}()
	if _, _, m := DepthParts(ix.Settings.Get("kb").Depth); m == "off" {
		return
	}
	// The defaults of semantic_map.py and cmd/semantic-map.
	var s semanticmap.Summary
	err := safeErr(func() (err error) {
		s, err = semanticmap.Build(semanticmap.IndexSource(ix.P.GufiIndex), ix.P.SemanticMapDir, semanticmap.Options{Sample: 3000, Fit: 20000})
		return err
	})
	if err != nil {
		ix.logInfo("semantic map (kb) failed: " + err.Error())
		return
	}
	b, _ := json.Marshal(s)
	ix.logInfo("semantic map (kb): " + string(b))
}

// ---- LibreOffice ----

var (
	sofficeMu    sync.Mutex
	sofficeKnown *string
)

// findSoffice is extractors.ts's sofficeFound: SOFFICE_BIN, the PATH, then
// the app on macOS. Looked up once, until ForgetExtractors.
func findSoffice() string {
	sofficeMu.Lock()
	defer sofficeMu.Unlock()
	if sofficeKnown != nil {
		return *sofficeKnown
	}
	s := lookSoffice()
	sofficeKnown = &s
	return s
}

func lookSoffice() string {
	if v := os.Getenv("SOFFICE_BIN"); v != "" {
		return v
	}
	if p, err := exec.LookPath("soffice"); err == nil {
		return p
	}
	return kb.InstalledSoffice(runtime.GOOS, os.Getenv)
}

// logInfo is the server's own log (Node's console), not the index log.
func (ix *Indexer) logInfo(msg string) {
	if ix.App != nil && ix.App.Log != nil {
		ix.App.Log.Info(msg)
	}
}

// indexOnLaunch starts a full index when the launch left LaunchMark: the
// deployment workflow does where every request must be signed in, so it
// cannot ask over HTTP. The file is taken once, so a restart, as after an
// update, does not index again.
func (ix *Indexer) indexOnLaunch() {
	if !exists(ix.P.LaunchMark) {
		return
	}
	if err := os.Remove(ix.P.LaunchMark); err != nil {
		ix.Log.Write("index: could not take " + filepath.Base(ix.P.LaunchMark) + ", so the launch's index did not start: " + err.Error())
		return
	}
	if _, err := ix.StartBuild(); err != nil {
		ix.Log.Write("index: the full index the launch asked for did not start: " + err.Error())
		return
	}
	ix.Log.Write("index: started the full index the launch asked for")
}
