// Package index is the main folder's index in Go: indexing.ts, jobs.ts,
// indexRoutes.ts and the modules around them. It owns the index job queue
// (one job at a time), the background sync, the record of runs and the
// status every view reads, and it builds an index in four phases:
//
//	names      gufi_dir2index: names, sizes and dates of every file and folder
//	documents  the extraction pass (`studio-server extract`, a child process)
//	text       the words tables, written here (enrich.py's write step)
//	meaning    the embedder (`studio-server embed`, a child process)
//
// The files it keeps under INDEX_BASE and INDEX_DIR are Node's, in Node's
// formats, so either server reads what the other wrote.
//
// The API other tracks use (the files track for uploads, moves, copies,
// renames and deletes; the libraries track for builds):
//
//	ix := index.Of(a)                         the process's indexer (Register makes it)
//	ix.Enqueue(rel) *IndexJob                 startIndexJob(rel): the folder covering rel, at once
//	ix.ReindexForFile(ctx, rel) error         the subtree (or the root db) covering a file, waited on
//	ix.ReindexForDir(ctx, rel) error          the same for a folder
//	ix.IndexDir(ctx, rel) (ms, error)         incrementalIndexDir
//	ix.StartBuild() IndexJob                  the whole folder
//	ix.Running() bool                         a job is queued or running
//	ix.RequestSweep(delay)                    a sync soon
//	ix.Job(id) (IndexJob, bool)               getIndexJob
//	ix.Settings                               indexSettings.ts: Get, Built, Save, Threads, ForgetLibrary
//	ix.OnChange(func(rel string))             after the index changed (afterChange)
//	ix.Hooks                                  what other tracks provide (requireWritable, the map rebuild)
//	ix.Names / Documents / Text / Meaning     the phases, for a library build over its own paths
package index

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
	"github.com/parallelworks/activate-studio/server-go/internal/memlimit"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
	"github.com/parallelworks/activate-studio/server-go/internal/skipfile"
)

// Paths are the files and folders the index lives in (config.ts).
type Paths struct {
	KBRoot, IndexBase, IndexDir, GufiIndex, GufiBin, ProjectRoot string
	ExtractCache, EmbedCache, SemanticMapDir                     string
	SkipFile, SweepState, DepthState, EmbedModel, RunsFile       string
	// SkipTypesFile names the file types left out of documents, text
	// and meaning (skipfile.Types), beside SkipFile.
	SkipTypesFile string
	// LaunchMark asks for a full index as the server starts.
	LaunchMark                   string
	RootMark, OldRootMark, Stash string
	LogDir                       string
}

// PathsOf are the paths for a configuration.
func PathsOf(c config.Config) Paths {
	p := Paths{KBRoot: c.KBRoot, IndexBase: c.IndexBase, IndexDir: c.IndexDir, GufiIndex: c.GufiIndex, GufiBin: c.GufiBin, ProjectRoot: c.ProjectRoot}
	p.ExtractCache = filepath.Join(c.IndexDir, "extract")
	p.EmbedCache = filepath.Join(c.IndexDir, "embed-cache.db")
	p.SemanticMapDir = filepath.Join(c.IndexDir, "semantic-map")
	p.SkipFile = filepath.Join(c.IndexBase, skipfile.DirsFile)
	p.SkipTypesFile = filepath.Join(c.IndexBase, skipfile.TypesFile)
	p.SweepState = filepath.Join(c.IndexBase, "sweep-state.json")
	p.LaunchMark = filepath.Join(c.IndexBase, "index-on-launch")
	p.DepthState = filepath.Join(c.IndexBase, "index-depth.json")
	p.EmbedModel = filepath.Join(c.IndexBase, "models", "minilm384.gguf")
	p.RunsFile = filepath.Join(c.IndexBase, "index-runs.json")
	p.RootMark = filepath.Join(c.IndexDir, config.RootMarkName)
	p.OldRootMark = filepath.Join(c.IndexBase, config.RootMarkName)
	p.Stash = filepath.Join(c.IndexDir, "folders")
	p.LogDir = app.LogDir(c.IndexBase)
	return p
}

// Hooks are what other modules provide; each has a default that serves
// until its owner sets it.
type Hooks struct {
	// RequireWritable refuses an index action on a library that is not
	// the main folder's, or not writable (libraries.ts: getLibrary and
	// requireWritable). The default allows the main folder only.
	RequireWritable func(r *http.Request, library string) error
	// RequireAddable is RequireWritable for indexing what was just added:
	// it also lets through a person who may only add to the library (the
	// main library where Settings lets everyone who signs in add to it),
	// whose upload indexes the files it adds. Nil, RequireWritable is
	// asked.
	RequireAddable func(r *http.Request, library string) error
	// ScheduleMapRebuild asks for the semantic map to be rebuilt after
	// delay (semanticMap.ts). The default builds the main folder's map in
	// this process.
	ScheduleMapRebuild func(delay time.Duration)
	// RequestAllLibrarySyncs is libraryBuild.ts's: the libraries built
	// here follow the main folder's speed of search by meaning.
	RequestAllLibrarySyncs func()
	// OtherFormat reports whether the main library's text is kept in GUFI's
	// common format, whose databases carry no permissions of their own yet.
	OtherFormat func() bool
	// SofficeFound is LibreOffice's soffice, or "" (extractors.ts).
	SofficeFound func() string
	// InvalidateContext drops the assistant's cached view of the folder
	// (chat/context.ts), when a first build's text is in.
	InvalidateContext func()
	// JobAllowed is whether a request may see the job over dir: a job of a
	// person's own library is theirs alone. Nil allows every job.
	JobAllowed func(r *http.Request, dir string) bool
	// PressHere says whether the person in r may press Read the remaining
	// pages for the main library's files (kb.PressHere): the card's
	// lines then say how.
	PressHere func(r *http.Request) bool
}

