package unread

import (
	"sort"
	"sync"
	"time"
)

// Held is a file the Studio keeps that it could not read, for the notice
// people see on the Notices page (internal/notices): administrators get
// the file, why, and what to do; the others, where it touches them, one
// sentence without the path.
type Held struct {
	// File is the file's path, where the store keeps it; At is where it is
	// now (moved aside, say), File where it is not given. With Why, At
	// names the administrators' notice, so one dismissed comes back when
	// the reason changes or the file is moved.
	File, At string
	Why      string
	// Title is what could not be read, in a line.
	Title string
	// Admin is the administrators' text: the file by its full path, why,
	// where it is kept, and what to do.
	Admin string
	// Others is the sentence for the people who do not administer the
	// Studio, without the path; "" where only administrators are told.
	Others string
	// OthersTitle is the line Others is shown under, Title where "" (a
	// person's own list, whose Title names its file).
	OthersTitle string
	// Href is where the administrators' notice opens, "" for none.
	Href string
	// Again reads the file again as its store does, which shows it again
	// or clears it (Show); nil where only the store's own reads do.
	Again func()
	// For is the one person Others is for, by their folder's hash in
	// INDEX_BASE/users (a person's own list); "" for all the others.
	For string
	// rel is the file's name in INDEX_BASE, where known.
	rel string
}

// Where is where the file is now.
func (h Held) Where() string {
	if h.At != "" {
		return h.At
	}
	return h.File
}

// lookEvery is the least time between two looks at a source's files by
// Recheck: every open page asks, so a few seconds is soon enough.
var lookEvery = 5 * time.Second

var held struct {
	mu     sync.Mutex
	by     map[string][]Held
	looked map[string]time.Time
}

// Show sets what source, a store's own key (its file), holds as not read
// now; none clears it.
func Show(source string, list []Held) {
	held.mu.Lock()
	defer held.mu.Unlock()
	if len(list) == 0 {
		delete(held.by, source)
		delete(held.looked, source)
		return
	}
	if held.by == nil {
		held.by, held.looked = map[string][]Held{}, map[string]time.Time{}
	}
	if _, was := held.by[source]; !was {
		held.looked[source] = time.Now()
	}
	held.by[source] = append([]Held(nil), list...)
}

// Recheck reads again the files held, with each entry's Again, where the
// source was not looked at in the last few seconds: a file put right (its
// mode, repaired, removed) leaves the list without waiting for its store
// to read it. The reads run outside the list's lock.
func Recheck() {
	now := time.Now()
	var again []func()
	held.mu.Lock()
	for source, list := range held.by {
		if now.Sub(held.looked[source]) < lookEvery {
			continue
		}
		held.looked[source] = now
		for _, h := range list {
			if h.Again != nil {
				again = append(again, h.Again)
				break
			}
		}
	}
	held.mu.Unlock()
	for _, f := range again {
		f()
	}
}

// HeldFiles is every file held as not read now, by source and in the
// order each source gave.
func HeldFiles() []Held {
	held.mu.Lock()
	keys := make([]string, 0, len(held.by))
	for k := range held.by {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []Held
	for _, k := range keys {
		out = append(out, held.by[k]...)
	}
	held.mu.Unlock()
	// Named outside the lock: a library's name is read from its store.
	for i := range out {
		out[i] = titled(out[i])
	}
	return out
}
