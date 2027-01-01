package libraries

import (
	"strings"
	"sync"
	"time"
)

// LastSearch is why the last search of a library on another computer got
// nothing from it, or, Partial, left part of it out.
type LastSearch struct {
	At      string `json:"at"`
	Reason  string `json:"reason"`
	Partial bool   `json:"partial"`
}

// lastSearches is what the last search of each library on another computer
// came to, by its root (RemoteRootOf), while the Studio runs: known from
// the searches people make, so nothing is asked for it.
type lastSearches struct {
	mu   sync.Mutex
	list map[string]heardSearch
	// told is called as OnSearched says.
	told func()
}

type heardSearch struct {
	started time.Time
	said    *LastSearch // nil: it went through
	read    bool        // its index was read since the Studio started
}

// NoteSearch keeps what a search begun at started came to for the library
// l: said, or nil where it went through. One begun before the last one
// noted, or before a Check that passed, says nothing new.
func (r *Registry) NoteSearch(l Library, started time.Time, said *Omission) {
	var last *LastSearch
	if said != nil {
		// On the library's own card, which is where it is read.
		reason := strings.Replace(said.Reason, " on "+Possessive(l.Label)+" card in Settings, Indexing, Libraries", "", 1)
		last = &LastSearch{At: nowISO(), Reason: reason, Partial: said.Partial}
	}
	r.noteSearch(l.IndexRoot, started, last, last == nil || last.Partial)
}

// SearchWorks notes that the library at root was read just now, by a
// Check or a build.
func (r *Registry) SearchWorks(root string) { r.noteSearch(root, time.Now(), nil, true) }

// ComputerWorks notes that the computer of the library at root answers
// again, where it was why its last search failed: nothing looked at the
// library's own index for that.
func (r *Registry) ComputerWorks(root string) { r.noteSearch(root, time.Now(), nil, false) }

// IndexRead is whether the index at root was read since the Studio
// started: a search or a Check of that library went through, or a build
// of it ended.
func (r *Registry) IndexRead(root string) bool {
	r.searches.mu.Lock()
	defer r.searches.mu.Unlock()
	return r.searches.list[root].read
}

func (r *Registry) noteSearch(root string, started time.Time, last *LastSearch, read bool) {
	s := &r.searches
	s.mu.Lock()
	was, heard := s.list[root]
	if started.Before(was.started) {
		s.mu.Unlock()
		return
	}
	if s.list == nil {
		s.list = map[string]heardSearch{}
	}
	now := heardSearch{started, last, read || was.read}
	s.list[root] = now
	told := s.told
	s.mu.Unlock()
	if told != nil && (!heard || now.read != was.read || !last.same(was.said)) {
		told()
	}
}

// same is whether two searches came to the same, whenever they were.
func (l *LastSearch) same(o *LastSearch) bool {
	if l == nil || o == nil {
		return l == o
	}
	return l.Reason == o.Reason && l.Partial == o.Partial
}

// OnSearched has f called each time the last search of a library on another
// computer, or a Check of it, came to something else than the one before.
func (r *Registry) OnSearched(f func()) {
	r.searches.mu.Lock()
	defer r.searches.mu.Unlock()
	r.searches.told = f
}

// LastSearch is why the last search of the library at root failed or left
// part of it out; nil where it went through, or none was made.
func (r *Registry) LastSearch(root string) *LastSearch {
	r.searches.mu.Lock()
	defer r.searches.mu.Unlock()
	return r.searches.list[root].said
}

// SearchHeard is when the last search noted of the library at root began
// and what it came to (nil: it went through); ok false where none was.
func (r *Registry) SearchHeard(root string) (started time.Time, said *LastSearch, ok bool) {
	r.searches.mu.Lock()
	defer r.searches.mu.Unlock()
	h, ok := r.searches.list[root]
	return h.started, h.said, ok
}

// Unreached says a search failed for the reason given because its computer
// was not reached: it refused the sign-in or did not answer
// (remoteFailure), so the search was itself a try to sign in there.
func Unreached(reason string) bool {
	return strings.Contains(reason, " refused the sign-in over ssh") || strings.HasPrefix(reason, "not reachable over ssh: ")
}

// ForgetSearch forgets it, for a library removed: another may take its id.
func (r *Registry) ForgetSearch(root string) {
	r.searches.mu.Lock()
	delete(r.searches.list, root)
	r.searches.mu.Unlock()
}
