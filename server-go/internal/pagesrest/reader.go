// Package pagesrest reads the remaining pages of scanned documents read in
// part (extract.ReadRest), when a person asks: one file at a time for the
// whole Studio, however many people sign in to it, in the background and
// at a low priority.
//
// A file is asked for by its button (the viewer), by the assistant's tool,
// or by being attached in a chat, which goes first. The reader reads a
// batch of pages, writes the entry, and lets the file's folder be indexed
// again (at most once a minute a folder), then takes the file that comes
// first now. It waits while the computer runs on its battery and while
// the file's library builds, and says so. What is asked is kept, so the
// Studio stopping, an update or the computer asleep only lose the batch
// that was being read; nothing starts that nobody asked for.
package pagesrest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// Priority orders what is asked: a file attached in a chat first, then a
// person's file (its button, the tool), then a library's files.
type Priority int

const (
	Attached Priority = iota
	OneFile
	Library
)

// Place is a library's file, with what the reader asks of the library.
type Place struct {
	// Rest reads one batch of the file's remaining pages (in the
	// extraction child, with the library's settings).
	Rest func(ctx context.Context, o extract.RestOptions) (extract.RestResult, error)
	// Busy says whether the library's passes run (a build, a sync, an
	// index job), while which the reader waits.
	Busy func() bool
	// Reindex indexes again the folder of the file rel, so that the pages
	// added are found by their words.
	Reindex func(ctx context.Context, rel string) error
	// Folder is the key of rel's folder for "once a minute".
	Folder string
	// Said is why a batch failed in a person's words, "" where the
	// place does not know (saidOf).
	Said func(error) string
}

// Places finds a library's file; an error where the library is not known
// here, or has no extraction cache.
type Places func(library, rel string) (Place, error)

// Ask is a file asked for.
type Ask struct {
	Library string   `json:"library"`
	Path    string   `json:"path"`
	By      string   `json:"by,omitempty"`   // who asked
	Chat    string   `json:"chat,omitempty"` // the chat it was asked in
	Why     Priority `json:"priority"`
	// Failed also reads the pages that failed before: a person's press.
	Failed bool `json:"failed,omitempty"`
	// Read is how many pages were read for this ask.
	Read int `json:"read,omitempty"`
	// Tried are the pages this press read that failed: not read twice.
	// Retried are those of them that had failed before it.
	Tried   []int     `json:"tried,omitempty"`
	Retried []int     `json:"retried,omitempty"`
	At      time.Time `json:"at"`
}

func (a Ask) key() string { return a.Library + "\x00" + a.Path }

// Options are a Reader's.
type Options struct {
	// State is the file the asks and the pace are kept in, in IndexBase.
	State, IndexBase string
	// Places finds a file.
	Places Places
	// OnBattery says whether the computer runs on its battery, looked at
	// every BatteryEvery while a batch runs (5 s where 0).
	OnBattery    func() bool
	BatteryEvery time.Duration
	// Log is told what the reader does.
	Log func(format string, args ...any)
	// OnEnd tells the chat a file was asked from how its ask ended, and
	// calls done once the note is there or needs none; false where nobody
	// takes it yet. Until done, it is told again after each ask ends and
	// when the reader starts, so a restart loses none.
	OnEnd func(e Ending, done func()) bool
	// IndexEvery is the least time between two indexings of one folder
	// (a minute where 0); Wait how long the reader waits before it looks
	// again at a pause (30 s where 0).
	IndexEvery, Wait time.Duration
	// Batch is how many pages a batch reads (extract.RestBatch where 0).
	Batch int
}

// Reader reads what is asked, one file at a time.
type Reader struct {
	o    Options
	mu   sync.Mutex
	asks []Ask
	// now is the file being read, its pages left and read so far, and
	// why the reader waits ("" while it reads).
	now     *Ask
	left    int
	read    int
	waiting string
	cancel  context.CancelFunc
	pace    Pace
	wake    chan struct{}
	// folders: when each was last indexed, and those due.
	indexed map[string]time.Time
	due     map[string]dueIndex
	// tries counts the batches of the file being read that ended with no
	// answer, in a row.
	tries int
	ended []Ending
	file  unread.Kept
	// telling are the endings OnEnd has and has not done with; noted
	// counts the notes OnEnd was done with, by chat and person, since the
	// Studio started.
	telling map[string]bool
	noted   map[string]int
}

