package index

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
)

// The build record, index-build.json in INDEX_BASE, is what the start
// knows of the main library's last whole build:
//
//   - building: begun and not ended. A stop or a kill cut it off, and the
//     start begins it again, unless the server ended under it
//     cutsBeforeStuck times in a row without its getting further (stuck);
//     the Studio's own stop (an update, a quit) is not counted.
//   - stopped: a person's Cancel, or a failure, ended it. The next sync
//     finishes the tree, as the sync state says nothing is synced.
//   - stuck: not begun again by itself; the page says the index is
//     incomplete until a build is done.
//   - whole: the last build was done, or the sync after a stopped one
//     ended whole.
//
// With no record (an index from an earlier version) the start takes the
// tree as whole, unless one of the two sure signs says otherwise
// (checkEarlierIndex).
const (
	markBuilding = "building"
	markStopped  = "stopped"
	markStuck    = "stuck"
	markWhole    = "whole"
)

// cutsBeforeStuck is how many cut-offs in a row with nothing further done
// stop the start from beginning the build again by itself.
const cutsBeforeStuck = 3

// buildMark is the record. Reached is where the build got to as phase and
// count, (phase order, done); Best the furthest an earlier run reached.
type buildMark struct {
	State string `json:"state"`
	// First: a first build, built in place.
	First bool `json:"first,omitempty"`
	Cuts  int  `json:"cuts,omitempty"`
	// InOrder: the Studio's own stop cut it off (an update, a quit), not
	// the end of the server, so the cut does not count.
	InOrder bool   `json:"inOrder,omitempty"`
	Best    [2]int `json:"best"`
	Reached [2]int `json:"reached"`
}

var nowhere = [2]int{-1, -1}

func further(a, b [2]int) bool { return a[0] > b[0] || a[0] == b[0] && a[1] > b[1] }

// phaseOrder is a whole build's phases in order.
func phaseOrder(id string) int {
	switch id {
	case "names":
		return 0
	case "documents":
		return 1
	case "text":
		return 2
	case "meaning":
		return 3
	}
	return -1
}

func (ix *Indexer) buildMarkFile() string { return filepath.Join(ix.P.IndexBase, "index-build.json") }

// readBuildMark is the record; State "" where there is none or it cannot
// be read.
func (ix *Indexer) readBuildMark() buildMark {
	m := buildMark{Best: nowhere, Reached: nowhere}
	b, err := os.ReadFile(ix.buildMarkFile())
	if err != nil {
		return m
	}
	if json.Unmarshal(b, &m) != nil {
		return buildMark{Best: nowhere, Reached: nowhere}
	}
	return m
}

func (ix *Indexer) writeBuildMark(m buildMark) error {
	b, _ := json.Marshal(m)
	f := ix.buildMarkFile()
	if err := os.MkdirAll(filepath.Dir(f), posixaccess.OwnDir(0o755)); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", f, os.Getpid())
	if err := os.WriteFile(tmp, b, posixaccess.OwnFile(0o644)); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, f); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// setBuildMark writes the record in state, keeping the rest; a record that
// cannot be written is logged.
func (ix *Indexer) setBuildMark(state string) bool {
	m := ix.readBuildMark()
	m.State = state
	if state == markWhole {
		m = buildMark{State: markWhole, Best: nowhere, Reached: nowhere}
	}
	if err := ix.writeBuildMark(m); err != nil {
		ix.Log.Write("index: the build record could not be written: " + err.Error())
		return false
	}
	return true
}

// buildRun is a whole build's hold on the record, from its begin: where it
// got to is written as each phase starts, and as it moves on, at most every
// markEvery.
type buildRun struct {
	ix      *Indexer
	mu      sync.Mutex
	m       buildMark
	written time.Time
	// ended: the build has ended, and the record is no longer its to
	// write.
	ended bool
}

const markEvery = 2 * time.Second

