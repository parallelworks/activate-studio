package transfers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// Staging folders a transfer left. A transfer's staging folder
// (.studio-transfer-<id>) is removed as the transfer ends, and at the next
// start for one a stop cut short; where that fails (the computer did not
// answer then) the folder would stay for good, on a cluster in the
// person's quota. So each is recorded, in INDEX_BASE/transfers/left.json,
// before it is made, and the record goes only once its removal is
// confirmed: the folder is not there any more, whoever removed it.
//
// A record's folder is removed later, by the exact path recorded and only
// through RemoveStaging, which refuses any name that is not a staging
// folder's, and only where the name is this transfer's own: never by a
// pattern, as another Studio or person may be writing to the same place.
// It is tried at the next contact with that location that goes through (a
// listing, a transfer's staging folder made there) and on a slow timer
// with a rest, and only over what is open already (remote.Pool.OverOpen):
// on another computer, over the shared connection or a session kept open,
// never a sign-in of its own; an rclone remote only at a contact.
//
// It is not tried while its transfer waits, runs or is checked, nor where
// the location is gone or its address is not the one the folder was made
// at: such a record goes after leftForget, with one line in the log, and
// nothing is removed. A staging folder left before records were kept has
// none and stays.

var (
	// leftEvery is the timer's step, and a record's first rest after a
	// try that failed; the rest doubles to leftMost.
	leftEvery = 30 * time.Minute
	leftMost  = 12 * time.Hour
	// leftForget is how long a record whose location is gone or moved is
	// kept before it goes.
	leftForget = 30 * 24 * time.Hour
	// leftWait is how long one removal may take.
	leftWait = 2 * time.Minute
	// leftContactRest is how soon a contact with a location tries a
	// record there again.
	leftContactRest = 5 * time.Minute
)

// leftRec is a staging folder a transfer made.
type leftRec struct {
	ID       string `json:"id"` // the transfer's
	Owner    string `json:"owner"`
	Location string `json:"location"` // its id
	Label    string `json:"label"`    // its label as the folder was made
	// Address is where the folder was made (addressOf): nothing is
	// removed at another.
	Address string `json:"address"`
	Path    string `json:"path"`  // relative to the location's root
	Shown   string `json:"shown"` // as named on that computer, to copy
	Made    string `json:"made"`
	Tries   int    `json:"tries,omitempty"`
	// Next: the timer does not try again before.
	Next string `json:"next,omitempty"`
	// Tried: the last try, by the timer or a contact.
	Tried string `json:"tried,omitempty"`
	// Said is what the last try that reached the location was told.
	Said string `json:"said,omitempty"`
	// Moved is since when the location is gone or at another address.
	Moved string `json:"moved,omitempty"`
	// Maybe: the folder could not be made, and whether it is there could
	// not be checked (no answer as it was made).
	Maybe bool `json:"maybe,omitempty"`
}

// Left is a staging folder a finished transfer left on its destination,
// as the page shows it.
type Left struct {
	// Path is the folder as named on that computer, to copy.
	Path     string `json:"path"`
	Location string `json:"location"`
	// Moved: the location was removed or is at another address now, so
	// the Studio removes nothing there.
	Moved bool `json:"moved,omitempty"`
	// Said is what the last try to remove it was told.
	Said string `json:"said,omitempty"`
	// Maybe: it could not be made, and whether it is there could not be
	// checked.
	Maybe bool `json:"maybe,omitempty"`
}

type leftFile struct {
	Left []*leftRec `json:"left"`
}

type leftStore struct {
	mu   sync.Mutex
	file string // "" keeps them in memory only
	log  *slog.Logger
	recs map[string]*leftRec
}

func openLeft(dir string, log *slog.Logger) *leftStore {
	l := &leftStore{log: log, recs: map[string]*leftRec{}}
	if dir == "" {
		return l
	}
	l.file = filepath.Join(dir, "left.json")
	b, err := os.ReadFile(l.file)
	if err != nil {
		return l
	}
	var f leftFile
	if json.Unmarshal(b, &f) != nil {
		log.Warn("transfers: the list of staging folders left could not be read", "file", l.file)
		return l
	}
	for _, r := range f.Left {
		if r != nil && r.ID != "" {
			l.recs[r.ID] = r
		}
	}
	return l
}

// saveLocked writes the records; mu is held.
func (l *leftStore) saveLocked() error {
	if l.file == "" {
		return nil
	}
	f := leftFile{Left: []*leftRec{}}
	for _, r := range l.recs {
		f.Left = append(f.Left, r)
	}
	sort.Slice(f.Left, func(i, j int) bool { return f.Left[i].ID < f.Left[j].ID })
	b, err := json.MarshalIndent(f, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(l.file), 0o700); err != nil {
		return err
	}
	return writeAtomic(l.file, b)
}

