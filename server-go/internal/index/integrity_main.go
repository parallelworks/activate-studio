package index

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// ---- the main library's build state ----

// The main library's build state, as an added library has one: Delete
// records "deleted" before it removes anything, and a build that finishes
// records "ready". While deleted, nothing syncs it; ready with no index
// means it was lost, and one full build puts it back. "none" is a library
// never built here.
const (
	BuildReady   = "ready"
	BuildDeleted = "deleted"
	BuildNone    = "none"
)

func (ix *Indexer) buildStateFile() string { return filepath.Join(ix.P.IndexBase, "build-state.json") }

// BuildState is the main library's build state. A Studio from before it
// was kept has none: it is set once from whether an index exists. One lost
// later counts as ready, so the worst a lost state does is a rebuild.
func (ix *Indexer) BuildState() string {
	b, err := os.ReadFile(ix.buildStateFile())
	if err != nil {
		if !os.IsNotExist(err) {
			return BuildReady
		}
		st := BuildNone
		if exists(filepath.Join(ix.P.GufiIndex, "db.db")) {
			st = BuildReady
		}
		ix.setBuildState(st)
		return st
	}
	var v struct {
		State string `json:"state"`
	}
	if json.Unmarshal(b, &v) != nil || v.State == "" {
		return BuildReady
	}
	return v.State
}

func (ix *Indexer) setBuildState(st string) error {
	if err := os.MkdirAll(ix.P.IndexBase, 0o755); err != nil {
		return err
	}
	b, _ := json.Marshal(map[string]string{"state": st})
	tmp := ix.buildStateFile() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, ix.buildStateFile())
}

// digest is the settings digest a database built now at s is stamped with.
func (ix *Indexer) digest(s Settings) string {
	return SettingsDigest(DepthRecordOf(s, ix.P.IndexBase).With(ix.SkipDirs(), ix.SkipTypes()))
}

// recordedDigest is the digest of the record the main index was last built
// or synced at; the settings now when there is none.
func (ix *Indexer) recordedDigest() string {
	if r := ReadDepthRecord(ix.P.DepthState); r != nil {
		return SettingsDigest(*r)
	}
	return ix.digest(ix.Settings.Get("kb"))
}

// ---- databases a search found damaged ----

// damagedLine finds, in GUFI's error output, the database a run could not
// read because it is damaged: SQLite says "database disk image is
// malformed" or "file is not a database".
var (
	damagedWords = regexp.MustCompile(`(?i)database disk image is malformed|file is not a database`)
	dbPath       = regexp.MustCompile(`(/[^\s:'"]*?\.db)\b`)
)

var damaged = struct {
	sync.Mutex
	paths map[string]time.Time
	kick  []func(path string)
}{paths: map[string]time.Time{}}

// NoteDamaged notes the databases GUFI's error output stderr names as
// damaged. Each is only a hint: the sync of the library whose index holds
// it runs SQLite's quick_check on it before indexing its folder again.
func NoteDamaged(stderr string) {
	if !damagedWords.MatchString(stderr) {
		return
	}
	var noted []string
	damaged.Lock()
	for _, line := range strings.Split(stderr, "\n") {
		if !damagedWords.MatchString(line) {
			continue
		}
		for _, m := range dbPath.FindAllString(line, -1) {
			if len(damaged.paths) >= 1000 {
				break
			}
			if _, had := damaged.paths[m]; !had {
				damaged.paths[m] = time.Now()
				noted = append(noted, m)
			}
		}
	}
	kick := slices.Clone(damaged.kick)
	damaged.Unlock()
	for _, p := range noted {
		for _, fn := range kick {
			fn(p)
		}
	}
}

// OnDamaged has fn called with each database noted damaged.
func OnDamaged(fn func(path string)) {
	damaged.Lock()
	damaged.kick = append(damaged.kick, fn)
	damaged.Unlock()
}

// TakeDamaged takes the noted databases inside the index tree at index,
// as the folders that hold them. A path counts only once its links are
// resolved and it is inside that tree.
func TakeDamaged(index string) []string {
	root, err := filepath.EvalSymlinks(index)
	if err != nil {
		return nil
	}
	var out []string
	damaged.Lock()
	defer damaged.Unlock()
	for p := range damaged.paths {
		real, err := filepath.EvalSymlinks(p)
		if err != nil {
			real = p
		}
		rel, err := filepath.Rel(root, filepath.Dir(real))
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			continue
		}
		delete(damaged.paths, p)
		if rel == "." {
			rel = ""
		}
		out = append(out, filepath.ToSlash(rel))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// ---- "Check index" ----

var checkAll = struct {
	sync.Mutex
	m map[string]bool
}{m: map[string]bool{}}

// WantCheckAll asks the next sync of the index at index to run SQLite's
// quick_check on every database in it.
func WantCheckAll(index string) {
	checkAll.Lock()
	checkAll.m[index] = true
	checkAll.Unlock()
}

// TakeCheckAll is whether a check of every database was asked for.
func TakeCheckAll(index string) bool {
	checkAll.Lock()
	defer checkAll.Unlock()
	v := checkAll.m[index]
	delete(checkAll.m, index)
	return v
}

// IsText is whether depth d holds text.
func IsText(d Depth) bool { return d != DepthNames && d != "" }
