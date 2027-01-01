// Package app is the Go server's process: what main.ts, lifecycle.ts,
// instanceLock.ts, stateStart.ts and seed.ts do around the routes. Other
// packages use it for start-up hooks, background jobs, the restart contract
// with the launcher (exit 75 and 76), the index folder lock, a busy check
// for automatic updates, and the providers /api/config and the setup
// routes read from modules other tracks own.
//
// The API, for a package that registers routes:
//
//	a.OnStart("libraries: probe", func(ctx context.Context) { ... })   // once, after listen
//	a.OnIndexWork("index: sweep", func(ctx context.Context) { ... })   // once, only with the index lock
//	a.Go("fleet", func(ctx context.Context) { ... })                    // a background job until stop
//	a.OnStop("index: cancel jobs", func() int { ... })                  // at stop, before draining
//	done := a.Stream(); defer done()                                    // an answer that is streaming
//	a.AddBusy(func() bool { ... })                                      // an update waits while true
//	a.AddBusyAs("a transfer", func() bool { ... })                      // the same, said in Settings, Updates
//	a.RequestRestart(app.RelaunchExitCode)                              // after an update
//	a.Providers.Libraries = myLibraries                                 // fill a provider
//	a.Node().ServeHTTP(w, r)                                            // not served here yet: Node, or 501 without it
//
// The shared stage-1 objects are fields: Cfg, Log, Settings, Gufi (the
// GUFI runner), Lock (the index lock).
//
// Hooks run in registration order; each runs in its own goroutine for
// OnStart and OnIndexWork, so a slow one does not hold up the rest.
package app

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/keycookie"
	"github.com/parallelworks/activate-studio/server-go/internal/office"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
	"github.com/parallelworks/activate-studio/server-go/internal/settings"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// App is the server process shared by every module.
type App struct {
	Cfg      config.Config
	Log      *slog.Logger
	Settings *settings.Store
	// NodeAPI calls the Node server behind the Go server for a value (a
	// provider's default), nil in Node-free mode (STUDIO_NODE=off) or with
	// no Node. To hand a whole request to Node, use Node().
	NodeAPI *Node
	// Gufi is the one GUFI runner every route's queries go through
	// (admission control, internal/gufi).
	Gufi *gufi.Runner
	// Providers are the values modules of other tracks own (providers.go).
	Providers Providers
	// Lock is the index folder lock (instancelock.go). Held only where
	// this process does index work: in Node-free mode. With Node behind
	// the Go server, Node holds it.
	Lock *IndexLock
	// FirstStart: this is the data folder's first start (state.Dir's
	// FirstStart, read by main before the state marker is written).
	FirstStart bool

	mu       sync.Mutex
	stopper  func(code int)
	starts   []hook
	indexers []hook
	others   []hook
	stops    []stopHook
	busy     []busyCheck
	started  bool
	ctx      context.Context
	// endEarly ends the context of the jobs started before Start, once
	// Start's context ends (the stop).
	endEarly context.CancelFunc
	jobs     sync.WaitGroup
	// running counts the jobs still running, by name (Wait names them).
	running map[string]int
	streams atomic.Int64
	// stopping: Drain has begun; stopReason, its reason.
	stopping   atomic.Bool
	stopReason atomic.Value
	// The stop's stage (stopstage.go): when it began, the words of the
	// waits left, and whether a failed write was logged.
	stageMu     sync.Mutex
	stageBegan  time.Time
	stageLeft   []string
	stageWarned bool
	// folderInUse is FolderInUse.
	folderInUse atomic.Value
	// startedAt is StartedAt.
	startedAt time.Time
	// folders is FolderState.
	folders atomic.Int32
	wait    atomic.Int32
	// PageFilter, when set, rewrites the built index.html as it is served
	// (internal/core writes the configured icons into it).
	PageFilter func(r *http.Request, page []byte) []byte

	// fallback is Node(): the reverse proxy to Node, set by the server.
	fallback http.Handler

	// terminals counts the open terminals (SetTerminals), nil before.
	terminals func() (open, inUse, unseen int)
}

type hook struct {
	name string
	fn   func(ctx context.Context)
}

type stopHook struct {
	name string
	fn   func() int
	// wait, where set, runs after every hook's fn, beside the other
	// hooks' waits, and bounds itself (OnStopWait).
	wait func()
}