// Ending is how an ask ended, kept for the viewer to say.
type Ending struct {
	Library string    `json:"library"`
	Path    string    `json:"path"`
	Why     string    `json:"why"`
	At      time.Time `json:"at"`
	// Failed is how many pages are left that could not be read, and Again
	// how many of them had failed before and failed again when a press
	// tried them.
	Failed int `json:"failed,omitempty"`
	Again  int `json:"again,omitempty"`
	// Chat and By are the chat and the person of an ask from a chat; Read
	// is how many pages it read; Noted: its note is in the chat.
	Chat  string `json:"chat,omitempty"`
	By    string `json:"by,omitempty"`
	Read  int    `json:"read,omitempty"`
	Noted bool   `json:"noted,omitempty"`
}

func (e Ending) key() string {
	return e.Library + "\x00" + e.Path + "\x00" + e.At.Format(time.RFC3339Nano)
}

// The ways an ask ends.
const (
	EndedWhole       = "read to the end"
	EndedFailedPages = "read, but for pages that could not be read"
	EndedChanged     = "the file changed since it was read; the next build reads it again"
	EndedText        = "the text reached the most the Studio keeps of a file"
	EndedFailed      = "could not be read"
	EndedGone        = "its library or file is no longer here"
	EndedNoProgress  = "nothing more of it could be read"
	// EndedStopped is kept only for an ask from a chat, for its note.
	EndedStopped = "stopped"
)

// keptEndings is how many endings are kept.
const keptEndings = 50

// mostTries is how many batches in a row may end with no answer before
// the ask ends.
const mostTries = 3

type dueIndex struct {
	place Place
	rel   string
}

// Pace is how long a page takes here: what the time said comes from.
type Pace struct {
	Pages   int     `json:"pages"`
	Seconds float64 `json:"seconds"`
}

// PerPage is the seconds a page takes, 0 before any page was read.
func (p Pace) PerPage() float64 {
	if p.Pages == 0 {
		return 0
	}
	return p.Seconds / float64(p.Pages)
}

// paceWindow is how many pages the pace remembers: the latest count most.
const paceWindow = 200

func (p *Pace) add(pages int, took time.Duration) {
	if pages <= 0 {
		return
	}
	p.Pages += pages
	p.Seconds += took.Seconds()
	if p.Pages > paceWindow {
		p.Seconds *= float64(paceWindow) / float64(p.Pages)
		p.Pages = paceWindow
	}
}

type state struct {
	Asks  []Ask    `json:"asks"`
	Pace  Pace     `json:"pace"`
	Ended []Ending `json:"ended,omitempty"`
}

// New is a Reader of o, with the asks kept in o.State.
func New(o Options) *Reader {
	if o.IndexEvery <= 0 {
		o.IndexEvery = time.Minute
	}
	if o.Wait <= 0 {
		o.Wait = 30 * time.Second
	}
	if o.Log == nil {
		o.Log = func(string, ...any) {}
	}
	if o.OnBattery == nil {
		o.OnBattery = func() bool { return false }
	}
	if o.BatteryEvery <= 0 {
		o.BatteryEvery = 5 * time.Second
	}
	r := &Reader{o: o, wake: make(chan struct{}, 1), indexed: map[string]time.Time{}, due: map[string]dueIndex{}, telling: map[string]bool{}, noted: map[string]int{}}
	// A file that cannot be read, or is damaged, is not written over: it
	// is read again before each write, and one damaged is moved aside
	// with a notice (internal/unread) before the first.
	r.file = unread.Kept{IndexBase: o.IndexBase, File: o.State, Kind: func(b []byte) bool { return json.Unmarshal(b, new(state)) == nil }}
	if o.State != "" {
		r.takeLocked(r.file.Load())
	}
	return r
}

// MostWaiting is how many files of one chat may wait or be read at once:
// a model asked about a library must not queue it file by file.
const MostWaiting = 3

// ErrTooMany is Add's answer past MostWaiting files of one chat.
var ErrTooMany = errors.New("too many files of this chat are waiting")

