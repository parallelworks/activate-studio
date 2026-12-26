package search

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// personLabelsSQL is, in each folder of the index, the folder's own labels
// and its files' ('d' and 'f' rows, hex-encoded), from the folder's db.db:
// those of files everyone who can open the folder can read, as the index's
// build leaves them (index.WithholdAttributes), under the same rule as
// their text.
const personLabelsSQL = "SELECT 'd', hex(path()), '', hex(CAST(x.value AS TEXT)) FROM summary s JOIN xattrs_pwd x ON s.inode = x.inode WHERE s.isroot = 1 AND CAST(x.name AS TEXT) = '" + kb.TagXattr + "'" +
	" UNION ALL SELECT 'f', hex(path()), hex(e.name), hex(CAST(x.value AS TEXT)) FROM entries e JOIN xattrs_pwd x ON e.inode = x.inode WHERE CAST(x.name AS TEXT) = '" + kb.TagXattr + "';"

// personMapStore keeps each person's label map for AsPersonTTL, and the
// one read under way for each, which everyone asking meanwhile waits for:
// one per Engine (Engine.personMaps), so per Studio.
type personMapStore struct {
	mu sync.Mutex
	m  map[string]*personMap
}

type personMap struct {
	done chan struct{}
	at   time.Time
	m    *kb.LabelMap
	err  error
	// rest: the walk ran out of time, and none is made for that person
	// until LabelWalkRest has passed.
	rest bool
}

// LabelWalkLimit is how long a person's label walk may take (the slowest
// measured, on five million names, took 9.5 s). A person whose walk ran
// out of time has no other for LabelWalkRest, so walks that never end
// hold the label places for no one for long. Variables for tests.
var (
	LabelWalkLimit = 30 * time.Second
	LabelWalkRest  = 5 * time.Minute
)

// walkRested is the sentence of a person's labels whose last walk ran out
// of time.
func walkRested() error {
	return apierr.New(429, "The shared library's labels took longer than %d s to read as you, so they are not read again for %d minutes.",
		int(LabelWalkLimit/time.Second), int(LabelWalkRest/time.Minute))
}

// PersonLabels is the shared library's labels as the person whose reading
// of it root is: one walk of its index as them (personGufi), kept for
// AsPersonTTL and shared by all who ask meanwhile. Nothing the Studio keeps
// is added to it; a library with no label anywhere is not walked.
func (e *Engine) PersonLabels(ctx context.Context, root string) (*kb.LabelMap, error) {
	if !e.personRoot(root) {
		return nil, apierr.New(409, "The shared library no longer follows its folders' permissions: open it again.")
	}
	where, _, err := e.AsPersonCacheKey(root)
	if err != nil {
		return nil, err
	}
	key := root + "\x00" + where
	personMaps := &e.personMaps
	personMaps.mu.Lock()
	if personMaps.m == nil {
		personMaps.m = map[string]*personMap{}
	}
	for k, x := range personMaps.m {
		if x.m != nil && time.Since(x.at) >= AsPersonTTL || x.rest && time.Since(x.at) >= LabelWalkRest {
			delete(personMaps.m, k)
		}
	}
	x := personMaps.m[key]
	if x == nil {
		x = &personMap{done: make(chan struct{})}
		personMaps.m[key] = x
		personMaps.mu.Unlock()
		// The walk outlives the one who started it, for the others who
		// wait for it, within its own limit.
		wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), LabelWalkLimit)
		go func() {
			defer cancel()
			// Whether the library has a label at all is part of the walk,
			// which a search waits for within its limit: the Studio's own
			// maps may take a while to read on a large library.
			var m *kb.LabelMap
			var err error
			if e.Tags != nil {
				if dirs, files := e.Tags.MainLabelled(wctx); len(dirs) == 0 && len(files) == 0 {
					m = kb.NewLabelMap(nil, nil)
				}
			}
			if m == nil {
				m, err = e.readPersonLabels(wctx, root)
			}
			// A walk that ran and ran out of time, not one that waited
			// for a place.
			var waited placeWaitErr
			rest := err != nil && errors.Is(wctx.Err(), context.DeadlineExceeded) && !errors.As(err, &waited)
			if rest {
				err = walkRested()
			}
			personMaps.mu.Lock()
			x.m, x.err, x.at, x.rest = m, err, time.Now(), rest
			if err != nil && !rest && personMaps.m[key] == x {
				delete(personMaps.m, key)
			}
			personMaps.mu.Unlock()
			close(x.done)
		}()
	} else {
		personMaps.mu.Unlock()
	}
	select {
	case <-x.done:
		return x.m, x.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// labelKind marks, in personPlaces, the place a person's label walk holds,
// which is not the one their search holds.
const labelKind = "\x01labels"

type labelWalkKey struct{}

func labelWalk(ctx context.Context) bool { return ctx.Value(labelWalkKey{}) != nil }

// readPersonLabels is PersonLabels' walk. Only rows in its form, of folders
// under the index read, are taken; anything else fails it.
func (e *Engine) readPersonLabels(ctx context.Context, root string) (*kb.LabelMap, error) {
	t, err := e.Target(root)
	if err != nil {
		return nil, err
	}
	ctx = context.WithValue(ctx, labelWalkKey{}, true)
	out, err := e.RemoteQuery(ctx, root, []string{"-n", "1", "-d", "\x1e", "-E", personLabelsSQL}, "")
	if err != nil {
		return nil, err
	}
	return parsePersonLabels(out, strings.TrimSuffix(t.IndexRoot, "/"), personLabelRowsMax)
}

// personLabelRowsMax is the most rows a label walk is read with: over a
// hundred times what one of 3,000 labelled files gives (2,978 rows, 312
// KB), and about 56 MB as sent, within one answer of a person's session
// (68 MB). A walk past it is not read, and the labels could not be read.
var personLabelRowsMax = 400_000

// parsePersonLabels is the label map of a walk's rows under the index's
// top folder top, at most max of them.
func parsePersonLabels(out, top string, max int) (*kb.LabelMap, error) {
	unread := apierr.New(502, "%s could not be read as you just now. Try again in a moment.", "The shared library's labels")
	if strings.Count(out, "\n") > max {
		return nil, unread
	}
	dirs, files := map[string][]string{}, map[string][]string{}
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, "\x1e")
		if len(f) != 4 || (f[0] != "d" && f[0] != "f") {
			return nil, unread
		}
		var v [3]string
		for i := range v {
			b, err := hex.DecodeString(f[i+1])
			if err != nil {
				return nil, unread
			}
			v[i] = string(b)
		}
		dir, name, value := v[0], v[1], v[2]
		var rel string
		switch {
		case dir == top:
		case strings.HasPrefix(dir, top+"/"):
			rel = dir[len(top)+1:]
		default:
			continue
		}
		tags := kb.LabelsOfValue(value)
		if len(tags) == 0 {
			continue
		}
		if f[0] == "d" {
			dirs[rel] = tags
		} else if name != "" && !strings.Contains(name, "/") {
			files[strings.TrimPrefix(rel+"/"+name, "/")] = tags
		}
	}
	return kb.NewLabelMap(dirs, files), nil
}
