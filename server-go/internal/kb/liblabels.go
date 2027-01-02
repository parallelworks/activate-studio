package kb

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// Labels on a library whose files the Studio does not write
// (libraryLabels.ts): one file per library, INDEX_BASE/libraries/<id>/
// labels.json, keyed by the file's path in the library. Shared with Node:
// read again when it changes, written by rename.

type libLabelEntry struct {
	Tags []string `json:"tags"`
	At   string   `json:"at"`
	// Away is when its file was first missed with its folder missing or
	// empty (labelaway.go), "" while it is there.
	Away string `json:"away,omitempty"`
	// Dir: it was a folder when last looked at (Prune).
	Dir bool `json:"dir,omitempty"`
}

type libLabelStore struct {
	Version   int                       `json:"version"`
	IndexRoot string                    `json:"indexRoot"`
	Entries   map[string]*libLabelEntry `json:"entries"`
}

// LibraryLabels keeps those stores.
type LibraryLabels struct {
	Roots Roots

	mu     sync.Mutex
	stores map[string]*libLabelStore
	stamps map[string]string
	pruned map[string]time.Time
	// errs is what the last read of each labels file found wrong with it:
	// what was made from that read is saved only once the file has made
	// way for it (internal/unread's MakeWay).
	errs map[string]error
}

// LabelsFile is a library's labels file.
func (l *LibraryLabels) LabelsFile(id string) string {
	return filepath.Join(l.Roots.IndexBase, "libraries", id, "labels.json")
}

func (l *LibraryLabels) load(id string) *libLabelStore {
	if l.stores == nil {
		l.stores, l.stamps, l.pruned, l.errs = map[string]*libLabelStore{}, map[string]string{}, map[string]time.Time{}, map[string]error{}
	}
	f := l.LabelsFile(id)
	now := fileStamp(f)
	if s := l.stores[id]; s != nil && l.stamps[id] == now {
		return s
	}
	store := &libLabelStore{Version: 1, Entries: map[string]*libLabelEntry{}}
	b, err := unread.Read(l.Roots.IndexBase, f, false, isLabelStore)
	if err != nil {
		// Read again at the next use: a mode put right leaves the stamp.
		now = ""
	} else if b != nil {
		json.Unmarshal(b, store)
	}
	l.stamps[id], l.errs[id] = now, err
	l.stores[id] = store
	return store
}

// isLabelStore is whether b is a labels file this Studio writes.
func isLabelStore(b []byte) bool {
	var raw libLabelStore
	return json.Unmarshal(b, &raw) == nil && raw.Version == 1 && raw.Entries != nil
}