// Indexer is the main folder's index jobs and sync.
type Indexer struct {
	App *app.App
	// choice is the main library's config.IndexAccess, read once: this
	// package alone saves it (saveAccess).
	choice   atomic.Pointer[config.IndexAccess]
	P        Paths
	Settings *SettingsStore
	Log      *Log
	Hooks    Hooks
	History  *History
	// library is the id of the library a LibraryWork's indexer builds,
	// "" for the main folder's: its log lines carry it (LibraryTag).
	library string

	// pages looks over the main library's extraction cache for the long
	// scanned documents read in part, from pagesCtx (under mu, set by
	// Start), and keeps what it found in pagesNotRead (lookPages).
	pages        PagesLook
	pagesCtx     context.Context
	pagesNotRead atomic.Pointer[pagesread.Count]

	mu sync.Mutex
	// stopped, under mu: the Studio is stopping (cutJobs), from cutAt; no
	// job is queued any more.
	stopped bool
	cutAt   time.Time
	// building, under mu: the whole build of the main library under way,
	// whose record the stop marks as its own cut (cutJobs).
	building *buildRun
	// removals removes set aside staging copies in the background.
	removals removals
	// syncs are the syncs running, and what comes with them (syncing).
	syncs sync.WaitGroup
	seq   int
	// jobsBefore is the id before this start's first job (jobIDStart):
	// ids from jobsBefore+1 to seq are this start's.
	jobsBefore   int
	recs         map[int]*jobRec
	order        []int
	queue        []*jobRec
	current      *jobRec
	lastFinished *IndexJob
	status       sweepStatus

	sweeping     bool
	sweepWanted  bool
	sweepTimerOn bool
	kickTimer    *time.Timer
	kbDenied     []string
	// deniedKnown: kbDenied is from a pass of this start (deniedNow), and
	// deniedMore how many folders there were that it has not.
	deniedKnown bool
	deniedMore  int
	// folderEmpty: the last sync found nothing at all in the main folder
	// while its index holds files, and kept the index as it was (HoldOf);
	// folderOther, that the folder was another than the one indexed, so
	// nothing is written in it.
	folderEmpty, folderOther bool
	// heldFolders are the folders below the main folder the last sync kept
	// as the last pass indexed them (HeldFolders).
	heldFolders []HeldFolder
	// prunedAll is when a sync last pruned the whole caches.
	prunedAll time.Time

	changeMu sync.Mutex
	onChange []func(rel string)
	// changes counts the changes to the index (afterChange), shown in the
	// status: a page that sees it grow reads the index again, whether the
	// change came from a job, a transfer, an upload or a sweep.
	changes int64

	reconcileMu sync.Mutex
	mapState    mapState

	// access is the administrator's choice about the index's permissions,
	// moved true once the index was built somewhere this process does not
	// read it from: nothing more is indexed until the next start.
	access accessState
	// people is the GUFI people run while it is on (PeopleGufi), and
	// gufiMu keeps one write of its copy at a time.
	people atomic.Pointer[gufiState]
	gufiMu sync.Mutex
	// looking: a start without what is noted of the tree's databases,
	// until a pass has looked in every one (rollup.go).
	looking, lookAll bool
	// rolls finds the databases of the tree in use that GUFI's rollup
	// wrote in (rollup.go).
	rolls rollGuard
	// treeMu keeps a pass over the index in use (mirrorAll) and a job putting
	// folders in it (jobCtx.placing) from overlapping: each reads a source
	// folder's access and gives it to what is in the index by then.
	treeMu turn
	// reliedMu is over the file of the groups the index rests on
	// (keepRelied).
	reliedMu sync.Mutex
	// accessStep, for tests, is called at each step of turning the
	// index's permissions on or off (startAccess); an error fails it there.
	accessStep func(step string) error
	// earlier is the start's look at an earlier version's tree
	// (checkEarlierIndex), while it runs.
	earlier sync.WaitGroup
	// phaseStep, for tests, is called as a phase of a job starts.
	phaseStep func(c *jobCtx, phase string)
	// changingAccess, under mu: a change of the setting is under way, from
	// its claim (claimAccessChange) to its job's end, or to its refusal.
	// One at a time: a second, sent with the first, is refused outright.
	changingAccess bool
	// changingTo, under mu, while a change that builds the index runs
	// (startAccessAs): "on" or "off", what was chosen, for the card.
	changingTo string
	// inUseDue, under mu: the read once the tree is in use, waiting for
	// its administrator's own key (readInUse); inUseHooked, that the
	// index listens for keys (Providers.OnOwnKey).
	inUseDue    *dueRead
	inUseHooked bool
	// protected: the index in use is the main library's, built with its
	// folders' permissions; unknown, why that cannot be told. Both are fixed
	// as the server starts (config.Load), as is the tree in use.
	protected bool
	unknown   string
	// unreadSaid is the wait for a file of what is indexed that cannot be
	// read last logged, unreadShown the one last shown (unreadWaits).
	unreadSaid, unreadShown string
	// inUse is config.ResolveIndex's answer for the main library, which
	// all of the above follow; the zero value for another library.
	inUse config.IndexInUse
	// passing, for tests, is called as a pass over the index begins.
	passing func()
	// recording, for tests, is called as a job's run is written, before
	// it is put in place (recordRun).
	recording func()
	// published, under mu, counts the jobs ended and runs recorded: Status
	// reads the record again where it changed while the record was read.
	published int64
	// gufiDone, for tests, is called once GUFI has read what a job indexes.
	gufiDone func()

	// deniedTo, when set, takes the folders gufi_dir2index could not read
	// or index in place of the main folder's record (a library's work).
	deniedTo func(paths []string)

	// holdFile, when set, holds each job at the start of its text phase
	// while the file exists (STUDIO_INDEX_HOLD_FILE): for tests that stop
	// a running job, which Node's held through a slow Python.
	holdFile string
}

// sweepScan is the sync's walk of the folder, while it runs: how many
// folders it has read. Its count is what shows the walk is moving; the
// total is not known until it ends.
type sweepScan struct {
	Folders int    `json:"folders"`
	Since   string `json:"since"`
}

type sweepStatus struct {
	Scan             *sweepScan `json:"scan"`
	LastSweepAt      *string    `json:"lastSweepAt"`
	LastSweepMs      *int64     `json:"lastSweepMs"`
	LastChanges      []string   `json:"lastChanges"`
	LastError        *string    `json:"lastError"`
	SweepIntervalSec float64    `json:"sweepIntervalSec"`
}

var (
	instMu sync.Mutex
	inst   = map[*app.App]*Indexer{}
)

// Of is the indexer of a, made on first use.
func Of(a *app.App) *Indexer {
	instMu.Lock()
	defer instMu.Unlock()
	if ix := inst[a]; ix != nil {
		return ix
	}
	ix := New(a, PathsOf(a.Cfg))
	inst[a] = ix
	return ix
}