// Add asks for a file: it is read after those that come before it (an
// attached file before a person's, a person's before a library's, then in
// the order asked). A file asked again takes the higher priority.
func (r *Reader) Add(a Ask) error {
	if a.At.IsZero() {
		a.At = time.Now()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if i := slices.IndexFunc(r.asks, func(b Ask) bool { return b.key() == a.key() }); i >= 0 {
		b := &r.asks[i]
		b.Why = min(b.Why, a.Why)
		if a.Failed {
			// A new press tries every failed page again.
			b.Failed, b.Tried, b.Retried = true, nil, nil
		}
		if b.Chat == "" {
			b.Chat, b.By = a.Chat, a.By
		}
		r.saveLocked()
		r.poke()
		return nil
	}
	if a.Chat != "" {
		n := 0
		for _, b := range r.asks {
			if b.Chat == a.Chat {
				n++
			}
		}
		if n >= MostWaiting {
			return ErrTooMany
		}
	}
	r.asks = append(r.asks, a)
	r.saveLocked()
	r.poke()
	return nil
}

// Stop takes a file out: what was read stays, and its record says what is
// left. The batch being read is not written.
func (r *Reader) Stop(library, path string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	k := Ask{Library: library, Path: path}.key()
	i := slices.IndexFunc(r.asks, func(b Ask) bool { return b.key() == k })
	if i < 0 {
		return false
	}
	a := r.asks[i]
	r.asks = slices.Delete(r.asks, i, i+1)
	if r.now != nil && r.now.key() == k && r.cancel != nil {
		r.cancel()
	}
	if a.Chat != "" {
		r.endedLocked(a, EndedStopped, 0, 0)
		r.poke()
	}
	r.saveLocked()
	return true
}

// StopLibrary takes out every file of a library asked as the library's.
func (r *Reader) StopLibrary(library string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	r.asks = slices.DeleteFunc(r.asks, func(b Ask) bool {
		if b.Library == library && b.Why == Library {
			n++
			if r.now != nil && r.now.key() == b.key() && r.cancel != nil {
				r.cancel()
			}
			return true
		}
		return false
	})
	r.saveLocked()
	return n
}

// Status is what the reader does, for the viewer and the chat.
type Status struct {
	// Now is the file being read, with its pages left and read so far.
	Now  *Ask `json:"now,omitempty"`
	Left int  `json:"left,omitempty"`
	Read int  `json:"read,omitempty"`
	// Waiting says why the reader waits: "battery", "building", "".
	Waiting string `json:"waiting,omitempty"`
	Asks    []Ask  `json:"asks"`
	// SecondsPerPage is this computer's pace, 0 before any page.
	SecondsPerPage float64 `json:"secondsPerPage"`
}

// Status is what the reader does now.
func (r *Reader) Status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.againLocked()
	s := Status{Left: r.left, Read: r.read, Waiting: r.waiting, Asks: slices.Clone(r.order()), SecondsPerPage: r.pace.PerPage()}
	if r.now != nil {
		now := *r.now
		s.Now = &now
	}
	if s.Asks == nil {
		s.Asks = []Ask{}
	}
	return s
}

// Of is the ask for a file, and whether it is the one being read.
func (r *Reader) Of(library, path string) (a Ask, reading, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	k := Ask{Library: library, Path: path}.key()
	for _, b := range r.asks {
		if b.key() == k {
			return b, r.now != nil && r.now.key() == k, true
		}
	}
	return Ask{}, false, false
}

// OfChat is how many files of a chat wait or are read.
func (r *Reader) OfChat(chat string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, b := range r.asks {
		if b.Chat == chat {
			n++
		}
	}
	return n
}

// order is the asks in the order they are read.
func (r *Reader) order() []Ask {
	out := slices.Clone(r.asks)
	slices.SortStableFunc(out, func(a, b Ask) int {
		if a.Why != b.Why {
			return int(a.Why) - int(b.Why)
		}
		return a.At.Compare(b.At)
	})
	return out
}