// New is the process for cfg. node is nil without a Node server.
func New(cfg config.Config, log *slog.Logger, store *settings.Store, node *Node) *App {
	if store == nil {
		store = settings.Open(cfg.IndexBase, cfg.KBRoot, cfg.AuthEnabled(), nil)
	}
	if log != nil {
		store.SetLog(func(m string) { log.Warn(m) })
		keycookie.Log = func(m string) { log.Warn(m) }
		unread.Log = func(m string) { log.Warn(m) }
	}
	office.SetAlone(!cfg.AuthEnabled())
	reach.Set(reach.Policy{Own: ownFiles(cfg), Hold: cfg.AuthEnabled(), Allow: LinkFolders(cfg.IndexBase)})
	a := &App{Cfg: cfg, Log: log, Settings: store, NodeAPI: node, startedAt: time.Now().Truncate(time.Millisecond), running: map[string]int{}}
	// Jobs a module starts as it registers, before Start, get this
	// context, which Start ties to its own, so they end at the stop too.
	a.ctx, a.endEarly = context.WithCancel(context.Background())
	a.Gufi = gufi.NewRunner(gufi.NewLocal(cfg.GufiBin), log, gufi.OptionsFrom(cfg.Gufi))
	a.Lock = NewIndexLock(cfg.IndexBase, cfg.Port)
	a.Providers = defaultProviders(a)
	return a
}

// NodeFree reports whether the Go server runs with no Node server: every
// route is Go's, and one not ported yet answers 501.
func (a *App) NodeFree() bool { return a.Cfg.NodeOff }

// FolderGateOn is FolderPermissions, false for no App (internal/foldergate).
func (a *App) FolderGateOn() bool { return a != nil && a.FolderPermissions() }

// AttachNode sets the caller for value requests to Node, once Node is up
// (main.go starts Node after every module has registered). The provider
// defaults use it from then on.
func (a *App) AttachNode(n *Node) {
	a.mu.Lock()
	a.NodeAPI = n
	a.mu.Unlock()
}

func (a *App) nodeAPI() *Node {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.NodeAPI
}

// SetNodeHandler is how the server hands the App its reverse proxy to
// Node (internal/server); nil where there is no Node.
func (a *App) SetNodeHandler(h http.Handler) {
	a.mu.Lock()
	a.fallback = h
	a.mu.Unlock()
}

// Node is the handler a route uses to give a request it cannot serve yet
// to Node, after logging why: the reverse proxy to Node, or, without a
// Node (Node-free mode), a handler that answers 501 "not ported" and logs
// it. The request reaches Node exactly as the browser sent it, identity
// handed on as for any proxied request.
func (a *App) Node() http.Handler {
	a.mu.Lock()
	h := a.fallback
	a.mu.Unlock()
	if h != nil {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.Log.Warn("not ported", "method", r.Method, "path", r.URL.Path)
		apierr.JSON(w, http.StatusNotImplemented, map[string]string{"error": r.Method + " " + r.URL.Path + " is not ported to the Go server yet, and this server runs without Node (STUDIO_NODE=off)"})
	})
}

// GoIndexes reports whether this process does the index work: Node-free
// mode, or STUDIO_GO_INDEX=1 (the index track's switch while Node is
// still behind the Go server). Otherwise Node holds the index lock and
// OnIndexWork hooks never run.
func (a *App) GoIndexes() bool { return a.Cfg.NodeOff || a.Cfg.GoIndex }

// OnStart runs fn once the server listens, in its own goroutine, with a
// context that ends at stop. Registered after the start, it runs at once.
func (a *App) OnStart(name string, fn func(ctx context.Context)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.started {
		a.spawn(hook{name, fn})
		return
	}
	a.starts = append(a.starts, hook{name, fn})
}

// OnIndexWork is OnStart for work that changes the index folder (the
// sweep timer, library sync): it runs only where this process holds the
// index lock (main.ts: acquireIndexLock, then startSweepTimer and
// startLibrarySync).
func (a *App) OnIndexWork(name string, fn func(ctx context.Context)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.started {
		if a.Lock.Held() {
			a.spawn(hook{name, fn})
		}
		return
	}
	a.indexers = append(a.indexers, hook{name, fn})
}

