package unread

import (
	"sort"
	"sync"
)

// Held is a file the Studio keeps that it could not read, for the notice
// people see on the Notices page (internal/notices): administrators get
// the file, why, and what to do; the others, where it touches them, one
// sentence without the path.
type Held struct {
	// File is the file's path, where it was; with Why it names the notice,
	// so one dismissed comes back only when the reason changes.
	File string
	Why  string
	// Title is what could not be read, in a line.
	Title string
	// Admin is the administrators' text: the file by its name in the
	// Studio's data folder, why, where it is kept, and what to do.
	Admin string
	// Others is the sentence for the people who do not administer the
	// Studio, without the path; "" where only administrators are told.
	Others string
}

var held struct {
	mu sync.Mutex
	by map[string][]Held
}

// Show sets what source, a store's own key (its file), holds as not read
// now; none clears it.
func Show(source string, list []Held) {
	held.mu.Lock()
	defer held.mu.Unlock()
	if len(list) == 0 {
		delete(held.by, source)
		return
	}
	if held.by == nil {
		held.by = map[string][]Held{}
	}
	held.by[source] = append([]Held(nil), list...)
}

// HeldFiles is every file held as not read now, by source and in the
// order each source gave.
func HeldFiles() []Held {
	held.mu.Lock()
	defer held.mu.Unlock()
	keys := make([]string, 0, len(held.by))
	for k := range held.by {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []Held
	for _, k := range keys {
		out = append(out, held.by[k]...)
	}
	return out
}
