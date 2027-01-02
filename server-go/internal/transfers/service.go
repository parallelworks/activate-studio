package transfers

import (
	"context"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
)

// Viewer is who asks: the signed-in user, or the one user of a Studio with
// sign-in off. Every location, plan and transfer is resolved for a viewer,
// and with sign-in on a viewer sees and acts on their own transfers only.
type Viewer struct {
	// ID is the user's id; "" with sign-in off.
	ID string
	// Account is who the app log names for a change the viewer makes to
	// the main library (mainlib.Account); not stored.
	Account string
	// AuthOn: people sign in to this Studio.
	AuthOn bool
	// Key is the platform key clusters are reached with: the viewer's own,
	// or with sign-in off the deployment's; "" for none. Never stored.
	Key string
	// MainReadOnly is why the viewer may not change the main library
	// (mainlib): on a Studio with sign-in, everyone but its administrators.
	MainReadOnly string
	// MainAddOnly: the viewer may add new files and folders to the main
	// library though not change it (mainlib.Access): a transfer copies into
	// it, never over what is there, and moves nothing out of it.
	MainAddOnly bool
	// User is the person signed in, as the request had them, for the words
	// of a refusal (kb.LocalKeeper); nil where only the id is known.
	User *auth.User
}

// who is the person, as kb takes them: the one signed in, or by id alone.
func (v Viewer) who() *auth.User {
	switch {
	case v.User != nil:
		return v.User
	case v.ID != "":
		return &auth.User{ID: v.ID}
	}
	return nil
}

// owner is the id a transfer is kept under.
func (v Viewer) owner() string {
	if !v.AuthOn {
		return ""
	}
	return v.ID
}

// LibraryLoc is a library as transfers see it: where its files are.
type LibraryLoc struct {
	ID, Label string
	// Writable: a transfer may copy into the library and move out of it.
	// It follows who reaches the files (libraryWritable), not whether
	// Studio edits the library's index; the file system's permissions
	// decide the rest, checked before a plan is offered.
	Writable bool
	// ReadOnly is why a library whose files are reachable is not writable,
	// for the location's Detail; "" otherwise.
	ReadOnly string
	// AddOnly: the library takes new files only (Location.AddOnly).
	AddOnly bool
	// Indexed: the library has an index, so it is searchable. The
	// location's Indexed shows it.
	Indexed bool
	// Reindexed: Studio updates the index after a transfer here: a landing
	// re-indexes the paths it wrote, and a move out drops the originals
	// from the index (Index). Only the main library is. A Reindexed library
	// is also Indexed.
	Reindexed bool
	// Refresh is when the index of a library that is not Reindexed shows a
	// transfer's change, finishing "The index of <label> shows this
	// change ..."; "" says "after its next refresh".
	Refresh string
	// FS is where its files are, nil when Studio cannot reach them (Why).
	FS  FS
	Why string
	// Keep is why a transfer may not take rel out of the library, or
	// delete in it, when own, rel itself, and otherwise what is in rel
	// that its source does not have (kb.LocalKeep); nil, and none.
	Keep func(rel string, own bool) string
	// Lands is why nothing may land at rel in the library now, "" where it
	// may: a folder in it that a sync keeps, found another than the one
	// indexed (libraries.Registry.HeldWhyAt); nil, and none.
	Lands func(rel string) string
	// Space is the index root of a person's space, a library written as
	// the viewer (their My library, or a folder shared with them for
	// writing); "" for any other library. A transfer that changes a space
	// queues its index build (Deps.SpaceChanged), and one that writes in
	// it first checks the key reaches the account the space was made for
	// (Deps.SpaceAccount).
	Space string
	// Personal: it is in nobody else's list (libraries.Library.Personal).
	Personal bool
	// Site and Folder are where its files are, as far as Studio knows,
	// whether or not it reaches them: the ssh site of their host ("" when
	// not known or not an ssh host) and the folder there ("" when not
	// known). They prefill a saved location for them (Location.Suggest).
	Site, Folder string
}

// Index is the index work around a transfer: the paths a transfer wrote in
// a library, and the originals a move removed from one.
type Index interface {
	Landed(ctx context.Context, libID string, files []string)
	Removed(ctx context.Context, libID string, files, dirs []string)
}