// New is an indexer over p.
func New(a *app.App, p Paths) *Indexer {
	ix := &Indexer{App: a, P: p, Settings: NewSettingsStore(p.IndexBase), Log: NewLog(p.LogDir), recs: map[int]*jobRec{}}
	ix.seq = jobIDStart()
	ix.jobsBefore = ix.seq
	if a != nil && p.GufiIndex == a.Cfg.GufiIndex {
		// The main library's: what config.Load found its tree to be.
		// What config.ResolveIndex found, alone; the choice read once.
		ix.inUse = a.Cfg.IndexInUse
		choice := ix.inUse.Choice
		ix.choice.Store(&choice)
		// On, or not known: the Studio's own files beside the tree are its
		// account's alone, before anything is written. Off, as without the
		// setting.
		ix.closeOwn(ix.inUse.State != config.IndexOff)
		state := app.FoldersOff
		switch ix.inUse.State {
		case config.IndexNotKnown:
			state, ix.unknown = app.FoldersNotKnown, ix.inUse.Why
			if ix.inUse.Rebuild {
				// Built whole with the permissions at the start, and on
				// once it is (rebuildAtStart).
				ix.protected = true
				ix.Log.Write("index: " + ix.unknown + "; until then only administrators can open the library")
			} else {
				ix.Log.Write("index: whether the main library's index follows its folders' permissions is not known, so it is not built or synced until an administrator turns that off: " + ix.unknown)
			}
		case config.IndexOn:
			// Only administrators open the library until it is known whether
			// this process does the index work (holds the index lock): if it
			// does, until its start's pass has looked in each database
			// changed while the Studio was stopped (beginLooking, at Start);
			// if another does, at once (othersIndex). Nothing is closed or
			// looked in before then.
			ix.protected = true
			state = app.FoldersNotKnown
			a.SetFolderChecking(true)
			// Since when, where a start before this one put it in use
			// (removeLeftover sets it at the first).
			a.SetFolderInUse(ix.inUse.Choice.InUse)
		}
		if why := ix.inUse.RecordWhy; why != "" && !ix.inUse.Chosen && a.Log != nil {
			// Also where the index log, in INDEX_BASE, cannot be written.
			a.Log.Warn("index: " + why)
		}
		a.SetFolderState(state)
	}
	ix.status.LastChanges = []string{}
	ix.status.SweepIntervalSec = 300
	if v := os.Getenv("SWEEP_INTERVAL_SEC"); v != "" {
		var f float64
		if _, err := fmt.Sscan(v, &f); err == nil {
			ix.status.SweepIntervalSec = f
		}
	}
	ix.holdFile = os.Getenv("STUDIO_INDEX_HOLD_FILE")
	ix.Hooks = Hooks{
		RequireWritable: func(_ *http.Request, library string) error {
			if library == "" || library == "kb" {
				return nil
			}
			return &httpError{404, "no such library"}
		},
		RequestAllLibrarySyncs: func() {},
		SofficeFound:           findSoffice,
		InvalidateContext:      func() {},
		OtherFormat:            func() bool { return false },
	}
	ix.Hooks.ScheduleMapRebuild = ix.scheduleMap
	return ix
}

type httpError struct {
	status int
	msg    string
}

func (e *httpError) Error() string   { return e.msg }
func (e *httpError) StatusCode() int { return e.status }

// OnChange adds fn, called after each change to the index with the path
// below the main folder that changed ("" for all of it): tags reapply
// their overlay, search drops its caches.
func (ix *Indexer) OnChange(fn func(rel string)) {
	ix.changeMu.Lock()
	ix.onChange = append(ix.onChange, fn)
	ix.changeMu.Unlock()
}

// Changes is how many times the index has changed since the server
// started; the status shows it.
func (ix *Indexer) Changes() int64 {
	ix.changeMu.Lock()
	defer ix.changeMu.Unlock()
	return ix.changes
}

func (ix *Indexer) afterChange(rel string) {
	ix.changeMu.Lock()
	ix.changes++
	fns := make([]func(string), len(ix.onChange))
	copy(fns, ix.onChange)
	ix.changeMu.Unlock()
	for _, fn := range fns {
		func() {
			defer func() { recover() }()
			fn(rel)
		}()
	}
}

// ---- jobs ----

// Phase is one phase of an index job, in Node's key order.
type Phase struct {
	ID    string  `json:"id"`
	Label string  `json:"label"`
	Unit  string  `json:"unit"`
	State string  `json:"state"`
	Done  int     `json:"done"`
	Total int     `json:"total"`
	Step  *string `json:"step"`
	MS    *int64  `json:"ms"`
	Note  *string `json:"note"`
}

// Progress is the summary pages written before phases read.
type Progress struct {
	Phase   string   `json:"phase"`
	Done    int      `json:"done"`
	Total   int      `json:"total"`
	Current *string  `json:"current"`
	Failed  []string `json:"failed"`
}

// IndexJob is an index job as the API shows it.
type IndexJob struct {
	ID           int      `json:"id"`
	Kind         string   `json:"kind"`
	Dir          string   `json:"dir"`
	Label        string   `json:"label"`
	State        string   `json:"state"`
	StartedAt    string   `json:"startedAt"`
	RunningAt    *string  `json:"runningAt"`
	FinishedAt   *string  `json:"finishedAt"`
	MS           *int64   `json:"ms"`
	Error        *string  `json:"error"`
	Threads      int      `json:"threads"`
	Phases       []*Phase `json:"phases"`
	SearchableAt *string  `json:"searchableAt"`
	// Warnings are the first 20 warning lines of the job's tools, of
	// WarningCount: lines, not files (UnreadCount counts those).
	Warnings     []string `json:"warnings"`
	WarningCount int      `json:"warningCount"`
	// UnreadCount counts the files no reader could read; Unread names the
	// first extract.UnreadMax of them, with why.
	UnreadCount int              `json:"unreadCount"`
	Unread      []extract.Unread `json:"unread,omitempty"`
	// NotIndexed counts the documents that were read but whose text is not
	// in the index (WordsResult.Missing); the index log names them.
	NotIndexed int       `json:"notIndexed,omitempty"`
	Progress   *Progress `json:"progress,omitempty"`
}

// clone is a deep copy, for reading outside the lock.
func (j *IndexJob) clone() IndexJob {
	c := *j
	c.Phases = make([]*Phase, len(j.Phases))
	for i, p := range j.Phases {
		x := *p
		c.Phases[i] = &x
	}
	c.Warnings = append([]string{}, j.Warnings...)
	c.Unread = append([]extract.Unread(nil), j.Unread...)
	if j.Progress != nil {
		p := *j.Progress
		p.Failed = append([]string{}, j.Progress.Failed...)
		c.Progress = &p
	}
	return c
}

var phaseDefs = []struct{ id, label, unit string }{
	{"names", "Names and folders", "folders"},
	{"documents", "Documents (PDF, Word, PowerPoint, Excel)", "documents"},
	{"text", "Text, images and full-text search", "items"},
	{"meaning", "Search by meaning", "passages"},
}

