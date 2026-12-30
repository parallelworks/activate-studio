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
}

type heardSearch struct {
	started time.Time
	said    *LastSearch // nil: it went through
}

// NoteSearch keeps what a search begun at started came to for the library
// l: said, or nil where it went through. One begun before the last one
// noted, or before a Check that passed, says nothing new.
func (r *Registry) NoteSearch(l Library, started time.Time, said *Omission) {
	var last *LastSearch
	if said != nil {
		// On the library's own card, which is where it is read.
		reason := strings.Replace(said.Reason, " on "+l.Label+"'s card in Settings, Indexing, Libraries", "", 1)
		last = &LastSearch{At: nowISO(), Reason: reason, Partial: said.Partial}
	}
	r.noteSearch(l.IndexRoot, started, last)
}

// SearchWorks notes that the library at root was reached just now, by a
// Check or a build.
func (r *Registry) SearchWorks(root string) { r.noteSearch(root, time.Now(), nil) }

func (r *Registry) noteSearch(root string, started time.Time, last *LastSearch) {
	s := &r.searches
	s.mu.Lock()
	defer s.mu.Unlock()
	if started.Before(s.list[root].started) {
		return
	}
	if s.list == nil {
		s.list = map[string]heardSearch{}
	}
	s.list[root] = heardSearch{started, last}
}

// LastSearch is why the last search of the library at root failed or left
// part of it out; nil where it went through, or none was made.
func (r *Registry) LastSearch(root string) *LastSearch {
	r.searches.mu.Lock()
	defer r.searches.mu.Unlock()
	return r.searches.list[root].said
}

// ForgetSearch forgets it, for a library removed: another may take its id.
func (r *Registry) ForgetSearch(root string) {
	r.searches.mu.Lock()
	delete(r.searches.list, root)
	r.searches.mu.Unlock()
}