func (r *Reader) poke() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func (r *Reader) saveLocked() {
	if r.o.State == "" {
		return
	}
	got, err := r.file.Before()
	if err != nil {
		// Kept in memory; written once the file reads again.
		r.o.Log("the remaining pages: what is asked is not saved: %v", err)
		return
	}
	if got != nil {
		r.takeLocked(got)
	}
	b, err := json.MarshalIndent(state{Asks: r.asks, Pace: r.pace, Ended: r.ended}, "", "  ")
	if err != nil {
		return
	}
	dir := filepath.Dir(r.o.State)
	os.MkdirAll(dir, posixaccess.OwnDir(0o700))
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(r.o.State)+".*")
	if err != nil {
		return
	}
	_, err = tmp.Write(append(b, '\n'))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), r.o.State)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
}

// takeLocked takes what the file holds beside what is in memory: the asks
// and endings memory does not have, and the pace where memory has none.
func (r *Reader) takeLocked(b []byte) {
	var s state
	if b == nil || json.Unmarshal(b, &s) != nil {
		return
	}
	for _, a := range s.Asks {
		if !slices.ContainsFunc(r.asks, func(m Ask) bool { return m.key() == a.key() }) {
			r.asks = append(r.asks, a)
		}
	}
	for _, e := range s.Ended {
		if !slices.ContainsFunc(r.ended, func(m Ending) bool { return m.Library == e.Library && m.Path == e.Path }) {
			r.ended = append(r.ended, e)
		}
	}
	if r.pace.Pages == 0 {
		r.pace = s.Pace
	}
}

// again takes in the file where it could not be read before and reads
// now.
func (r *Reader) againLocked() {
	if b, ok := r.file.Again(); ok {
		r.takeLocked(b)
	}
}

// Run reads what is asked until ctx ends.
func (r *Reader) Run(ctx context.Context) {
	for ctx.Err() == nil {
		r.tell()
		r.indexDue(ctx)
		a, ok := r.next()
		if !ok {
			r.sleep(ctx, r.untilDue())
			continue
		}
		if r.o.OnBattery() {
			r.wait("battery")
			r.sleep(ctx, r.o.Wait)
			continue
		}
		place, err := r.o.Places(a.Library, a.Path)
		if err != nil {
			r.o.Log("the remaining pages of %s: %v", a.Path, err)
			r.end(a, EndedGone, 0, 0)
			continue
		}
		if place.Busy != nil && place.Busy() {
			r.wait("building")
			r.sleep(ctx, r.o.Wait)
			continue
		}
		r.batch(ctx, a, place)
	}
}

// next is the file that comes first.
func (r *Reader) next() (Ask, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.againLocked()
	o := r.order()
	if len(o) == 0 {
		r.now, r.waiting = nil, ""
		return Ask{}, false
	}
	return o[0], true
}

func (r *Reader) wait(why string) {
	r.mu.Lock()
	r.waiting = why
	r.mu.Unlock()
}

func (r *Reader) sleep(ctx context.Context, d time.Duration) {
	if d <= 0 {
		d = r.o.Wait
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-r.wake:
	case <-t.C:
	}
}