// meaningUnit is what a step of the meaning phase counts: the passages it
// embeds, then the folders whose vectors it writes.
func meaningUnit(step string) string {
	if step == "write" {
		return "folders"
	}
	return "passages"
}

func newPhases() []*Phase {
	out := make([]*Phase, len(phaseDefs))
	for i, d := range phaseDefs {
		out[i] = &Phase{ID: d.id, Label: d.label, State: "pending", Unit: d.unit}
	}
	return out
}

// ErrCancelled is a job that was stopped.
var ErrCancelled = errors.New("stopped")

type jobRec struct {
	pub    *IndexJob
	run    func(c *jobCtx) error
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	err    error
	key    string
	// doneLocked, set by the job's own run, is called with ix.mu held as
	// the job is marked done: what it sets is seen as soon as Running
	// says the job ended, never after.
	doneLocked func()
	// endLocked, set by the job's own run, is called with ix.mu held as
	// the job ends, in any state, with the same guarantee.
	endLocked func()
}

// jobCtx is what a running job's work gets.
type jobCtx struct {
	ix       *Indexer
	rec      *jobRec
	ctx      context.Context
	threads  int
	settings Settings
	// denied are the folders the last walk of names could not read.
	denied []string
	// visionKey: LibraryWorkOptions.VisionKey.
	visionKey func() (key, why string, ok bool)
	// phaseSeen: LibraryWorkOptions.Phase.
	phaseSeen func(Phase)
	// download: LibraryWorkOptions.Download.
	download bool
	// whole: folders are written anew, with nothing kept of their index
	// before (applyLinks).
	whole bool
	// mirror, when set, gives the index this job writes its source's
	// permissions (access.go).
	// apart: the tree this job builds is not the one in use until the next
	// start (startAccess), so it is closed to other accounts until then.
	apart  bool
	mirror *posixaccess.Mirror
	// read: what the last documents pass of a LibraryWork said.
	read *DocumentsRead
	// wholeMain: the main library's whole build (StartBuild), which keeps
	// the build record (buildmark.go) through mark, from buildAt.
	wholeMain bool
	mark      *buildRun
}

// seen hands a copy of the phase to phaseSeen, outside the lock.
func (h *phaseH) seen() {
	if h.c.phaseSeen == nil {
		return
	}
	h.c.ix.mu.Lock()
	p := *h.p
	h.c.ix.mu.Unlock()
	h.c.phaseSeen(p)
}

func (c *jobCtx) log(msg string) {
	c.ix.mu.Lock()
	id, kind := c.rec.pub.ID, c.rec.pub.Kind
	c.ix.mu.Unlock()
	if c.ix.library != "" {
		kind += " " + LibraryTag(c.ix.library)
	}
	c.ix.Log.Write(fmt.Sprintf("[%d %s] %s", id, kind, msg))
}

// with runs fn on the job under the lock.
func (c *jobCtx) with(fn func(j *IndexJob)) {
	c.ix.mu.Lock()
	fn(c.rec.pub)
	c.ix.mu.Unlock()
}

// addUnread adds files that could not be read, count of them named in
// list, to the job and to the documents pass's DocumentsRead.
func (c *jobCtx) addUnread(count int, list []extract.Unread) {
	if count == 0 {
		return
	}
	add := func(to []extract.Unread) []extract.Unread {
		for _, u := range list {
			if len(to) >= extract.UnreadMax {
				break
			}
			to = append(to, u)
		}
		return to
	}
	c.with(func(j *IndexJob) {
		j.UnreadCount += count
		j.Unread = add(j.Unread)
		if c.read != nil {
			c.read.Failed += count
			c.read.Unread = add(c.read.Unread)
		}
	})
}

func (c *jobCtx) aborted() bool { return c.ctx.Err() != nil }

func (ix *Indexer) requireIndexWork() error {
	if ix.App == nil || ix.App.Lock == nil {
		return nil
	}
	if err := ix.App.Lock.RequireIndexWork(); err != nil {
		return err
	}
	// Where the setting is on, or not known, nothing changes the index
	// until it is known whether this process does the index work.
	if ix.library == "" && ix.inUse.State != config.IndexOff && ix.App.Lock.Waiting() {
		return apierr.New(409, "%s", lockWaitLine)
	}
	return nil
}

// lockWaitLine refuses index work in the first seconds of a start, while
// it is not yet known whether another Studio on the same INDEX_BASE does it.
const lockWaitLine = "The Studio is finding out whether another Studio on the same index folder does the index work, for up to 20 seconds after it starts. Try again in a moment."

// refusesIndexWork is requireIndexWork's refusal where the setting is on:
// a process that does not do the index work neither looks in nor writes
// the tree another keeps. Off, as on main, a sync goes as far as its job.
func (ix *Indexer) refusesIndexWork() error {
	if ix.library != "" || !ix.protected {
		return nil
	}
	return ix.requireIndexWork()
}