// Deps are what the service reaches outside itself. Of fills them from the
// App; tests fill them by hand.
type Deps struct {
	IndexBase string
	Getenv    func(string) string
	Log       *slog.Logger
	// Runner reaches hosts (the shared ssh pool).
	Runner Runner
	// Shell is how rsync reaches a host; nil: no rsync over ssh.
	Shell func(site, key string) (argv, env []string, err error)
	// Libraries are the viewer's libraries.
	Libraries func(ctx context.Context, v Viewer) []LibraryLoc
	// LibrariesRead is whether every list Libraries reads for the viewer
	// was read; nil: they always are. A library missing from lists not
	// read may still be there.
	LibrariesRead func(v Viewer) bool
	// Machine is the user@host an ssh site lands on, as ssh -G resolves
	// it (cached by the pool); "" when it is not ssh or ssh cannot say.
	Machine func(site string) string
	// Clusters are the viewer's active clusters, by name.
	Clusters func(ctx context.Context, v Viewer) ([]string, error)
	Settings SettingsStore
	Index    Index
	// Conduit is the CONDUIT service caller; nil: none.
	Conduit ConduitCaller
	// SpaceChanged queues the index build of a space (LibraryLoc.Space)
	// after a transfer changed its files; nil: nothing is queued.
	SpaceChanged func(v Viewer, indexRoot string)
	// SpaceAccount refuses a viewer whose key reaches another account
	// than the one the space was made for; nil: no check.
	SpaceAccount func(ctx context.Context, v Viewer, indexRoot string) error
	// Home is this computer's home folder, for Downloads, Desktop and
	// Documents; "" leaves them out.
	Home string
}

// Service is transfers for one server.
type Service struct {
	// FoldersOn reports whether the shared library follows its folders'
	// permissions (internal/foldergate); nil for never.
	FoldersOn func() bool
	d         Deps
	store     *store
	movers    []Mover

	mu        sync.Mutex
	plans     map[string]*planRec
	listeners []func(Transfer)
	homes     map[string]homeEntry
	clusters  map[string]clusterEntry
	// asks is the list's asks of locations on other computers, by id.
	asks map[string]*asking
	// askWait is how long one ask of a location on another computer waits
	// (probeWait; shorter in tests).
	askWait time.Duration
	slots   chan struct{}
	runs    map[string]*run
	now     func() time.Time
	// viewerFor is the viewer a transfer's owner acts as with no request
	// (clearing staging after a restart); nil: the owner without a key.
	viewerFor func(owner string) Viewer
	rc        *rcloneState
	// left is the staging folders transfers left (left.go); sweeping is a
	// sweep of them under way, leftTimer the next, stopped the server
	// stopping.
	left      *leftStore
	sweeping  atomic.Bool
	leftTimer *time.Timer
	stopped   bool
	// settingsMu makes each change to the section one read, check and
	// write: AddSavedLocation and SaveSettings both hold it, so an add
	// cannot fall between a PUT's revision check and its write.
	settingsMu sync.Mutex
}

type homeEntry struct {
	at   time.Time
	home string
	err  error
}

type clusterEntry struct {
	at    time.Time
	names []string
	err   error
}

// New is a service over deps, its job list read from INDEX_BASE.
func New(d Deps) *Service {
	if d.Getenv == nil {
		d.Getenv = os.Getenv
	}
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	if d.Settings == nil {
		d.Settings = &MemorySettings{}
	}
	if d.Index == nil {
		d.Index = noIndex{}
	}
	s := &Service{d: d, plans: map[string]*planRec{}, homes: map[string]homeEntry{}, clusters: map[string]clusterEntry{}, asks: map[string]*asking{}, askWait: probeWait,
		slots: make(chan struct{}, 3), runs: map[string]*run{}, now: time.Now,
		rc: &rcloneState{remotes: map[string]rcloneRemotesEntry{}, features: map[string]rcloneFeaturesEntry{}}}
	s.store = openStore(d.IndexBase, d.Log)
	s.store.settleLater = func(rs []*rec) { go s.settle(context.Background(), rs) }
	s.left = openLeft(s.store.dir, d.Log)
	s.armLeft()
	s.movers = []Mover{newConduitMover(s), newRsyncMover(s), newRcloneMover(s), newCopyMover(s)}
	return s
}

type noIndex struct{}

func (noIndex) Landed(context.Context, string, []string)            {}
func (noIndex) Removed(context.Context, string, []string, []string) {}

// OnEnd calls fn with each transfer as it ends (succeeded, failed,
// cancelled or interrupted), once, on its own goroutine; the chat uses it
// for a note in the conversation that started the transfer.
func (s *Service) OnEnd(fn func(Transfer)) {
	s.mu.Lock()
	s.listeners = append(s.listeners, fn)
	s.mu.Unlock()
}

func (s *Service) ended(t Transfer) {
	s.mu.Lock()
	ls := append([]func(Transfer){}, s.listeners...)
	s.mu.Unlock()
	for _, fn := range ls {
		go fn(t)
	}
}