// batch reads one batch of a's pages.
func (r *Reader) batch(ctx context.Context, a Ask, place Place) {
	bctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r.mu.Lock()
	// Stopped, or asked again, since next took it (while Places and Busy
	// were asked): only a file still asked is read, as it is asked now.
	i := slices.IndexFunc(r.asks, func(b Ask) bool { return b.key() == a.key() })
	if i < 0 {
		r.mu.Unlock()
		return
	}
	a = r.asks[i]
	if r.now == nil || r.now.key() != a.key() {
		r.read, r.tries = 0, 0
	}
	now := a
	r.now, r.waiting, r.cancel = &now, "", cancel
	r.mu.Unlock()
	// The battery or the library's passes, once begun, stop the batch:
	// it is read again from its first page when they end.
	go r.watch(bctx, cancel, place)
	res, err := place.Rest(bctx, extract.RestOptions{Failed: a.Failed, Tried: a.Tried, Batch: r.o.Batch})
	r.mu.Lock()
	r.cancel = nil
	if i := slices.IndexFunc(r.asks, func(b Ask) bool { return b.key() == a.key() }); i >= 0 {
		r.asks[i].Read += res.Read
		r.asks[i].Tried = append(r.asks[i].Tried, res.FailedNow...)
		r.asks[i].Retried = append(r.asks[i].Retried, res.Retried...)
	}
	r.pace.add(res.Read, res.OCRTime)
	r.read += res.Read
	r.left = res.Left
	r.mu.Unlock()
	if res.Written {
		r.indexLater(place, a.Path)
	}
	switch {
	case ctx.Err() != nil:
		return
	case errors.Is(err, context.Canceled):
		// Stopped, or paused: a file still asked is read again.
		return
	case errors.Is(err, extract.ErrRestStale):
		r.end(a, EndedChanged, 0, 0)
	case errors.Is(err, extract.ErrRestNoProgress):
		// The same pages would be asked for ever: the reader stops.
		r.o.Log("the remaining pages of %s: %s (%s)", a.Path, EndedNoProgress, said(res.Pages))
		r.end(a, EndedNoProgress, 0, 0)
	case err != nil && !res.Written:
		r.mu.Lock()
		r.tries++
		tries := r.tries
		r.mu.Unlock()
		// The whole error to the log; on the page, ours (saidOf), as an
		// error can name a folder of this computer.
		r.o.Log("the remaining pages of %s: %v", a.Path, err)
		if tries >= mostTries {
			why := EndedFailed
			if s := saidOf(err, place); s != "" {
				why += ": " + s
			}
			r.end(a, why, 0, 0)
		} else {
			r.sleep(ctx, r.o.Wait)
		}
	case res.Whole() || !res.Written:
		e := endingOf(res.Pages, append(slices.Clone(a.Retried), res.Retried...))
		r.o.Log("the remaining pages of %s: %s (%s)", a.Path, e.Why, said(res.Pages))
		r.end(a, e.Why, e.Failed, e.Again)
	default:
		r.mu.Lock()
		r.tries = 0
		r.saveLocked()
		r.mu.Unlock()
	}
}

// endingOf is how the reading of a ends with nothing left to read: the
// text limit's pages left, or pages that failed (again, on a press), or
// none.
func endingOf(rec pagesread.Record, retried []int) Ending {
	var e Ending
	text := false
	for _, s := range rec.NotRead {
		switch s.Why {
		case pagesread.Failed:
			e.Failed += s.Last - s.First + 1
			for p := s.First; p <= s.Last; p++ {
				if slices.Contains(retried, p) {
					e.Again++
				}
			}
		case pagesread.TextLimit:
			text = true
		}
	}
	for _, c := range rec.Counted {
		switch c.Why {
		case pagesread.Failed:
			e.Failed += c.N
		case pagesread.TextLimit:
			text = true
		}
	}
	switch {
	case text:
		e.Why = EndedText
	case e.Failed > 0:
		e.Why = EndedFailedPages
	default:
		e.Why = EndedWhole
	}
	return e
}

func said(rec pagesread.Record) string {
	if rec.Partial() {
		return rec.NotReadSaid() + " left"
	}
	return "whole"
}

// watch ends a batch when the computer goes on its battery or the
// library's passes begin. The battery is looked at every BatteryEvery.
func (r *Reader) watch(ctx context.Context, cancel context.CancelFunc, place Place) {
	t := time.NewTicker(min(r.o.Wait, 5*time.Second))
	defer t.Stop()
	looked := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			battery := false
			if now.Sub(looked) >= r.o.BatteryEvery {
				looked, battery = now, r.o.OnBattery()
			}
			if battery || (place.Busy != nil && place.Busy()) {
				cancel()
				return
			}
		}
	}
}

// saidOf is why a batch failed in a person's words, "" where it is not
// known: never the error itself, which can name a folder of this computer.
func saidOf(err error, place Place) string {
	if place.Said != nil {
		if s := place.Said(err); s != "" {
			return s
		}
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "the file is no longer there"
	case errors.Is(err, fs.ErrPermission):
		return "the Studio may not open the file"
	case errors.Is(err, context.DeadlineExceeded):
		return "it took too long"
	}
	return ""
}

// end takes a out, with why it ended.
func (r *Reader) end(a Ask, why string, failed, again int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if i := slices.IndexFunc(r.asks, func(b Ask) bool { return b.key() == a.key() }); i >= 0 {
		a = r.asks[i]
	}
	r.asks = slices.DeleteFunc(r.asks, func(b Ask) bool { return b.key() == a.key() })
	if r.now != nil && r.now.key() == a.key() {
		r.now, r.left, r.read, r.tries = nil, 0, 0, 0
	}
	r.endedLocked(a, why, failed, again)
	r.saveLocked()
}