// lockWait is how long a start waits for another Studio to give up the
// index lock, as one that is stopping does.
var lockWait = 20 * time.Second

// OnNoIndexWork is OnStart for what a process does where another does the
// index work: it runs once it is known that this one does not hold the
// index lock (it did not get it, or does not ask for it).
func (a *App) OnNoIndexWork(name string, fn func(ctx context.Context)) {
	a.mu.Lock()
	started := a.started
	if !started {
		a.others = append(a.others, hook{name, fn})
	}
	a.mu.Unlock()
	// Go takes a.mu itself.
	if started && !a.Lock.Held() {
		a.spawn(hook{name, fn})
	}
}

// Go runs a background job until the server stops; stop waits for it
// (up to its drain time) after cancelling its context.
func (a *App) Go(name string, fn func(ctx context.Context)) {
	a.mu.Lock()
	ctx := a.ctx
	if a.running == nil {
		a.running = map[string]int{}
	}
	a.running[name]++
	a.mu.Unlock()
	a.jobs.Add(1)
	go func() {
		defer a.jobs.Done()
		defer func() {
			a.mu.Lock()
			if a.running[name]--; a.running[name] <= 0 {
				delete(a.running, name)
			}
			a.mu.Unlock()
		}()
		defer func() {
			if p := recover(); p != nil {
				// main.ts keeps the deployment up after an uncaught error:
				// a failed job costs the job, not the server.
				a.Log.Error("background job panicked; the server stays up", "job", name, "panic", p)
			}
		}()
		fn(ctx)
	}()
}

func (a *App) spawn(h hook) { a.Go(h.name, h.fn) }

// OnStop runs fn when the server stops, before open streams are drained;
// it returns how many programs it stopped (main.ts logs the total).
func (a *App) OnStop(name string, fn func() int) {
	a.mu.Lock()
	a.stops = append(a.stops, stopHook{name: name, fn: fn})
	a.mu.Unlock()
}

// OnStopWait is OnStop with a wait: stop runs with every hook's fn, at
// once, so that it never waits for a hook registered before it; wait runs
// once all of them have, beside the other hooks' waits, so that they do
// not add up, and must return by a bound of its own. The index lock is
// released after the waits (Drain).
func (a *App) OnStopWait(name string, stop func() int, wait func()) {
	a.mu.Lock()
	a.stops = append(a.stops, stopHook{name, stop, wait})
	a.mu.Unlock()
}

// Stopping says whether the server's stop has begun (Drain): work cut off
// then leaves what takes long for the next start (index.dropStaging), and
// its programs get less time between TERM and KILL.
func (a *App) Stopping() bool { return a.stopping.Load() }

// StopReason is the reason Drain was given ("SIGTERM", "restart"), "" before
// the stop.
func (a *App) StopReason() string {
	r, _ := a.stopReason.Load().(string)
	return r
}

// AddBusy adds a check an automatic update waits on (main.ts:
// setUpdateBusyCheck: an answer streaming, an index job running).
func (a *App) AddBusy(fn func() bool) { a.AddBusyAs("", fn) }

// AddBusyAs is AddBusy with the words Settings, Updates gives for what the
// update waits on while fn is true ("a transfer"); "" is work under way.
func (a *App) AddBusyAs(what string, fn func() bool) {
	a.mu.Lock()
	a.busy = append(a.busy, busyCheck{what, fn})
	a.mu.Unlock()
}

// busyCheck is one check AddBusyAs added.
type busyCheck struct {
	what string
	fn   func() bool
}

// streamWords is what a stream in flight is said as (BusyWith).
const streamWords = "a chat reply"

// Busy reports whether any busy check, or a stream in flight, says so.
func (a *App) Busy() bool {
	if a.streams.Load() > 0 {
		return true
	}
	for _, c := range a.busyChecks() {
		if c.fn() {
			return true
		}
	}
	return false
}

// BusyWith is what an automatic update waits on now, in words, each once,
// in the order the checks were added: empty when Busy is false. Every check
// is asked, so it is read as often as Busy, not more.
func (a *App) BusyWith() []string {
	var out []string
	add := func(w string) {
		if w == "" {
			w = "work under way"
		}
		if !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	if a.streams.Load() > 0 {
		add(streamWords)
	}
	for _, c := range a.busyChecks() {
		if c.fn() {
			add(c.what)
		}
	}
	return out
}

func (a *App) busyChecks() []busyCheck {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]busyCheck(nil), a.busy...)
}