// add records r, written before it returns.
func (l *leftStore) add(r leftRec) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.recs[r.ID]; ok {
		return nil
	}
	l.recs[r.ID] = &r
	return l.saveLocked()
}

func (l *leftStore) drop(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.recs[id]; !ok {
		return
	}
	delete(l.recs, id)
	if err := l.saveLocked(); err != nil {
		l.log.Warn("transfers: the list of staging folders left could not be written", "err", err)
	}
}

func (l *leftStore) get(id string) (leftRec, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	r, ok := l.recs[id]
	if !ok {
		return leftRec{}, false
	}
	return *r, true
}

func (l *leftStore) all() []leftRec {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]leftRec, 0, len(l.recs))
	for _, r := range l.recs {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Made < out[j].Made })
	return out
}

func (l *leftStore) update(id string, f func(*leftRec)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	r, ok := l.recs[id]
	if !ok {
		return
	}
	f(r)
	if err := l.saveLocked(); err != nil {
		l.log.Warn("transfers: the list of staging folders left could not be written", "err", err)
	}
}

func (l *leftStore) any(loc string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, r := range l.recs {
		if loc == "" || r.Location == loc {
			return true
		}
	}
	return false
}

// addressOf is where an FS is: its kind, computer and root. A location
// whose FS says another than a record's is not where the folder was made.
func addressOf(fs FS) string {
	switch f := fs.(type) {
	case *LocalFS:
		return "local|" + f.Dir
	case *RemoteFS:
		return "remote|" + f.SiteID + "|" + f.Dir
	case *RcloneFS:
		return "rclone|" + f.Root()
	case nil:
		return ""
	}
	return fs.Where() + "|" + fs.Root()
}

// shownOf is rel under fs's root as that computer names it.
func shownOf(fs FS, rel string) string {
	if l, ok := fs.(*LocalFS); ok {
		return filepath.Join(l.Dir, filepath.FromSlash(rel))
	}
	root := fs.Root()
	if root == "" || root[len(root)-1] == '/' || root[len(root)-1] == ':' {
		return root + rel
	}
	return root + "/" + rel
}

// recordStage records r's staging folder on dst before it is made, or
// before a removal of one made before records were kept.
func (s *Service) recordStage(r *rec, dst *loc) error {
	if r.Stage == "" || dst == nil || dst.fs == nil {
		return nil
	}
	return s.left.add(leftRec{ID: r.ID, Owner: r.Owner, Location: dst.ID, Label: dst.Label, Address: addressOf(dst.fs),
		Path: r.Stage, Shown: shownOf(dst.fs, r.Stage), Made: iso(s.now())})
}

// leftOf is what the page says of a finished transfer's staging folder
// not removed yet; nil for none.
func (s *Service) leftOf(t Transfer) *Left {
	if !finished(t.State) {
		return nil
	}
	r, ok := s.left.get(t.ID)
	if !ok {
		return nil
	}
	return &Left{Path: r.Shown, Location: r.Label, Moved: r.Moved != "", Said: r.Said, Maybe: r.Maybe}
}

// stillHeld is whether a transfer with id may still write in its staging
// folder: it waits, runs or is checked. Nothing resumes a transfer a stop
// cut short (Restore marks it interrupted).
func (s *Service) stillHeld(id string) bool {
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	r, ok := s.store.active[id]
	return ok && !finished(r.State)
}

// findLoc is the location id as the viewer has it, without asking its
// computer: nil where there is none.
func (s *Service) findLoc(ctx context.Context, v Viewer, id string) *loc {
	kind, _, _ := strings.Cut(id, ":")
	for _, l := range s.all(ctx, v, kind) {
		if l.ID == id {
			return l
		}
	}
	return nil
}

func (s *Service) viewerOf(owner string) Viewer {
	if s.viewerFor != nil {
		return s.viewerFor(owner)
	}
	return Viewer{ID: owner, AuthOn: owner != ""}
}

// openOnly is fs as it may be used to remove a folder without a sign-in:
// over a connection open already, whose runner notes when none is
// (notOpen); nil where fs cannot be used that way now. contact: the
// location was just reached, so an rclone remote may be used too.
func openOnly(fs FS, contact bool, notOpen *atomic.Bool) FS {
	if o, ok := fs.(overOpener); ok {
		return o.overOpen(contact, notOpen)
	}
	return nil
}

// overOpener is an FS that may be used without a sign-in of its own.
type overOpener interface {
	overOpen(contact bool, notOpen *atomic.Bool) FS
}