// endedLocked keeps how a ended, the last of its file.
func (r *Reader) endedLocked(a Ask, why string, failed, again int) {
	r.ended = slices.DeleteFunc(r.ended, func(e Ending) bool { return e.Library == a.Library && e.Path == a.Path && (e.Noted || e.Chat == "") })
	r.ended = append(r.ended, Ending{Library: a.Library, Path: a.Path, Why: why, At: time.Now(), Failed: failed, Again: again, Chat: a.Chat, By: a.By, Read: a.Read})
	if n := len(r.ended); n > keptEndings {
		r.ended = slices.Clone(r.ended[n-keptEndings:])
	}
}

// tell gives OnEnd the endings of asks from a chat whose note is not
// there yet, once at a time; each is marked noted when OnEnd is done.
func (r *Reader) tell() {
	if r.o.OnEnd == nil {
		return
	}
	r.mu.Lock()
	var due []Ending
	for _, e := range r.ended {
		if e.Chat != "" && !e.Noted && !r.telling[e.key()] {
			r.telling[e.key()] = true
			due = append(due, e)
		}
	}
	r.mu.Unlock()
	for _, e := range due {
		k := e.key()
		done := func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			delete(r.telling, k)
			if i := slices.IndexFunc(r.ended, func(x Ending) bool { return x.key() == k }); i >= 0 && !r.ended[i].Noted {
				r.ended[i].Noted = true
				r.noted[r.ended[i].Chat+"\x00"+r.ended[i].By]++
				r.saveLocked()
			}
		}
		if !r.o.OnEnd(e, sync.OnceFunc(done)) {
			r.mu.Lock()
			delete(r.telling, k)
			r.mu.Unlock()
		}
	}
}

// NotedIn is how many notes of endings asked by by were written in chat
// since the Studio started: a number that only rises, after the note is
// there.
func (r *Reader) NotedIn(chat, by string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.noted[chat+"\x00"+by]
}

// EndedOf is how a file's last ask ended, where it is kept.
func (r *Reader) EndedOf(library, path string) (Ending, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	// The last: an ask from a chat keeps its ending until its note is
	// there, beside a later one of the same file.
	for i := len(r.ended) - 1; i >= 0; i-- {
		if e := r.ended[i]; e.Library == library && e.Path == path {
			return e, true
		}
	}
	return Ending{}, false
}

// indexLater has rel's folder indexed again, at most once every
// IndexEvery.
func (r *Reader) indexLater(place Place, rel string) {
	if place.Reindex == nil {
		return
	}
	r.mu.Lock()
	r.due[place.Folder] = dueIndex{place: place, rel: rel}
	r.mu.Unlock()
}

// indexDue indexes the folders whose minute has passed.
func (r *Reader) indexDue(ctx context.Context) {
	r.mu.Lock()
	var run []dueIndex
	for k, d := range r.due {
		if time.Since(r.indexed[k]) >= r.o.IndexEvery {
			run = append(run, d)
			r.indexed[k] = time.Now()
			delete(r.due, k)
		}
	}
	r.mu.Unlock()
	for _, d := range run {
		if err := d.place.Reindex(ctx, d.rel); err != nil {
			r.o.Log("the remaining pages of %s: indexing its folder: %v", d.rel, err)
		}
	}
}

// untilDue is how long until a folder is due to be indexed, 0 where none.
func (r *Reader) untilDue() time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	var least time.Duration
	for k := range r.due {
		d := r.o.IndexEvery - time.Since(r.indexed[k])
		if d < time.Second {
			d = time.Second
		}
		if least == 0 || d < least {
			least = d
		}
	}
	if least == 0 {
		return time.Hour
	}
	return least
}

// Estimate is what a file's remaining pages would take here, 0 where
// this computer has read no page yet.
func (r *Reader) Estimate(pages int) time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return time.Duration(float64(pages) * r.pace.PerPage() * float64(time.Second))
}

// String is a file as the log names it.
func (a Ask) String() string { return fmt.Sprintf("%s:%s", a.Library, a.Path) }