func (ix *Indexer) enqueue(kind, dir, label string, run func(c *jobCtx) error, key string) (*jobRec, error) {
	if err := ix.requireIndexWork(); err != nil {
		return nil, err
	}
	if ix.movedAway() {
		return nil, apierr.New(409, "The index was built in its new place. Restart the Studio to use it there.")
	}
	if ix.unknown != "" && ix.library == "" && key != "access" && key != "rebuild" {
		// Only turning it off, which builds the plain index anew.
		return nil, apierr.New(409, "%s", notKnown)
	}
	if indexes(kind) {
		// Not while a file of what is indexed cannot be read (unread.go).
		if err := ix.UnreadFiles(); err != nil {
			return nil, Unread(err)
		}
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if ix.stopped {
		return nil, apierr.New(503, "The Studio is stopping.")
	}
	if key != "" {
		for _, r := range ix.queue {
			if r.key == key {
				return r, nil
			}
		}
	}
	ix.seq++
	phases := newPhases()
	if kind == "delete" || kind == "move" || kind == KindExtdb {
		phases = []*Phase{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	rec := &jobRec{
		pub: &IndexJob{
			ID: ix.seq, Kind: kind, Dir: dir, Label: label, State: "queued", StartedAt: isoNow(),
			Threads: ix.Settings.Threads("kb"), Phases: phases, Warnings: []string{},
			Progress: &Progress{Phase: "queued", Failed: []string{}},
		},
		run: run, ctx: ctx, cancel: cancel, done: make(chan struct{}), key: key,
	}
	ix.recs[rec.pub.ID] = rec
	ix.order = append(ix.order, rec.pub.ID)
	// Old jobs are only interesting while a page is still polling them.
	for _, id := range append([]int(nil), ix.order...) {
		r := ix.recs[id]
		if len(ix.recs) > 30 && r.pub.State != "running" && r.pub.State != "queued" {
			delete(ix.recs, id)
			ix.order = remove(ix.order, id)
		}
	}
	ix.queue = append(ix.queue, rec)
	go ix.pump()
	return rec, nil
}

func (ix *Indexer) pump() {
	ix.mu.Lock()
	if ix.current != nil || len(ix.queue) == 0 {
		ix.mu.Unlock()
		return
	}
	rec := ix.queue[0]
	ix.queue = ix.queue[1:]
	ix.current = rec
	job := rec.pub
	job.State = "running"
	now := isoNow()
	job.RunningAt = &now
	job.Threads = ix.Settings.Threads("kb")
	c := &jobCtx{ix: ix, rec: rec, ctx: rec.ctx, threads: job.Threads, settings: ix.Settings.Get("kb"), mirror: ix.mirror()}
	if c.mirror != nil {
		c.mirror.Ctx = c.ctx
	}
	label := job.Label
	// Looked at again as it starts: a file of what is indexed that went
	// bad while the job waited ends it, with why (unread.go).
	run := rec.run
	if indexes(job.Kind) {
		if uerr := ix.UnreadFiles(); uerr != nil {
			msg := UnreadWait(uerr)
			run = func(*jobCtx) error { return errors.New(msg) }
		}
	}
	ix.mu.Unlock()
	t0 := time.Now()
	c.log(fmt.Sprintf("%s: started on %d threads", label, c.threads))
	go func() {
		// A meaning phase that cannot run is skipped now, not at the end, so
		// the progress bar does not count it as work still to come.
		if why := c.meaningSkip(); why != "" {
			c.phase("meaning").skip(why)
		}
		err := safeErr(func() error { return run(c) })
		if err == nil && rec.ctx.Err() != nil {
			err = ErrCancelled
		}
		// The job's end is made on a copy: its lines are logged and its
		// run recorded before anyone sees it ended, so that a page that
		// sees it done reads its run in the record (Status, PrimaryBuilt)
		// and no next job starts before. It shows as running until then.
		ix.mu.Lock()
		fin := job.clone()
		ix.mu.Unlock()
		switch {
		case err == nil:
			fin.State = "done"
		case rec.ctx.Err() != nil || errors.Is(err, ErrCancelled):
			fin.State = "cancelled"
			for _, p := range fin.Phases {
				if p.State == "running" {
					p.State = "failed"
					p.Note = strp("stopped")
				}
			}
		default:
			fin.State = "error"
			e := truncRunes(err.Error(), 600)
			fin.Error = &e
			for _, p := range fin.Phases {
				if p.State == "running" {
					p.State = "failed"
				}
			}
		}
		if fin.State == "done" {
			// Its pages not read, for the card, once the job is over.
			defer ix.lookPages()
		}
		ms := time.Since(t0).Milliseconds()
		f := isoNow()
		fin.MS, fin.FinishedAt = &ms, &f
		if fin.Progress != nil {
			if fin.State == "done" {
				fin.Progress.Phase = "done"
			} else {
				fin.Progress.Phase = fin.State
			}
			fin.Progress.Current = nil
		}
		line := fmt.Sprintf("%s: %s in %s", fin.Label, fin.State, fmtMs(ms))
		if fin.Error != nil {
			line += ": " + *fin.Error
		}
		if fin.UnreadCount == 1 {
			line += " (1 file could not be read)"
		} else if fin.UnreadCount > 0 {
			line += fmt.Sprintf(" (%d files could not be read)", fin.UnreadCount)
		}
		routine := fin.Kind == "folder" && fin.State == "done"
		lines := []string{line}
		if !routine {
			for _, p := range fin.Phases {
				if p.MS != nil || p.State == "skipped" {
					l := "  " + p.ID + ": " + p.State
					if p.MS != nil {
						l += " in " + fmtMs(*p.MS)
					}
					if p.Total > 0 {
						l += fmt.Sprintf(", %d of %d %s", p.Done, p.Total, p.Unit)
					}
					if p.Note != nil {
						l += " (" + *p.Note + ")"
					}
					lines = append(lines, l)
				}
			}
		}
		for _, l := range lines {
			c.log(l)
		}
		var put func() error
		if !routine {
			var werr error
			if werr = safeErr(func() (e error) { put, e = ix.recordRun(fin); return e }); werr != nil {
				put = nil
				c.log(fin.Label + ": its run could not be recorded: " + werr.Error())
			}
		}
		ix.mu.Lock()
		// The record is put in place as the job ends, under the lock:
		// Status sees both or neither.
		if put != nil {
			if werr := put(); werr != nil {
				ix.mu.Unlock()
				c.log(fin.Label + ": its run could not be recorded: " + werr.Error())
				ix.mu.Lock()
			}
		}
		*job = fin
		if job.State == "done" && rec.doneLocked != nil {
			rec.doneLocked()
		}
		if rec.endLocked != nil {
			rec.endLocked()
		}
		snap := job.clone()
		ix.lastFinished = &snap
		if job.State == "error" {
			e := job.Label + ": " + *job.Error
			ix.status.LastError = &e
		} else if job.State == "done" && (job.Kind == "build" || job.Kind == "delete") {
			ix.status.LastError = nil
		}
		ix.current = nil
		ix.published++
		if job.State != "done" {
			if job.State == "cancelled" {
				rec.err = ErrCancelled
			} else {
				rec.err = errors.New(*job.Error)
			}
		}
		wantSweep := ix.sweepWanted && len(ix.queue) == 0
		ix.mu.Unlock()
		close(rec.done)
		go ix.pump()
		if wantSweep {
			go ix.runWantedSweep()
		}
	}()
}

func safeErr(fn func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("internal error: %v", p)
		}
	}()
	return fn()
}

func strp(s string) *string { return &s }

// fmtMs is indexing.ts's fmtMs.
func fmtMs(ms int64) string {
	switch {
	case ms < 1000:
		return fmt.Sprintf("%d ms", ms)
	case ms < 120_000:
		return fmt.Sprintf("%.1f s", float64(ms)/1000)
	}
	return fmt.Sprintf("%d min %d s", ms/60_000, jsRound(float64(ms%60_000)/1000))
}

func jsRound(f float64) int64 {
	return int64(f + 0.5)
}

// phase is a job's bookkeeping for one phase.
type phaseH struct {
	c  *jobCtx
	p  *Phase
	t0 time.Time
}

func (c *jobCtx) phase(id string) *phaseH {
	c.ix.mu.Lock()
	defer c.ix.mu.Unlock()
	for _, p := range c.rec.pub.Phases {
		if p.ID == id {
			return &phaseH{c: c, p: p}
		}
	}
	// A job without phases (a sweep's job gets new ones per folder).
	p := &Phase{ID: id}
	return &phaseH{c: c, p: p}
}

// sync is the summary pages written before phases read.
func (h *phaseH) sync() {
	j := h.c.rec.pub
	if j.Progress != nil {
		j.Progress.Phase = "directories"
		l := h.p.Label
		j.Progress.Current = &l
		j.Progress.Done = h.p.Done
		j.Progress.Total = h.p.Total
	}
}

func (h *phaseH) start(total int) error {
	if o := phaseOrder(h.p.ID); o >= 0 {
		h.c.mark.reach(o, 0)
	}
	if h.c.ix.phaseStep != nil {
		h.c.ix.phaseStep(h.c, h.p.ID)
	}
	if h.c.aborted() {
		return ErrCancelled
	}
	h.c.with(func(*IndexJob) {
		h.t0 = time.Now()
		h.p.State, h.p.Done, h.p.Total, h.p.Step, h.p.MS, h.p.Note = "running", 0, total, nil, nil, nil
		if h.p.ID == "meaning" {
			h.p.Unit = meaningUnit("")
		}
		h.sync()
	})
	h.seen()
	return nil
}

// say shows step under the phase, its counts as they are.
func (h *phaseH) say(step string) {
	h.c.with(func(*IndexJob) { h.p.Step = &step })
}

func (h *phaseH) progress(done, total int, step *string) {
	if o := phaseOrder(h.p.ID); o >= 0 {
		h.c.mark.reach(o, done)
	}
	h.c.with(func(*IndexJob) {
		h.p.Done, h.p.Total = done, total
		if step != nil {
			if *step == "" {
				h.p.Step = nil
			} else {
				s := *step
				h.p.Step = &s
			}
			if h.p.ID == "meaning" {
				h.p.Unit = meaningUnit(*step)
			}
		}
		h.sync()
	})
	h.seen()
}

func (h *phaseH) finish(note string) {
	h.c.with(func(*IndexJob) {
		h.p.State = "done"
		ms := time.Since(h.t0).Milliseconds()
		h.p.MS = &ms
		h.p.Step = nil
		if h.p.Total > 0 {
			h.p.Done = h.p.Total
		}
		if note != "" {
			h.p.Note = &note
		}
		h.sync()
	})
	h.seen()
	// The log keeps what each phase did ("3 converted", "12 files with
	// text"): what a build read can be told from it afterwards.
	if note != "" {
		h.c.log(h.p.ID + ": " + note)
	}
}

func (h *phaseH) skip(note string) {
	h.c.with(func(*IndexJob) {
		h.p.State, h.p.Note, h.p.MS, h.p.Step = "skipped", &note, nil, nil
	})
}

// EarlierJob reports whether id is one this start never gave out, below its
// first or above its last: a job of an earlier start, which a page held
// across a restart.
func (ix *Indexer) EarlierJob(id int) bool {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return id >= 0 && (id <= ix.jobsBefore || id > ix.seq)
}

// Job is getIndexJob.
func (ix *Indexer) Job(id int) (IndexJob, bool) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	r := ix.recs[id]
	if r == nil {
		return IndexJob{}, false
	}
	return r.pub.clone(), true
}

