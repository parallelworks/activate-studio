package index

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// Ctimes is each folder's newest ctime as a sync last recorded it, kept
// beside the sync's state file. The sync compares mtimes, which a copy that
// keeps them (cp -p or scp -p onto an existing file) or touch can set back;
// a write always moves the ctime. Until a sync or build records them, the
// sync compares mtimes alone, so the first one after an upgrade does not
// take every folder copied with its times kept for changed.
type Ctimes struct {
	path  string
	saved map[string]int64
}

// CtimePath is where the ctimes of the state file state are kept.
func CtimePath(state string) string { return strings.TrimSuffix(state, ".json") + "-ctime.json" }

// LoadCtimes is the record kept beside the state file state.
func LoadCtimes(state string) Ctimes {
	c := Ctimes{path: CtimePath(state)}
	if b, err := os.ReadFile(c.path); err == nil {
		var m map[string]int64
		if json.Unmarshal(b, &m) == nil && m != nil {
			c.saved = m
		}
	}
	return c
}

func (c Ctimes) Recorded() bool { return c.saved != nil }

// Moved is whether a folder's ctime in the scan is newer than recorded.
func (c Ctimes) Moved(sc Scan, rel string) bool {
	return c.saved != nil && c.saved[rel] < sc.Ctime[rel]
}

// Save records the scan's ctimes. A folder keep names keeps its recorded
// one (none, when it had none), so a folder whose sync failed is looked at
// again; so does one the scan could not read.
func (c Ctimes) Save(sc Scan, keep func(rel string) bool) error {
	next := map[string]int64{}
	for rel, v := range sc.Ctime {
		if keep != nil && keep(rel) {
			if old, ok := c.saved[rel]; ok {
				next[rel] = old
			}
			continue
		}
		next[rel] = v
	}
	for rel, v := range c.saved {
		if _, in := sc.Ctime[rel]; !in && underAny(rel, sc.Denied) {
			next[rel] = v
		}
	}
	b, _ := json.Marshal(next)
	if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(c.path, b, 0o644)
}

func underAny(rel string, dirs []string) bool {
	for _, d := range dirs {
		if d == "" || rel == d || strings.HasPrefix(rel, d+"/") {
			return true
		}
	}
	return false
}
