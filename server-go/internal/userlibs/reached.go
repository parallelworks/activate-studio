package userlibs

import (
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// saw keeps w as its person last came, without what that request may try.
func (m *Module) saw(w who) {
	owner := w.owner()
	if owner == "" {
		return
	}
	w.acts = nil
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seen[owner] = w
}

// SetKnown has f called each time what the Studio knows of the libraries on
// other computers (known) has changed: a computer reached again or not
// reached, a look at them that ended, and a search or a Check that came to
// something else than the last.
func (m *Module) SetKnown(f func()) {
	m.mu.Lock()
	m.told = f
	m.mu.Unlock()
	m.Pool.OnUnreached(m.tellKnown)
	if m.eng != nil && m.eng.Reg != nil {
		m.eng.Reg.OnSearched(m.tellKnown)
	}
}

// tellKnown calls what SetKnown was given.
func (m *Module) tellKnown() {
	m.mu.Lock()
	f := m.told
	m.mu.Unlock()
	if f != nil {
		f()
	}
}

// reachedAgain is told by the pool that a sign-in at site with key goes
// through (remote.Pool.OnReached; was: one there had failed), whatever got
// there. For each person whose libraries are reached so, what their last
// searches were told where the computer was the cause is cleared, and so is
// what an ask of it that failed was told. Where that left something to
// find out, one look at them all follows (lookOnce), only over a connection
// that is open, so it adds no try to sign in; with none open they wait for
// the next warm-up. A library whose last search failed for a cause of its
// own keeps it, and so do those of a person with another key.
func (m *Module) reachedAgain(site, key string, was bool) {
	if remote.IsSSH(site) {
		key = "" // it signs in nobody there
	}
	m.mu.Lock()
	// A Studio of one has its libraries searched before any of them is
	// listed.
	people := map[string]who{single: {}}
	for owner, w := range m.seen {
		people[owner] = w
	}
	m.mu.Unlock()
	if _, again := m.Pool.Unreached(site, key); again {
		return // refused since
	}
	for owner, w := range people {
		var defs []libraries.UserDef
		for _, d := range m.load(owner) {
			if s, k, err := m.sessionOf(w, owner, &d); err == nil && s == site && k == key {
				defs = append(defs, d)
			}
		}
		if len(defs) == 0 {
			continue
		}
		look := m.computerWorks(owner, defs) || was
		thereMu.Lock()
		if h := thereHosts[owner+"|"+site+"|"+remote.KeyID(key)]; h != nil && h.run == nil && h.failed != nil {
			// As if it had not been asked: those found well before stay so.
			*h = thereHost{of: h.of}
			look = true
		}
		thereMu.Unlock()
		if !look {
			continue
		}
		m.tellKnown()
		if m.openAndFree(site, key) {
			if run := m.lookOnce(w, owner, site, key); run != nil {
				<-run.done
			}
		}
	}
}

// freeWait is how long a look waits for the session that was just opened to
// be done with what it was opened for.
const freeWait = time.Minute

// openAndFree waits until a command at site with key takes a session that is
// open and does nothing, so it opens none and holds nothing up; false where
// none is open, or none was free in time.
func (m *Module) openAndFree(site, key string) bool {
	for end := time.Now().Add(freeWait); ; time.Sleep(50 * time.Millisecond) {
		open, free := m.Pool.Open(site, key)
		if !open || free {
			return open
		}
		if time.Now().After(end) {
			return false
		}
	}
}