// A folder on this computer needs no connection.
func (l *LocalFS) overOpen(bool, *atomic.Bool) FS { return l }

// A host's folder goes over the shared connection or a session kept open
// (PoolRunner.OpenOnly), never one of its own.
func (r *RemoteFS) overOpen(_ bool, notOpen *atomic.Bool) FS {
	o, ok := r.R.(interface{ OpenOnly(*atomic.Bool) Runner })
	if !ok {
		return nil
	}
	c := *r
	c.R, c.Kept, c.Writer = o.OpenOnly(notOpen), false, nil
	return &c
}

// An rclone remote signs in by itself, with what its configuration keeps:
// only right after a contact with it went through.
func (r *RcloneFS) overOpen(contact bool, _ *atomic.Bool) FS {
	if contact {
		return r
	}
	return nil
}

// sweepLeft tries to remove the staging folders transfers left: at loc
// only, where a contact with it went through (contact), else all whose
// rest is over. One sweep runs at a time.
func (s *Service) sweepLeft(ctx context.Context, loc string, contact bool) {
	if !s.sweeping.CompareAndSwap(false, true) {
		return
	}
	defer s.sweeping.Store(false)
	now := s.now()
	for _, r := range s.left.all() {
		if loc != "" && r.Location != loc {
			continue
		}
		if s.stillHeld(r.ID) {
			continue
		}
		if t, err := time.Parse(time.RFC3339Nano, r.Made); err == nil && now.Sub(t) > KeepFinishedFor {
			// Its transfer is past what the page keeps: nothing shows it
			// any more, so it is not looked for.
			s.left.drop(r.ID)
			s.d.Log.Info("transfers: no longer looking for a staging folder a transfer left, as its transfer is past what is kept; nothing was removed there", "transfer", r.ID, "folder", r.Shown, "location", r.Label)
			continue
		}
		if t, err := time.Parse(time.RFC3339Nano, r.Next); !contact && err == nil && now.Before(t) {
			continue
		}
		if t, err := time.Parse(time.RFC3339Nano, r.Tried); contact && err == nil && now.Sub(t) < leftContactRest {
			continue
		}
		if baseName(r.Path) != stagingPrefix+r.ID {
			continue
		}
		place, moved := s.placeOf(ctx, r)
		if moved {
			s.leftMoved(r, now)
			continue
		}
		if r.Moved != "" {
			s.left.update(r.ID, func(x *leftRec) { x.Moved = "" })
		}
		if place == nil {
			// Not to be told now: it waits.
			continue
		}
		var notOpen atomic.Bool
		fs := openOnly(place, contact, &notOpen)
		if fs == nil {
			continue
		}
		c, cancel := context.WithTimeout(ctx, leftWait)
		err := fs.RemoveStaging(c, r.Path)
		cancel()
		switch {
		case err == nil:
			s.left.drop(r.ID)
			s.d.Log.Info("transfers: removed a staging folder a transfer left", "transfer", r.ID, "folder", r.Shown, "location", r.Label)
		case notOpen.Load():
			// Nothing open there: it waits, and no try is counted.
		default:
			s.left.update(r.ID, func(x *leftRec) {
				x.Tries++
				x.Said = messageOf(err)
				x.Tried = iso(now)
				x.Next = now.Add(leftRest(x.Tries)).UTC().Format(time.RFC3339Nano)
			})
		}
	}
	s.armLeft()
}

// placeOf is where r's folder may be removed: its location's FS as the
// Studio has it now; moved where the location is gone, by a list that
// was read, or is at another address. Neither, where that cannot be told
// now: the record waits.
//
// A cluster is reached by its name with the owner's key, as its location
// is, with no list asked for: the platform lists only the clusters that
// are on, and asking is a call of its own with the person's key. Where
// no session to it is open, the removal finds nothing open and waits.
func (s *Service) placeOf(ctx context.Context, r leftRec) (FS, bool) {
	v := s.viewerOf(r.Owner)
	kind, name, _ := strings.Cut(r.Location, ":")
	if kind == KindCluster {
		if v.Key == "" || s.d.Runner == nil {
			return nil, false
		}
		fs := &RemoteFS{R: s.d.Runner, SiteID: name, KeyText: v.Key, Dir: "/", Name: name}
		if addressOf(fs) != r.Address {
			return nil, false
		}
		return fs, false
	}
	l := s.findLoc(ctx, v, r.Location)
	switch {
	case l == nil:
		// Gone from the list, unless the list was not all read.
		return nil, kind != KindLibrary || s.d.LibrariesRead == nil || s.d.LibrariesRead(v)
	case l.fs == nil:
		// There, and not reachable now (its folder on its host not known,
		// or not read).
		return nil, false
	case addressOf(l.fs) != r.Address:
		return nil, true
	}
	return l.fs, false
}