// Running is indexJobsRunning.
func (ix *Indexer) Running() bool {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return ix.current != nil || len(ix.queue) > 0
}

// Indexing says whether the folder's index is changing or about to: a job
// runs or waits, a sync is reading the folder, or one asked for is
// waiting to start.
func (ix *Indexer) Indexing() bool {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return ix.current != nil || len(ix.queue) > 0 || ix.sweeping || ix.kickTimer != nil
}

// Cancel is cancelIndexJob.
func (ix *Indexer) Cancel(id int) (IndexJob, bool) {
	ix.mu.Lock()
	rec := ix.recs[id]
	if rec == nil {
		ix.mu.Unlock()
		return IndexJob{}, false
	}
	if i := indexOf(ix.queue, rec); i >= 0 {
		// Out of the queue at once, so it never starts; its line is logged
		// before it shows as stopped, as at the end of a job that ran.
		ix.queue = append(ix.queue[:i], ix.queue[i+1:]...)
		msg := fmt.Sprintf("[%d %s] %s: dropped from the queue", rec.pub.ID, rec.pub.Kind, rec.pub.Label)
		ix.mu.Unlock()
		ix.Log.Write(msg)
		ix.mu.Lock()
		now := isoNow()
		var zero int64
		rec.pub.State, rec.pub.FinishedAt, rec.pub.MS = "cancelled", &now, &zero
		rec.err = ErrCancelled
		close(rec.done)
		snap := rec.pub.clone()
		ix.mu.Unlock()
		return snap, true
	}
	var msg string
	if rec == ix.current && rec.ctx.Err() == nil {
		msg = fmt.Sprintf("[%d %s] %s: stopping", rec.pub.ID, rec.pub.Kind, rec.pub.Label)
		rec.cancel()
	}
	snap := rec.pub.clone()
	ix.mu.Unlock()
	if msg != "" {
		ix.Log.Write(msg)
	}
	return snap, true
}

func indexOf(q []*jobRec, r *jobRec) int {
	for i, x := range q {
		if x == r {
			return i
		}
	}
	return -1
}

// CancelAll is cancelAllIndexJobs: the running job and every queued one.
func (ix *Indexer) CancelAll() int {
	ix.mu.Lock()
	ids := make([]int, 0, len(ix.queue)+1)
	for _, r := range ix.queue {
		ids = append(ids, r.pub.ID)
	}
	if ix.current != nil {
		ids = append(ids, ix.current.pub.ID)
	}
	ix.mu.Unlock()
	for _, id := range ids {
		ix.Cancel(id)
	}
	return len(ids)
}

// dataFolder is the Studio's INDEX_BASE, which the index's programs are
// marked with; "" where there is no App.
func (ix *Indexer) dataFolder() string {
	if ix.App == nil {
		return ""
	}
	return ix.App.Cfg.IndexBase
}

// jobStopWait bounds how long the Studio's stop waits for the running job
// to end once stopped: a program it runs is killed 2 s after it is asked
// to end (stopKillGrace), and a new Studio waits 20 s for the index lock
// (app.lockWait), which is released after this wait (app.Drain).
var jobStopWait = 10 * time.Second

