package maps

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/semanticmap"
)

// mapStopWait bounds how long the Studio's stop waits for a map being made
// to end once it is cut off: a build stops between files as it reads and
// between its steps after (semanticmap.Options.Ctx), each well under a
// second, and a new Studio waits 20 s for the index lock, which is
// released after this wait (app.Drain).
var mapStopWait = 10 * time.Second

// workCtx is the context the maps' own work runs in: it ends at the
// Studio's stop (cut).
func (m *Module) workCtx() context.Context {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.workCtxLocked()
}

func (m *Module) workCtxLocked() context.Context {
	if m.work == nil {
		m.work, m.endWork = context.WithCancel(context.Background())
		if m.stopped {
			m.endWork()
		}
	}
	return m.work
}

// cut is the first half of the maps' part in the Studio's stop
// (app.OnStopWait): no map waits to be made or is asked for any more, and
// the maps being made, here or fetched from another system, are cut off.
func (m *Module) cut() int {
	m.mu.Lock()
	m.stopped = true
	m.cutAt = time.Now()
	for _, st := range m.states {
		m.stopTimerLocked(st)
	}
	m.workCtxLocked()
	end := m.endWork
	m.mu.Unlock()
	end()
	return 0
}

// waitCut is its second half: it waits, up to mapStopWait from cut, for
// the maps cut off to end, so that none writes in the index folder once
// the index lock is let go. Where one still runs then, the log says so.
func (m *Module) waitCut() {
	m.mu.Lock()
	end := m.cutAt.Add(mapStopWait)
	m.mu.Unlock()
	for {
		m.mu.Lock()
		n := m.pending
		m.mu.Unlock()
		if n == 0 {
			return
		}
		if time.Now().After(end) {
			m.Log.Warn("semantic maps: a map was still being made " + mapStopWait.String() + " after the Studio began to stop; the stop goes on without it")
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// testSource, where a test sets it, is what every map is made from.
var testSource semanticmap.Source

// scratchName is the folder a build writes in before it swaps the map in
// (semanticmap.Build's os.MkdirTemp).
var scratchName = regexp.MustCompile(`^semantic-map-\d+$`)

// scratchAge is how long nothing in a build's folder has changed before
// it is taken as left by a build that did not end (its process killed):
// another Studio on the same index may be making its own map there.
var scratchAge = time.Hour

// removeScratch removes, beside out, the folders of builds that did not
// end: a map's folder holds a vector per file, 1.5 KB each.
func (m *Module) removeScratch(out string) {
	dir := filepath.Dir(out)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !scratchName.MatchString(e.Name()) {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if time.Since(newest(p)) < scratchAge {
			continue
		}
		if err := os.RemoveAll(p); err != nil {
			m.Log.Warn("semantic maps: the folder of a map whose build did not end could not be removed: " + err.Error())
			continue
		}
		m.Log.Info("semantic maps: removed " + p + ", the folder of a map whose build did not end")
	}
}

// newest is when the folder p or a file in it last changed.
func newest(p string) time.Time {
	var t time.Time
	if st, err := os.Stat(p); err == nil {
		t = st.ModTime()
	}
	entries, _ := os.ReadDir(p)
	for _, e := range entries {
		if info, err := e.Info(); err == nil && info.ModTime().After(t) {
			t = info.ModTime()
		}
	}
	return t
}