// beginBuildMark writes the record as a whole build of the main library
// begins (first: in place, the library's first): building, with the count
// of a build the start began again kept.
// Nil where it cannot be written: the build runs as before.
func (ix *Indexer) beginBuildMark(first bool) *buildRun {
	was := ix.readBuildMark()
	m := buildMark{State: markBuilding, First: first, Best: nowhere, Reached: nowhere}
	if was.State == markBuilding {
		// The start began it again (resumeAtStart): its count goes on, and
		// it is the build it was.
		m.Cuts, m.Best, m.First = was.Cuts, was.Best, was.First || first
	}
	if err := ix.writeBuildMark(m); err != nil {
		ix.Log.Write("index: the build record could not be written, so a stop during this build is not finished at the next start: " + err.Error())
		return nil
	}
	r := &buildRun{ix: ix, m: m, written: time.Now()}
	ix.mu.Lock()
	ix.building = r
	stopping := ix.stopped
	ix.mu.Unlock()
	if stopping {
		r.cutInOrder()
	}
	return r
}

// cutInOrder writes in the record that the Studio's own stop cut the build
// off, as the stop begins (cutJobs).
func (r *buildRun) cutInOrder() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended || r.m.InOrder {
		return
	}
	r.m.InOrder = true
	r.written = time.Now()
	r.ix.writeBuildMark(r.m)
}

// done ends the run's hold on the record: what is written after is the
// build's end alone.
func (r *buildRun) done() {
	if r == nil {
		return
	}
	r.ix.mu.Lock()
	if r.ix.building == r {
		r.ix.building = nil
	}
	r.ix.mu.Unlock()
	r.mu.Lock()
	r.ended = true
	r.mu.Unlock()
}

// whole is the build's end, done: the record says whole.
func (r *buildRun) whole() {
	r.done()
	r.ix.setBuildMark(markWhole)
}

// reach notes that the build got to (phase, done).
func (r *buildRun) reach(phase, done int) {
	if r == nil {
		return
	}
	at := [2]int{phase, done}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended || !further(at, r.m.Reached) {
		return
	}
	r.m.Reached = at
	if done > 0 && time.Since(r.written) < markEvery {
		return
	}
	r.written = time.Now()
	r.ix.writeBuildMark(r.m)
}

// end is the build's end with err: whole where it was done (written by
// buildAt with the sync state), stopped where a person's Cancel or a
// failure ended it, and as it is (building) where the Studio's stop cut it
// off.
func (r *buildRun) end(err error) {
	if r == nil || err == nil {
		return
	}
	r.ix.mu.Lock()
	stopping := r.ix.stopped
	r.ix.mu.Unlock()
	if stopping {
		// Written at the cut already, unless the build began after it.
		r.cutInOrder()
		r.done()
		return
	}
	r.done()
	r.ix.setBuildMark(markStopped)
}

// atStartMark is the start's look at the record: whether the start may
// write the sync state and the depth record from the tree as it is, and
// whether it begins the build again.
func (ix *Indexer) atStartMark() (prime, resume bool) {
	m := ix.readBuildMark()
	switch m.State {
	case markBuilding:
		switch {
		case further(m.Reached, m.Best):
			m.Cuts = 1
			m.Best = m.Reached
		case !m.InOrder:
			m.Cuts++
		}
		m.Reached, m.InOrder = nowhere, false
		if m.Cuts >= cutsBeforeStuck {
			m.State = markStuck
		}
		if err := ix.writeBuildMark(m); err != nil {
			// Not begun again where the count cannot go on.
			ix.Log.Write("index: the build a stop cut off is not begun again, as its record could not be written: " + err.Error())
			return false, false
		}
		if m.State == markStuck {
			// The syncs take the tree as it is, so they do not run the
			// build again either; the page says it is incomplete.
			ix.Log.Write(fmt.Sprintf("index: the build was cut off %d times in a row without getting further, so it is not begun again by itself; Update index begins it", m.Cuts))
			return true, false
		}
		return false, true
	case markStopped:
		return false, false
	}
	return true, false
}