// SetTerminals sets how the open terminals are counted (the terminal
// package): every one open, those in use, where a program runs or the
// Studio cannot tell, and of those the ones it cannot tell (unseen). Read
// when someone who may update asks, never on a timer of its own.
func (a *App) SetTerminals(count func() (open, inUse, unseen int)) {
	a.mu.Lock()
	a.terminals = count
	a.mu.Unlock()
}

// Terminals is the open terminals, everyone's on this server: 0, 0 with no
// terminal package.
func (a *App) Terminals() (open, inUse, unseen int) {
	a.mu.Lock()
	count := a.terminals
	a.mu.Unlock()
	if count == nil {
		return 0, 0, 0
	}
	return count()
}

// Stream counts an answer in flight until the returned function is called;
// stop drains them for up to 20 seconds (main.ts's stop).
func (a *App) Stream() (done func()) {
	a.streams.Add(1)
	var once sync.Once
	return func() { once.Do(func() { a.streams.Add(-1) }) }
}

// StreamsInFlight is how many answers are streaming.
func (a *App) StreamsInFlight() int { return int(a.streams.Load()) }

// Start runs the start hooks, and takes the index lock first where this
// process does index work (GoIndexes) and runs the index hooks only when
// it got it. ctx ends at stop.
func (a *App) Start(ctx context.Context) {
	lockIndex := a.GoIndexes()
	a.mu.Lock()
	a.ctx = ctx
	if a.endEarly != nil {
		context.AfterFunc(ctx, a.endEarly)
	}
	a.started = true
	starts, indexers, others := a.starts, a.indexers, a.others
	a.mu.Unlock()
	if lockIndex && a.Lock.Acquire(ctx, func(m string) { a.Log.Warn(m) }, lockWait) {
		for _, h := range indexers {
			a.spawn(h)
		}
	} else {
		for _, h := range others {
			a.spawn(h)
		}
	}
	for _, h := range starts {
		a.spawn(h)
	}
}

// Drain is main.ts's stop before the listener closes: the stop hooks
// (indexing programs end), then their waits, side by side, and up to grace
// from the stop's start for streams to finish; then the index lock is
// released. It logs as Node does.
func (a *App) Drain(reason string, grace time.Duration) {
	deadline := time.Now().Add(grace)
	a.mu.Lock()
	stops := append([]stopHook(nil), a.stops...)
	a.mu.Unlock()
	// The stage first, before any cut: whoever ends this server reads in
	// it that the stop has begun, and what it waits for.
	var left []string
	for _, s := range stops {
		if s.wait != nil && !slices.Contains(left, stageWord(s.name)) {
			left = append(left, stageWord(s.name))
		}
	}
	if a.streams.Load() > 0 {
		left = append(left, StageStreams)
	}
	a.beginStage(left)
	a.stopReason.Store(reason)
	a.stopping.Store(true)
	a.Log.Info(reason + ": draining in-flight stream(s)")
	guard := func(name string, fn func()) {
		defer func() {
			if p := recover(); p != nil {
				a.Log.Error("stop hook panicked", "hook", name, "panic", p)
			}
		}()
		fn()
	}
	programs := 0
	for _, s := range stops {
		guard(s.name, func() { programs += s.fn() })
	}
	if programs > 0 {
		a.Log.Info(reason+": stopped indexing job(s)", "programs", programs)
	}
	var waits sync.WaitGroup
	word := map[string]int{}
	for _, s := range stops {
		if s.wait != nil {
			word[stageWord(s.name)]++
		}
	}
	var wordMu sync.Mutex
	for _, s := range stops {
		if s.wait != nil {
			waits.Go(func() {
				guard(s.name, s.wait)
				w := stageWord(s.name)
				wordMu.Lock()
				word[w]--
				last := word[w] == 0
				wordMu.Unlock()
				if last {
					a.stageDone(w)
				}
			})
		}
	}
	waits.Wait()
	// GUFI's reads for requests still open, which nothing waits for. After
	// the waits: a write let finish there may read the index.
	if a.Gufi != nil {
		a.Gufi.Stop()
	}
	if a.streams.Load() > 0 {
		a.SetStopStage(StageStreams)
	}
	for a.streams.Load() > 0 && time.Now().Before(deadline) {
		time.Sleep(250 * time.Millisecond)
	}
	a.SetStopStage()
	a.Lock.Release()
}

