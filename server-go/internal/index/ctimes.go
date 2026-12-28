package index

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// Ctimes is each folder's newest ctime and its inode as a sync last
// recorded them, kept beside the sync's state file. The sync compares
// mtimes, which a copy that keeps them (cp -p or scp -p onto an existing
// file) or touch can set back; a write always moves the ctime. A folder
// put back in place of another (mv beta beta-old; mv beta-copy beta) brings
// folders whose times are older than those recorded for the ones they
// replaced, but whose inodes differ. Until a sync or build records them,
// the sync compares mtimes alone, so the first one after an upgrade does
// not take every folder copied with its times kept for changed.
type Ctimes struct {
	path, inoPath string
	saved         map[string]int64
	inos          map[string]uint64
	// mounts are the folders whose mount (Mount) the last pass recorded
	// as other than NotAMount, read only where mountsRecorded.
	mounts         map[string]Mount
	mountsRecorded bool
}

// CtimePath is where the ctimes of the state file state are kept.
func CtimePath(state string) string { return strings.TrimSuffix(state, ".json") + "-ctime.json" }

// InoPath is where the folders' inodes of the state file state are kept.
func InoPath(state string) string { return strings.TrimSuffix(state, ".json") + "-ino.json" }

// LoadCtimes is the record kept beside the state file state.
func LoadCtimes(state string) Ctimes {
	c := Ctimes{path: CtimePath(state), inoPath: InoPath(state)}
	if b, err := os.ReadFile(c.path); err == nil {
		var m map[string]int64
		if json.Unmarshal(b, &m) == nil && m != nil {
			c.saved = m
		}
	}
	if b, err := os.ReadFile(c.inoPath); err == nil {
		var m map[string]uint64
		if json.Unmarshal(b, &m) == nil && m != nil {
			c.inos = m
			c.takeMounts()
		}
	}
	return c
}

func (c Ctimes) Recorded() bool { return c.saved != nil && c.inos != nil }

// Of is a folder's ctime and inode as last recorded, 0 where none is.
func (c Ctimes) Of(rel string) (int64, uint64) { return c.saved[rel], c.inos[rel] }

// Moved is whether a folder's ctime in the scan is newer than recorded, or
// the folder at its path is another than the one recorded there.
func (c Ctimes) Moved(sc Scan, rel string) bool {
	if c.saved != nil && c.saved[rel] < sc.Ctime[rel] {
		return true
	}
	was, now := c.inos[rel], sc.Ino[rel]
	return was != 0 && now != 0 && was != now
}

// Save records the scan's ctimes and inodes, with the folders' mounts. A folder keep names keeps its
// recorded ones (none, when it had none), so a folder whose sync failed is
// looked at again; so does one the scan could not read.
func (c Ctimes) Save(sc Scan, keep func(rel string) bool) error {
	if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
		return err
	}
	ct, ino := c.encode(sc, keep)
	if err := os.WriteFile(c.path, ct, 0o644); err != nil {
		return err
	}
	return os.WriteFile(c.inoPath, ino, 0o644)
}

// encode is what Save writes, the ctimes' file and the inodes'.
func (c Ctimes) encode(sc Scan, keep func(rel string) bool) (ctime, ino []byte) {
	ctime, _ = json.Marshal(merged(c.saved, sc.Ctime, keep, sc.Untouched()))
	inos := merged(c.inos, sc.Ino, keep, sc.Untouched())
	c.putMounts(inos, sc, keep)
	ino, _ = json.Marshal(inos)
	return ctime, ino
}

func merged[V any](saved, now map[string]V, keep func(rel string) bool, denied []string) map[string]V {
	next := map[string]V{}
	for rel, v := range now {
		if keep != nil && keep(rel) {
			if old, ok := saved[rel]; ok {
				next[rel] = old
			}
			continue
		}
		next[rel] = v
	}
	for rel, v := range saved {
		if _, in := now[rel]; !in && underAny(rel, denied) {
			next[rel] = v
		}
	}
	return next
}

func underAny(rel string, dirs []string) bool {
	for _, d := range dirs {
		if d == "" || rel == d || strings.HasPrefix(rel, d+"/") {
			return true
		}
	}
	return false
}