func (l *LibraryLabels) persist(id string) error {
	f := l.LabelsFile(id)
	if err := unread.MakeWay(l.Roots.IndexBase, f, isLabelStore, l.errs[id]); err != nil {
		return err
	}
	// A person's labels (a key with an owner, StateKey) name their files:
	// closed to other accounts on this host.
	dirMode, fileMode := os.FileMode(0o777), os.FileMode(0o666)
	if strings.Contains(id, "@") {
		dirMode, fileMode = 0o700, 0o600
	}
	if err := os.MkdirAll(filepath.Dir(f), dirMode); err != nil {
		return err
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(l.stores[id]); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", f, os.Getpid())
	if err := os.WriteFile(tmp, bytes.TrimRight(b.Bytes(), "\n"), fileMode); err != nil {
		return err
	}
	if err := os.Rename(tmp, f); err != nil {
		return err
	}
	l.stamps[id], l.errs[id] = fileStamp(f), nil
	return nil
}

// Set is setLibraryLabels: a path's label set; none removes the entry.
func (l *LibraryLabels) Set(lib Library, rel string, tags []string) ([]string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	store := l.load(lib.StateKey())
	key := trimSlashes(rel)
	next := uniqueTags(tags)
	store.IndexRoot = lib.IndexRoot
	if len(next) > 0 {
		store.Entries[key] = &libLabelEntry{Tags: next, At: isoNow()}
	} else {
		delete(store.Entries, key)
	}
	return next, l.persist(lib.StateKey())
}

func uniqueTags(tags []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, t := range tags {
		n := NormalizeTag(t)
		if n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

// Of is libraryLabelsOf: the labels set on this very path.
func (l *LibraryLabels) Of(id, rel string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e := l.load(id).Entries[trimSlashes(rel)]; e != nil {
		return e.Tags
	}
	return []string{}
}

// Map is libraryLabelMaps: labels by path, which serve as a file's own and
// a folder's, inherited below it.
func (l *LibraryLabels) Map(id string) map[string][]string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := map[string][]string{}
	for rel, e := range l.load(id).Entries {
		out[rel] = e.Tags
	}
	return out
}

// Effective is libraryEffectiveLabels: own plus inherited.
func (l *LibraryLabels) Effective(id, rel string) *Obj {
	key := trimSlashes(rel)
	m := l.Map(id)
	own := uniq(m[key])
	ownSet := setOf(own)
	parts := strings.Split(key, "/")
	parts = parts[:len(parts)-1]
	inherited := []string{}
	seen := map[string]bool{}
	for i := 0; i <= len(parts); i++ {
		for _, t := range m[strings.Join(parts[:i], "/")] {
			if !seen[t] && !ownSet[t] {
				seen[t] = true
				inherited = append(inherited, t)
			}
		}
	}
	return O("own", own, "inherited", inherited)
}

// Counts is libraryLabelCounts over libraries, in first-seen order.
func (l *LibraryLabels) Counts(ids []string, into *orderedCounts) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, id := range ids {
		store := l.load(id)
		keys := make([]string, 0, len(store.Entries))
		for k := range store.Entries {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			for _, t := range store.Entries[k].Tags {
				into.add(t, 1)
			}
		}
	}
}

// Prune is pruneLibraryLabels: drop labels of files gone from a library
// on this computer (lookAtPlace), at most every ten minutes, and after
// labelsAwayFor those whose folder is missing or empty; a library whose
// labeled paths are all missing is taken as unmounted and left alone.
func (l *LibraryLabels) Prune(lib Library, force bool) int {
	if lib.SourceRoot == "" {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	key := lib.StateKey()
	store := l.load(key)
	// While the file is not read, its housekeeping writes nothing and the
	// last good copy (.bak) is left as it is; only a person's change (Set)
	// makes way.
	if l.errs[lib.StateKey()] != nil {
		return 0
	}
	if !force && time.Since(l.pruned[lib.StateKey()]) < 10*time.Minute {
		return 0
	}
	l.pruned[lib.StateKey()] = time.Now()
	if len(store.Entries) == 0 {
		return 0
	}
	var gone []string
	noted := false
	for rel, e := range store.Entries {
		if e == nil {
			continue
		}
		was := *e
		at, isDir := lookAtPlace(filepath.Join(lib.SourceRoot, rel), e.Dir)
		switch at {
		case placeTaken:
			e.Away, e.Dir = "", isDir
		case placeGone:
			gone = append(gone, rel)
		case placeAway:
			if awayTooLong(&e.Away) {
				gone = append(gone, rel)
			}
		}
		noted = noted || e.Away != was.Away || e.Dir != was.Dir
	}
	if len(gone) == 0 || len(gone) == len(store.Entries) {
		if noted {
			l.persist(key)
		}
		return 0
	}
	if b, err := os.ReadFile(l.LabelsFile(key)); err == nil {
		mode := os.FileMode(0o666)
		if strings.Contains(key, "@") {
			mode = 0o600
		}
		os.WriteFile(l.LabelsFile(key)+".bak", b, mode)
	}
	for _, rel := range gone {
		delete(store.Entries, rel)
	}
	l.persist(key)
	return len(gone)
}

func uniq(v []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, s := range v {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func setOf(v []string) map[string]bool {
	m := map[string]bool{}
	for _, s := range v {
		m[s] = true
	}
	return m
}

// orderedCounts counts in first-seen order, as a JavaScript Map does.
type orderedCounts struct {
	keys []string
	n    map[string]int
}

func (c *orderedCounts) add(k string, n int) {
	if c.n == nil {
		c.n = map[string]int{}
	}
	if _, ok := c.n[k]; !ok {
		c.keys = append(c.keys, k)
	}
	c.n[k] += n
}