// cutJobs is the first half of the index's part in the Studio's stop
// (app.OnStopWait): no job is queued any more, every job is stopped, and
// the removal of set aside trees ends between folders. Returns how many
// jobs it stopped.
func (ix *Indexer) cutJobs() int {
	ix.mu.Lock()
	ix.stopped = true
	ix.cutAt = time.Now()
	run := ix.building
	ix.mu.Unlock()
	// The record says the Studio's own stop cut the build before the build
	// is stopped, so the cut never counts toward stuck, even where the
	// server is ended before the build has (a shell's or the system's
	// limit at a logout).
	run.cutInOrder()
	ix.removals.stop()
	return ix.CancelAll()
}

// waitJobs is its second half: it waits, up to jobStopWait from cutJobs,
// until no job runs (the one that ran has ended, its run recorded) and no
// set aside tree is being removed, before the index lock is released.
// Where one still runs then, it says so in the logs and returns all the
// same: a Studio never hangs at its stop.
func (ix *Indexer) waitJobs() {
	// Then the helpers of a pass killed before it ended them, which macOS
	// leaves running, are ended before the index lock is let go.
	if base := ix.dataFolder(); base != "" && ix.library == "" {
		defer memlimit.EndLeftIndexWriters(ix.App.Log, base, true)
	}
	ix.mu.Lock()
	end := time.After(time.Until(ix.cutAt.Add(jobStopWait)))
	ix.mu.Unlock()
	removed := make(chan struct{})
	go func() {
		ix.removals.wg.Wait()
		close(removed)
	}()
	for {
		// A job of the queue has ended once its done is closed, after its
		// run is recorded.
		var cur *jobRec
		var what string
		ix.mu.Lock()
		for _, r := range ix.recs {
			if r.run == nil {
				continue
			}
			select {
			case <-r.done:
				continue
			default:
			}
			cur, what = r, fmt.Sprintf("[%d %s] %s", r.pub.ID, r.pub.Kind, r.pub.Label)
			break
		}
		ix.mu.Unlock()
		if cur == nil {
			break
		}
		select {
		case <-cur.done:
		case <-end:
			ix.stillRunning(what + ": still ending " + jobStopWait.String() + " after the Studio began to stop; the stop goes on without it")
			return
		}
	}
	select {
	case <-removed:
	case <-end:
		ix.stillRunning("index: the removal of a set aside staging copy was still ending " + jobStopWait.String() + " after the Studio began to stop; the stop goes on without it")
		return
	}
	synced := make(chan struct{})
	go func() {
		ix.syncs.Wait()
		close(synced)
	}()
	select {
	case <-synced:
	case <-end:
		ix.stillRunning("index: the sync was still ending " + jobStopWait.String() + " after the Studio began to stop; the stop goes on without it")
	}
}

func (ix *Indexer) stillRunning(msg string) {
	ix.Log.Write(msg)
	if ix.App != nil && ix.App.Log != nil {
		ix.App.Log.Warn("index: " + strings.TrimPrefix(msg, "index: "))
	}
}

// StopJobs is the index's part of the Studio's stop, whole: cutJobs, then
// waitJobs. Returns how many jobs it stopped.
func (ix *Indexer) StopJobs() int {
	n := ix.cutJobs()
	ix.waitJobs()
	return n
}

