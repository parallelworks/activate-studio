package kb

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"strings"
)

// A search limited to labels is given, for each library, the folders and
// files that carry one (MainCarrying, Carrying), read before the search looks. A
// library whose labels cannot be read is never searched as one without
// labels, or without the limit: these say so with an error, where the maps
// the pages read (Tags.LabelsFor, LibraryLabels.Map) answer with what they
// have.

// errLabels is labels that could not be read, for why.
func errLabels(why string) error { return errors.New("its labels could not be read: " + why) }

// WantedLabels is a label limit as the labels kept are compared with it;
// not one of the labels asked for can be a label where it is empty.
func WantedLabels(filter []string) []string {
	out := []string{}
	for _, f := range filter {
		if n := NormalizeTag(f); n != "" {
			out = append(out, n)
		}
	}
	return uniq(out)
}

// carryingPaths is the paths maps give one of want, none inside
// another (a folder's label covers all it holds), sorted; "" is the
// library's top folder.
func carryingPaths(want []string, maps ...map[string][]string) []string {
	has := setOf(want)
	carry := map[string]bool{}
	for _, m := range maps {
		for p, tags := range m {
			for _, t := range tags {
				if has[t] {
					carry[p] = true
					break
				}
			}
		}
	}
	out := []string{}
	for p := range carry {
		inside := false
		if p != "" {
			for _, a := range withAncestors(p) {
				inside = inside || carry[a]
			}
		}
		if !inside {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// Carrying is the folders and files of m that carry one of want.
func (m *tagMaps) Carrying(want []string) []string { return carryingPaths(want, m.dirs, m.files) }

// MainCarrying is the main library's folders and files that carry one of
// want, or why its labels could not be read. part is why some of its
// labels were not, where the rest were.
func (t *Tags) MainCarrying(ctx context.Context, want []string) (paths []string, part string, err error) {
	m, err := t.readMaps(ctx)
	if err != nil {
		return nil, "", err
	}
	return m.Carrying(want), m.part, nil
}

// readMaps is maps for a reader that must know whether they were read, and
// that waits no longer than ctx.
func (t *Tags) readMaps(ctx context.Context) (*tagMaps, error) {
	if !t.gufiOK() {
		return nil, errLabels("its index cannot be asked for them")
	}
	l, m := t.start(ctx)
	if m != nil && m.err != nil {
		// Kept from a read that failed: read once more.
		t.mu.Lock()
		if t.cache == m {
			t.cache = nil
		}
		t.mu.Unlock()
		l, m = t.start(ctx)
	}
	if m == nil {
		select {
		case <-l.done:
			m = l.m
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return m, m.err
}

// Unread is why the overlay's file, there, could not be read, or nil.
func (o *Overlay) Unread() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.load()
	return o.err
}

// Carrying is the paths of the library id (kb.StateKey) that carry one of
// want, or why its labels could not be read.
func (l *LibraryLabels) Carrying(id string, want []string) ([]string, error) {
	m, err := l.read(id)
	if err != nil {
		return nil, err
	}
	return carryingPaths(want, m), nil
}

// Unread is why the labels file of the library id, there, could not be
// read, or nil.
func (l *LibraryLabels) Unread(id string) error {
	_, err := l.read(id)
	return err
}

func (l *LibraryLabels) read(id string) (map[string][]string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	store := l.load(id)
	if l.errs[id] != nil {
		return nil, errLabels("the file the Studio keeps them in cannot be read")
	}
	out := make(map[string][]string, len(store.Entries))
	for rel, e := range store.Entries {
		if e != nil {
			out[rel] = e.Tags
		}
	}
	return out, nil
}

// LabelsRead is LabelsFor, and why the labels could not be read.
func (t *Tags) LabelsRead(ctx context.Context, paths []string) ([][]string, error) {
	var labels [][]string
	if file, dir, ok := t.hitLookup(paths, false); ok {
		labels = labelsOf(paths, file, dir)
	} else {
		m, err := t.readMaps(ctx)
		if err != nil {
			return nil, err
		}
		labels = labelsOf(paths, m.file, m.dir)
	}
	if err := t.Overlay.Unread(); err != nil {
		return nil, errOverlay
	}
	return labels, nil
}

var errOverlay = errLabels("the file the Studio keeps some of them in cannot be read")

// FilesCarry is whether files of the main library carry one of want, read
// from the files themselves and the overlay, for a search with no index:
// each file's labels and its folders'. err is why no label can be read;
// unread counts the files whose labels, or a folder's of theirs, could
// not be, which do not carry one.
func (t *Tags) FilesCarry(want []string) (carries func(rel string) bool, unread func() int, err error) {
	if err := t.Overlay.Unread(); err != nil {
		return nil, nil, errOverlay
	}
	has := setOf(want)
	type said struct{ carries, unread bool }
	known := map[string]said{}
	n := 0
	one := func(rel string) said {
		if s, ok := known[rel]; ok {
			return s
		}
		abs := filepath.Join(t.Roots.KBRoot, filepath.FromSlash(rel))
		tags, ok := t.Overlay.GetAbs(abs)
		var s said
		if !ok {
			v, _, err := readXattr(abs, TagXattr)
			s.unread = err != nil
			tags = splitTags(v)
		}
		for _, x := range tags {
			s.carries = s.carries || has[x]
		}
		known[rel] = s
		return s
	}
	carries = func(rel string) bool {
		rel = strings.Trim(filepath.ToSlash(rel), "/")
		bad := false
		for _, p := range append(withAncestors(rel), rel) {
			s := one(p)
			if s.carries {
				return true
			}
			bad = bad || s.unread
		}
		if bad {
			n++
		}
		return false
	}
	return carries, func() int { return n }, nil
}

// NoMainLabels is whether the main library has no label at all: false
// where its labels could not all be read.
func (t *Tags) NoMainLabels(ctx context.Context) bool {
	m := t.maps(ctx)
	return m.err == nil && m.part == "" && m.Empty()
}

// HoldReadsForTests runs fn in each read of the label maps, after it has
// the index's rows.
func (t *Tags) HoldReadsForTests(fn func()) { t.readHook.Store(&fn) }