// Wait waits for the background jobs, up to d, after their context ended.
// It returns the names of those still running then, which it logs.
func (a *App) Wait(d time.Duration) []string {
	done := make(chan struct{})
	go func() { a.jobs.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-time.After(d):
	}
	a.mu.Lock()
	left := make([]string, 0, len(a.running))
	for name := range a.running {
		left = append(left, name)
	}
	a.mu.Unlock()
	sort.Strings(left)
	a.Log.Warn("background jobs still running at exit", "jobs", strings.Join(left, ", "))
	return left
}

// FolderState is whether the shared library's index in use was built with
// its folders' permissions (docs/ACCESS-CONTROL.md), which what is read of
// the library follows.
type FolderState int32

const (
	// FoldersOff: no choice saved, or saved off. Everything as without it.
	FoldersOff FolderState = iota
	// FoldersOn: the index in use is the one built with the permissions.
	FoldersOn
	// FoldersNotKnown: the choice saved, or the tree it names, cannot be
	// read, so it is not known whether the index in use is protected.
	FoldersNotKnown
)

// FolderState is set once, as internal/index starts, from the tree config
// points at; a choice saved takes effect at the next start.
func (a *App) FolderState() FolderState { return FolderState(a.folders.Load()) }

// FolderPermissions reports whether what is read of the shared library
// follows its folders' permissions: true where that is not known, so that
// what asks only this fails closed.
func (a *App) FolderPermissions() bool { return a.FolderState() != FoldersOff }

// SetFolderState is internal/index's, for FolderState.
func (a *App) SetFolderState(s FolderState) { a.folders.Store(int32(s)) }

// FolderInUse is when the shared library's folder permissions came into
// use (config.IndexAccess.InUse), "" where that is not known in this
// process.
func (a *App) FolderInUse() string {
	s, _ := a.folderInUse.Load().(string)
	return s
}

// StartedAt is when this process's App was made, to the millisecond (the
// precision of the times a chat keeps): what internal/index writes as the
// folder permissions' InUse, and the line for a chat where that is not
// known.
func (a *App) StartedAt() time.Time { return a.startedAt }

// SetFolderInUse is internal/index's, for FolderInUse.
func (a *App) SetFolderInUse(at string) { a.folderInUse.Store(at) }

// FolderWait is what FoldersNotKnown waits for, where the setting is on
// and only administrators open the library for now.
type FolderWait int32

const (
	// WaitAdministrator: an administrator decides (the default).
	WaitAdministrator FolderWait = iota
	// WaitChecking: an ordinary start checking the index, which opens it
	// by itself when it is done.
	WaitChecking
	// WaitNextSync: the start's pass could not finish; the next sync that
	// can opens it, and syncs run on their own.
	WaitNextSync
	// WaitSyncByHand: the same where syncs run only when asked.
	WaitSyncByHand
	waitSync // stored for both of the last two
)

// FolderWait reports what FoldersNotKnown waits for now.
func (a *App) FolderWait() FolderWait {
	w := FolderWait(a.wait.Load())
	if w != waitSync {
		return w
	}
	if a.Settings != nil && a.Settings.Effective().SweepIntervalSec > 0 {
		return WaitNextSync
	}
	return WaitSyncByHand
}

// FolderChecking reports whether FoldersNotKnown is only an ordinary start
// checking the index, which opens by itself when it is done.
func (a *App) FolderChecking() bool { return a.FolderWait() == WaitChecking }

// SetFolderChecking is internal/index's: an ordinary start checking, or no
// longer (an administrator decides, unless the state is on by then).
func (a *App) SetFolderChecking(on bool) {
	if on {
		a.wait.Store(int32(WaitChecking))
	} else {
		a.wait.Store(int32(WaitAdministrator))
	}
}

// SetFolderWaitsForSync is internal/index's: the start's pass could not
// finish, and the next sync that can opens the library.
func (a *App) SetFolderWaitsForSync() { a.wait.Store(int32(waitSync)) }