// Quiet waits, up to d, until the indexer writes nothing more in its
// folders, and reports whether it got there: no job runs or waits, every
// job of the queue has ended (its done closed), no sync runs, and no
// semantic map the index builds itself (where no maps module took its
// hook, as in the index's tests) is being built. A sync or a map asked
// for and not yet started is dropped. Where syncs run on a timer, idle twice in a row,
// 50 ms apart, so that a sync its timer has just started, and not yet
// marked, is seen; where they do not, once is enough. A test's end uses
// it, after CancelAll where what runs need not finish.
func (ix *Indexer) Quiet(d time.Duration) bool {
	end := time.Now().Add(d)
	for idle := 0; ; {
		need := 1
		if ix.sweepInterval() > 0 {
			need = 2
		}
		ix.mu.Lock()
		if ix.kickTimer != nil && ix.kickTimer.Stop() {
			ix.kickTimer, ix.sweepWanted = nil, false
		}
		busy := ix.current != nil || len(ix.queue) > 0 || ix.sweeping || ix.kickTimer != nil
		for _, r := range ix.recs {
			if r.pub.State == "queued" || r.pub.State == "running" {
				busy = true
				continue
			}
			// A job of the queue (one with a run) has ended once its done
			// is closed; a job of its own (StartOwnJob) writes nothing
			// after its state and has no done to close.
			if r.run != nil {
				select {
				case <-r.done:
				default:
					busy = true
				}
			}
		}
		ix.mu.Unlock()
		// The semantic map the index builds itself, where no maps module
		// took its hook (scheduleMap): one waiting is not built, one being
		// built is waited for.
		st := &ix.mapState
		st.mu.Lock()
		if st.timer != nil && st.timer.Stop() {
			st.timer = nil
		}
		busy = busy || st.running
		st.mu.Unlock()
		if busy {
			idle = 0
		} else if idle++; idle >= need {
			return true
		}
		if time.Now().After(end) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// wait waits for a job and returns its ms or its error.
func (rec *jobRec) wait(ctx context.Context) (int64, error) {
	select {
	case <-rec.done:
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	if rec.err != nil {
		return 0, rec.err
	}
	var ms int64
	if rec.pub.MS != nil {
		ms = *rec.pub.MS
	}
	return ms, nil
}

// ---- the record of runs ----

type runsFile struct {
	LastBuild json.RawMessage   `json:"lastBuild"`
	Runs      []json.RawMessage `json:"runs"`
}

func (ix *Indexer) loadRuns() runsFile {
	var r runsFile
	b, err := os.ReadFile(ix.P.RunsFile)
	if err != nil || json.Unmarshal(b, &r) != nil {
		return runsFile{LastBuild: json.RawMessage("null"), Runs: []json.RawMessage{}}
	}
	if len(r.LastBuild) == 0 {
		r.LastBuild = json.RawMessage("null")
	}
	if r.Runs == nil {
		r.Runs = []json.RawMessage{}
	}
	return r
}

// runRecord is a job as the record keeps it: the first five warnings, the
// folder, no progress.
func runRecord(j IndexJob, root string) json.RawMessage {
	j.Progress = nil
	if len(j.Warnings) > 5 {
		j.Warnings = j.Warnings[:5]
	}
	b, _ := json.Marshal(j)
	r, _ := json.Marshal(root)
	// {...job, root}: root last.
	return append(append(b[:len(b)-1], []byte(`,"root":`)...), append(r, '}')...)
}

// recordRun writes the record with j's run first, beside the record,
// and returns what puts it in place (a rename), which the job's end calls
// as it shows the job ended. The record is never half written: where it
// cannot be written, the last one stays.
func (ix *Indexer) recordRun(j IndexJob) (put func() error, err error) {
	r := ix.loadRuns()
	kept := runRecord(j, ix.P.KBRoot)
	r.Runs = append([]json.RawMessage{kept}, r.Runs...)
	if len(r.Runs) > 25 {
		r.Runs = r.Runs[:25]
	}
	if j.Kind == "build" || j.Kind == "delete" {
		r.LastBuild = kept
	}
	if ix.recording != nil {
		ix.recording()
	}
	if err := os.MkdirAll(filepath.Dir(ix.P.RunsFile), 0o755); err != nil {
		return nil, err
	}
	b, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", ix.P.RunsFile, os.Getpid())
	if err := os.WriteFile(tmp, b, posixaccess.OwnFile(0o644)); err != nil {
		os.Remove(tmp)
		return nil, err
	}
	return func() error {
		if err := os.Rename(tmp, ix.P.RunsFile); err != nil {
			os.Remove(tmp)
			return err
		}
		return nil
	}, nil
}

type runHead struct {
	Kind  string  `json:"kind"`
	State string  `json:"state"`
	Root  *string `json:"root"`
}

func (ix *Indexer) mine(raw json.RawMessage) bool {
	var h runHead
	if len(raw) == 0 || string(raw) == "null" || json.Unmarshal(raw, &h) != nil {
		return false
	}
	return h.Root == nil || *h.Root == "" || *h.Root == ix.P.KBRoot
}

// PrimaryBuilt is setPrimaryBuiltSource's answer: the main folder's last
// whole build finished.
func (ix *Indexer) PrimaryBuilt() bool {
	r := ix.loadRuns()
	if !ix.mine(r.LastBuild) {
		return false
	}
	var h runHead
	json.Unmarshal(r.LastBuild, &h)
	return h.Kind == "build" && h.State == "done"
}

// PrimaryIndexing is setPrimaryIndexingSource's answer: the running job
// is the main folder's first build.
func (ix *Indexer) PrimaryIndexing() bool {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return ix.current != nil && ix.current.pub.Kind == "build"
}

// FolderEmpty says the last sync of the main folder found nothing at all in
// it while its index holds files, and kept the index as it was: the line on
// its card, and search's note, until a sync finds files again or Update
// index empties it. other says the folder was another than the one indexed
// (HoldOther), so the Studio writes nothing in it meanwhile.
func (ix *Indexer) FolderEmpty() (empty, other bool) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return ix.folderEmpty, ix.folderOther
}

// HeldFolders are the folders below the main folder that the last sync
// found with nothing at all in them where the index holds files, and kept
// as the last pass indexed them (index.HeldFolders), until a sync finds
// files there again or Update index uses the folder as it is.
func (ix *Indexer) HeldFolders() []HeldFolder {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return slices.Clone(ix.heldFolders)
}

// ---- the status every view reads ----

// Status is indexStatus(), in Node's key order.
func (ix *Indexer) Status() map[string]any {
	// The record and the job are read as of one moment: where a job ended
	// (and its run was put in the record) while the record was read, it is
	// read again.
	ix.mu.Lock()
	seen := ix.published
	ix.mu.Unlock()
	var r runsFile
	for {
		r = ix.loadRuns()
		ix.mu.Lock()
		if ix.published == seen {
			break
		}
		seen = ix.published
		ix.mu.Unlock()
	}
	var job any = nil
	if ix.current != nil {
		c := ix.current.pub.clone()
		job = c
	}
	queued := []map[string]any{}
	for _, q := range ix.queue {
		queued = append(queued, map[string]any{"id": q.pub.ID, "kind": q.pub.Kind, "label": q.pub.Label})
	}
	var last any = nil
	if ix.lastFinished != nil {
		last = ix.lastFinished
	}
	st := ix.status
	st.LastChanges = append([]string{}, st.LastChanges...)
	running := ix.current != nil || len(ix.queue) > 0
	ix.mu.Unlock()
	lastBuild := json.RawMessage("null")
	if ix.mine(r.LastBuild) {
		lastBuild = r.LastBuild
	}
	runs := []json.RawMessage{}
	for _, x := range r.Runs {
		if ix.mine(x) && len(runs) < 10 {
			runs = append(runs, x)
		}
	}
	var lb runHead
	json.Unmarshal(lastBuild, &lb)
	changes := ix.Changes()
	_, err := os.Stat(filepath.Join(ix.P.GufiIndex, "db.db"))
	out := ordered{
		{"scan", st.Scan},
		{"lastSweepAt", st.LastSweepAt}, {"lastSweepMs", st.LastSweepMs}, {"lastChanges", st.LastChanges},
		{"lastError", st.LastError}, {"sweepIntervalSec", st.SweepIntervalSec},
		{"running", running}, {"job", job}, {"queued", queued}, {"last", last}, {"lastBuild", lastBuild}, {"runs", runs},
		{"indexed", err == nil}, {"incomplete", ix.incomplete(lastBuild, lb)},
		{"threads", ix.Settings.Threads("kb")}, {"folder", ix.P.KBRoot}, {"indexDir", ix.P.IndexDir},
		{"changes", changes},
	}
	// Only with scanned documents read in part, for the card.
	if c := ix.PagesNotRead(); c != nil {
		out = append(out, [2]any{"pagesNotRead", c})
	}
	return out.Map()
}

// ordered is a JSON object with its keys in order.
type ordered [][2]any

// Map is the object, for an encoder that keeps the order (MarshalJSON).
func (o ordered) Map() map[string]any { return map[string]any{"\x00ordered": o} }

func (o ordered) MarshalJSON() ([]byte, error) {
	var b strings.Builder
	b.WriteByte('{')
	for i, kv := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(kv[0])
		b.Write(k)
		b.WriteByte(':')
		v, err := marshal(kv[1])
		if err != nil {
			return nil, err
		}
		b.Write(v)
	}
	b.WriteByte('}')
	return []byte(b.String()), nil
}

// marshal is json.Marshal without HTML escaping, and with ordered maps.
func marshal(v any) ([]byte, error) {
	if m, ok := v.(map[string]any); ok {
		if o, ok := m["\x00ordered"].(ordered); ok {
			return o.MarshalJSON()
		}
	}
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return []byte(strings.TrimSuffix(b.String(), "\n")), nil
}

func randomInt(n int) int { return rand.Intn(n) }