// resumeAtStart begins again the build a stop cut off.
func (ix *Indexer) resumeAtStart() {
	if _, err := ix.StartBuild(); err != nil {
		ix.Log.Write("index: the build a stop cut off did not begin again: " + err.Error())
		return
	}
	ix.Log.Write("index: the last build did not end; finishing it, with what was read and embedded before taken from the caches")
}

// syncedWhole is a sync's end with nothing failed: the tree a person's
// Cancel or a failure left is whole now.
func (ix *Indexer) syncedWhole() {
	if ix.library != "" || ix.readBuildMark().State != markStopped {
		return
	}
	ix.setBuildMark(markWhole)
}

// clearSyncStateForBuild removes the sync state where a build in place
// begins: it names no tree, and one left would be taken for this tree's.
func (ix *Indexer) clearSyncStateForBuild() error {
	for _, f := range []string{ix.P.SweepState, CtimePath(ix.P.SweepState), InoPath(ix.P.SweepState)} {
		if err := os.Remove(f); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// incomplete is Status's "incomplete": the build stuck, or the last build's
// run not done (raw, lb) and no whole sync after it.
func (ix *Indexer) incomplete(raw json.RawMessage, lb runHead) bool {
	m := ix.readBuildMark().State
	if m == markStuck {
		return true
	}
	return string(raw) != "null" && lb.Kind == "build" && lb.State != "done" && m != markWhole
}

// treeTables is a tree's count of folders: with entries; with a words
// table of any kind or text in its external databases; with text (words
// as fts5 keeps it, or text in its external databases); and with vectors
// (gvec, or vectors in its external databases). Since v1.219 a folder with
// no text keeps words as an empty plain table (WordsStub), so a library
// of pictures or empty files has words and no text.
type treeTables struct{ entries, words, text, vectors int64 }

// lookFor is how long the look at an earlier version's tree may run.
var lookFor = 10 * time.Minute

// countTreeTables counts in one walk of the tree, in the GUFI queue. Where
// GUFI reads external databases, the text and vectors of a folder's
// shards count as its own, in GUFI's format (ext_bm25, ext_vectors) or the
// Studio's older one (ext_bm25_by_file); a GUFI before --external-copy
// counts the Studio's own tables alone.
func (ix *Indexer) countTreeTables(ctx context.Context) (treeTables, error) {
	threads := min(max(CPUCount(), 1), 16)
	has := func(name, sql string) string {
		return "(SELECT count(*) FROM tree.sqlite_master WHERE name = '" + name + "'" + sql + ")"
	}
	entries := "(SELECT count(*) FROM (SELECT 1 FROM entries LIMIT 1))"
	fts := " AND sql LIKE 'CREATE VIRTUAL TABLE%'"
	const cols = "(e INT64, w INT64, x INT64, v INT64)"
	const sums = "sum(e), sum(w), sum(x), sum(v)"
	run := func(args []string) (treeTables, error) {
		res, err := ix.App.Gufi.Run(ctx, gufi.Command{Tool: gufi.ToolQuery, Timeout: lookFor,
			Args: append([]string{"-n", strconv.Itoa(threads), "-d", gufi.Delim, "-a", "1"}, append(args,
				"-J", "INSERT INTO agg SELECT "+sums+" FROM t;",
				"-G", "SELECT "+sums+" FROM agg;", ix.P.GufiIndex)...)})
		if err != nil {
			return treeTables{}, err
		}
		rows := gufi.ParseRows(string(res.Stdout), 4)
		if len(rows) == 0 {
			return treeTables{}, errors.New("gufi_query gave no count")
		}
		var n [4]int64
		for i := range n {
			if n[i], err = strconv.ParseInt(strings.TrimSpace(rows[0][i]), 10, 64); err != nil {
				return treeTables{}, fmt.Errorf("gufi_query's count: %w", err)
			}
		}
		return treeTables{n[0], n[1], n[2], n[3]}, nil
	}
	if p := gufi.ExternalPattern(); p != nil {
		ext := func(names string) string {
			return "(SELECT count(*) FROM extdb.sqlite_master WHERE name IN (" + names + "))"
		}
		extText := "(SELECT count(*) FROM x WHERE b > 0)"
		n, err := run([]string{
			"-I", "CREATE TABLE x (b INT64, v INT64); CREATE TABLE t " + cols + ";",
			"-K", "CREATE TABLE agg " + cols + ";",
			"--external-copy", *p, "INSERT INTO x SELECT " + ext("'ext_bm25', 'ext_bm25_by_file'") + ", " + ext("'ext_vectors'") + ";",
			"-E", "INSERT INTO t SELECT " + entries + ", " + has("words", "") + " + " + extText + " > 0, " +
				has("words", fts) + " + " + extText + " > 0, " +
				has("gvec", "") + " + (SELECT count(*) FROM x WHERE v > 0) > 0; DELETE FROM x;"})
		if err == nil || ctx.Err() != nil || errors.Is(err, gufi.ErrTimeout) {
			return n, err
		}
	}
	return run([]string{
		"-I", "CREATE TABLE t " + cols + ";", "-K", "CREATE TABLE agg " + cols + ";",
		"-E", "INSERT INTO t SELECT " + entries + ", " + has("words", "") + ", " + has("words", fts) + ", " + has("gvec", "") + ";"})
}

// convertedRecord is the main library's extdb.json (extdb.RecordFile),
// written as a conversion to GUFI's format begins: the library was
// converted, or a conversion began and stopped partway. Either runs after
// an index job, so the first build had ended by then.
func (ix *Indexer) convertedRecord() string {
	return filepath.Join(ix.P.IndexDir, "extdb", "extdb.json")
}

// checkEarlierIndex looks once at a tree no build record speaks for, an
// earlier version's, for the two sure signs that its first build was cut
// off: no folder with words where its depth reads text, or text and no
// folder with vectors where its depth embeds and this Studio can. Either
// begins a build, which finishes it from the caches. The record says
// whole before the look, so it is done once, whatever ends it. A library
// converted to GUFI's format is not looked at. A cut in the middle of the
// words or the vectors cannot be told surely, and is left.
func (ix *Indexer) checkEarlierIndex(ctx context.Context) {
	if ix.App == nil || ix.App.Gufi == nil || !config.HasTool(ix.P.GufiBin, "gufi_query") {
		return
	}
	rec := ReadDepthRecord(ix.P.DepthState)
	if rec == nil {
		return
	}
	// Where the record cannot be written, nothing is looked at: the look
	// would run at every start.
	if !ix.setBuildMark(markWhole) || exists(ix.convertedRecord()) {
		return
	}
	documents, _, meaning := DepthParts(rec.Depth)
	n, err := ix.countTreeTables(ctx)
	if err != nil {
		if ctx.Err() == nil {
			ix.Log.Write("index: could not look at whether the index's first build ended, and does not look again: " + err.Error())
		}
		return
	}
	why := ""
	switch {
	case documents && n.entries > 0 && n.words == 0:
		why = "names, and no words"
	case meaning != "off" && n.text > 0 && n.vectors == 0 && ix.meaningWhy(ix.Settings.Get("kb")) == "":
		why = "words, and no vectors"
	}
	if why == "" {
		return
	}
	if _, err := ix.StartBuild(); err != nil {
		ix.Log.Write("index: the build that finishes the index did not begin: " + err.Error())
		return
	}
	ix.Log.Write("index: the index has " + why + ", as a first build cut off leaves it; finishing it once, with what was read and embedded before taken from the caches")
}

// StartedForTests runs what a start does before its first sync, and waits
// for its look at an earlier version's tree.
func (ix *Indexer) StartedForTests(ctx context.Context) {
	ix.atStart(ctx)
	ix.earlier.Wait()
}
