package userlibs

import (
	"context"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// The whole-index count of a library connected to an index there whose
// connection test (or Refresh) ran past its minute: its definition keeps
// what the index's top levels showed (ExtFound.Partial), and the count goes
// on here, with no minute's limit, as the probe of an index on this
// computer counts its tree (libraries.Registry). When it is in, the
// library's counts, full text, external databases and format are stored
// with it, and it is read as what it holds.

// countRetry is how long after a count that failed it is tried again.
const countRetry = time.Hour

// bgCounts are the counts going on, and when one last failed, by owner and
// library.
type bgCounts struct {
	running map[string]bool
	failed  map[string]time.Time
}

func countID(owner, id string) string { return owner + "\x00" + id }

// countLater counts d's whole index in the background, unless it is
// counted already, is being counted, or failed less than an hour ago and
// this is not an add or a Refresh (again). key is the owner's platform key,
// for a library over pw ssh.
func (m *Module) countLater(owner string, d *libraries.UserDef, key string, again bool) {
	if d == nil || !d.ExtFound.Counting() || d.IndexRoot == nil || d.GufiBin == nil || d.Build != nil {
		return
	}
	h := probeHost{Site: d.Site, Key: key, Name: d.Site}
	if d.IsSSH() {
		h = probeHost{Site: sshSiteOf(d), Name: deref(d.Destination)}
	} else if key == "" {
		return
	}
	if h.Site == "" {
		return
	}
	cid := countID(owner, d.ID)
	m.mu.Lock()
	if m.counts.running == nil {
		m.counts.running, m.counts.failed = map[string]bool{}, map[string]time.Time{}
	}
	if m.counts.running[cid] || (!again && time.Since(m.counts.failed[cid]) < countRetry) {
		m.mu.Unlock()
		return
	}
	m.counts.running[cid] = true
	m.mu.Unlock()
	if d.Shell != nil && !*d.Shell {
		m.Pool.SetDirect(h.Site, h.Key, true)
	}
	bin, root, id := *d.GufiBin, *d.IndexRoot, d.ID
	go func() {
		ctx := context.Background()
		if m.Background != nil {
			ctx = m.Background()
		}
		c := m.readIndex(ctx, h, m.runner(ctx, h), bin, root, bgCountFor, bgCountFor)
		ok := c.Directories != nil && !c.Pending
		if ok {
			m.update(owner, id, func(x *libraries.UserDef) {
				// A Refresh since may have counted it already.
				if !x.ExtFound.Counting() || deref(x.IndexRoot) != root {
					return
				}
				x.Directories, x.Files = toInt64(c.Directories), toInt64(c.Files)
				x.FullText, x.ExtFound = c.FullText, c.Ext
				if c.Vectors != nil {
					x.Vectors = c.Vectors
				}
				if c.Format != nil {
					x.IndexFormat = c.Format
				}
			})
		} else if m.Log != nil {
			m.Log.Warn("counting a library's index in the background did not finish", "library", id, "error", c.Error)
		}
		// Off the list once what it found is stored, not before: a Refresh
		// in between would count it again, and a caller waiting for the
		// list to empty would read the library as still being counted.
		m.mu.Lock()
		delete(m.counts.running, cid)
		if ok {
			delete(m.counts.failed, cid)
		} else {
			m.counts.failed[cid] = time.Now()
		}
		m.mu.Unlock()
	}()
}

// countsLeft lists the libraries being counted, for tests.
func (m *Module) countsLeft() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.counts.running)
}