// leftMoved notes that r's location is gone or at another address, and
// lets the record go once that has lasted leftForget.
func (s *Service) leftMoved(r leftRec, now time.Time) {
	if r.Moved == "" {
		s.left.update(r.ID, func(x *leftRec) { x.Moved = iso(now) })
		return
	}
	if t, err := time.Parse(time.RFC3339Nano, r.Moved); err == nil && now.Sub(t) >= leftForget {
		s.left.drop(r.ID)
		s.d.Log.Info("transfers: no longer looking for a staging folder a transfer left, as its location was removed or changed; nothing was removed there", "transfer", r.ID, "folder", r.Shown, "location", r.Label)
	}
}

func leftRest(tries int) time.Duration {
	d := leftEvery
	for i := 1; i < tries && d < leftMost; i++ {
		d *= 2
	}
	return min(d, leftMost)
}

// armLeft sets the timer for the next sweep while there are records and
// the server is not stopping.
func (s *Service) armLeft() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.leftTimer != nil || s.stopped || !s.left.any("") {
		return
	}
	s.leftTimer = time.AfterFunc(leftEvery, func() {
		s.mu.Lock()
		s.leftTimer = nil
		s.mu.Unlock()
		s.sweepLeft(context.Background(), "", false)
	})
}

// madeNothing is a failure to make a folder that the other side answered:
// it made none (the helper's or the SFTP server's refusal, rclone's
// message). A failure with no answer (ssh's end, a time-out, a lost
// connection) is not one: the folder may be there.
type madeNothing struct{ err error }

func (m madeNothing) Error() string { return m.err.Error() }
func (m madeNothing) Unwrap() error { return m.err }

// notMade follows a staging folder that could not be made (err). Where
// the other side answered that it made none (madeNothing), nothing was
// made: the record goes, with no removal. Else (ssh's end, a time-out, a
// lost connection, or where that cannot be told) the connection may have
// been lost as it was made: its removal is tried only over what is open,
// as the Studio's own work is, never over a new connection, and where
// that does not confirm it gone the record stays, marked as maybe there.
func (s *Service) notMade(ctx context.Context, r *rec, dst *loc, err error) {
	var said madeNothing
	if errors.As(err, &said) {
		s.left.drop(r.ID)
		return
	}
	if _, ok := s.left.get(r.ID); !ok || dst == nil || dst.fs == nil {
		return
	}
	var notOpen atomic.Bool
	if fs := openOnly(dst.fs, false, &notOpen); fs != nil {
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), leftWait)
		err := fs.RemoveStaging(c, r.Stage)
		cancel()
		if err == nil {
			s.left.drop(r.ID)
			return
		}
	}
	s.left.update(r.ID, func(x *leftRec) { x.Maybe = true })
	s.armLeft()
}

// contactLeft is a contact with location loc that went through: its
// staging folders left are tried, apart from the request.
func (s *Service) contactLeft(ctx context.Context, loc string) {
	if !s.left.any(loc) {
		return
	}
	go s.sweepLeft(context.WithoutCancel(ctx), loc, true)
}

// openOnlyRunner is PoolRunner over what is open only (remote.Pool.
// OverOpen): it never signs in, and notes in notOpen a call that found
// nothing open.
type openOnlyRunner struct {
	p       *remote.Pool
	notOpen *atomic.Bool
}

// OpenOnly is the runner over what is open only.
func (p PoolRunner) OpenOnly(notOpen *atomic.Bool) Runner {
	return openOnlyRunner{p: p.P, notOpen: notOpen}
}

func (o openOnlyRunner) note(err error) error {
	if errors.Is(err, remote.ErrNotOpen) {
		o.notOpen.Store(true)
	}
	return err
}

func (o openOnlyRunner) RunOnce(ctx context.Context, site, key string, argv []string, timeout time.Duration, input io.Reader) (remote.Result, error) {
	res, err := o.p.OverOpen(ctx, site, key, argv, timeout, input)
	return res, o.note(err)
}

func (o openOnlyRunner) Command(site, key string, argv []string) (Cmd, error) {
	return nil, o.note(remote.ErrNotOpen)
}

func (o openOnlyRunner) Subsystem(site, key, name string) (Cmd, error) {
	c, err := o.p.SubsystemOverOpen(site, name)
	if err != nil {
		return nil, o.note(err)
	}
	return &execCmd{remote.Hold(c)}, nil
}
