package kb

import (
	"net/http"
	"sync"
	"time"
)

// A save, a rename, a move, a copy, a delete or an upload that is under
// way when the server's stop begins runs to its end: the stop waits for it
// (writeStopWait at most), since a save cut in the middle can leave the
// file half written (saveLocalText writes in place). One asked for after
// the stop began is refused, and says so; the editor keeps its text.

// writeStopWait bounds how long the stop waits for the writes under way:
// as long as it waits for a reply at a restart, so the waits side by side
// end together. A save takes far less; a long copy cut at the bound leaves
// nothing under its name (copyWhole).
var writeStopWait = 20 * time.Second

// writes is the files' writes under way, and whether the stop has begun.
type writes struct {
	mu      sync.Mutex
	stopped bool
	n       int
	idle    chan struct{}
}

// begin counts a write in, false once the stop has begun.
func (w *writes) begin() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		return false
	}
	w.n++
	return true
}

// also counts in a write a counted one goes on with past its request (a
// move or copy's job): it began before the stop, so it is never refused.
func (w *writes) also() {
	w.mu.Lock()
	w.n++
	w.mu.Unlock()
}

func (w *writes) end() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.n--
	if w.n == 0 && w.idle != nil {
		close(w.idle)
		w.idle = nil
	}
}

// stop refuses writes from now on (app.OnStopWait).
func (w *writes) stop() int {
	w.mu.Lock()
	w.stopped = true
	w.mu.Unlock()
	return 0
}

// wait returns once no write is under way, or after writeStopWait,
// with how many are left.
func (w *writes) wait() int {
	w.mu.Lock()
	if w.n == 0 {
		w.mu.Unlock()
		return 0
	}
	if w.idle == nil {
		w.idle = make(chan struct{})
	}
	idle := w.idle
	w.mu.Unlock()
	select {
	case <-idle:
		return 0
	case <-time.After(writeStopWait):
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.n
}

// writing is a write route: refused once the stop has begun, and waited
// for by the stop while it runs. what is what is not done ("saved",
// "moved").
func (m *Module) writing(what string, next func(w http.ResponseWriter, r *http.Request) error) func(w http.ResponseWriter, r *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		if !m.wr.begin() {
			return Error(503, "%s", m.closingWords(what))
		}
		defer m.wr.end()
		return next(w, r)
	}
}

// closingWords is what a write refused at the stop says: the editor shows
// it beside the text it keeps.
func (m *Module) closingWords(what string) string {
	if what == "saved" {
		return "The Studio is stopping, so this was not saved. Your text is still here; save it again once the Studio is open."
	}
	return "The Studio is stopping, so this was not " + what + ". Do it again once the Studio is open."
}

// waitWrites is the writes' part in the stop.
func (m *Module) waitWrites() {
	if left := m.wr.wait(); left > 0 {
		m.A.Log.Warn("files: writes were still under way when the stop went on", "writes", left, "after", writeStopWait.String())
	}
}
