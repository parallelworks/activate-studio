package kb

import (
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// indexDir is one index folder's labels as its db.db holds them: the
// folder's own, and its files' by name.
type indexDir struct {
	stamp  string
	own    []string
	files  map[string][]string
	rolled bool
}

// dirCacheMax bounds the folders kept; past it the cache starts over, and
// an index with more folders than this is read for its label maps by a
// walk, as before, not folder by folder.
const dirCacheMax = 65536

const sqlDirLabels = `SELECT 'd', '', CAST(x.value AS TEXT) FROM summary s JOIN xattrs_pwd x ON s.inode = x.inode WHERE CAST(x.name AS TEXT) = '` + TagXattr + `'` +
	` UNION ALL SELECT 'f', e.name, CAST(x.value AS TEXT) FROM entries e JOIN xattrs_pwd x ON e.inode = x.inode WHERE CAST(x.name AS TEXT) = '` + TagXattr + `';`

// dbStamp changes whenever db.db or its -wal is written.
func dbStamp(db string) (string, bool) {
	st, err := os.Stat(db)
	if err != nil {
		return "", false
	}
	s := strconv.FormatInt(st.Size(), 10) + "." + strconv.FormatInt(st.ModTime().UnixNano(), 10)
	if w, err := os.Stat(db + "-wal"); err == nil {
		s += "." + strconv.FormatInt(w.Size(), 10) + "." + strconv.FormatInt(w.ModTime().UnixNano(), 10)
	}
	return s, true
}

func readIndexDir(db, stamp string) (*indexDir, error) {
	conn, err := sql.Open("sqlite", sqliteuri.File(db, "mode=ro&_pragma=busy_timeout(5000)"))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	d := &indexDir{stamp: stamp}
	// The walk takes a folder's own entries only from a root summary row.
	var n, rolled, isroot int
	if err := conn.QueryRow("SELECT count(*), coalesce(max(isrolledup), 0), coalesce(max(isroot), 0) FROM summary").Scan(&n, &rolled, &isroot); err != nil {
		return nil, err
	}
	if n != 1 || rolled != 0 || isroot != 1 {
		d.rolled = true
		return d, nil
	}
	rows, err := conn.Query(sqlDirLabels)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, name, value string
		if err := rows.Scan(&kind, &name, &value); err != nil {
			return nil, err
		}
		if kind == "d" {
			d.own = splitTags(value)
		} else {
			if d.files == nil {
				d.files = map[string][]string{}
			}
			d.files[name] = splitTags(value)
		}
	}
	return d, rows.Err()
}

// indexDirs reads the index folders rels (keyed by relative path), each
// from the cache while its db.db is unchanged. A folder the index lacks is
// absent from the answer; ok is false when one is rolled up or unreadable.
func (t *Tags) indexDirs(rels []string) (map[string]*indexDir, bool) {
	out := make(map[string]*indexDir, len(rels))
	var miss []string
	stamps := map[string]string{}
	t.mu.Lock()
	if t.dirs == nil || len(t.dirs) > dirCacheMax {
		t.dirs = map[string]*indexDir{}
	}
	cached := make(map[string]*indexDir, len(rels))
	for _, r := range rels {
		cached[r] = t.dirs[r]
	}
	t.mu.Unlock()
	for _, r := range rels {
		s, ok := dbStamp(filepath.Join(t.Roots.GufiIndex, r, "db.db"))
		if !ok {
			continue
		}
		if c := cached[r]; c != nil && c.stamp == s {
			out[r] = c
			continue
		}
		stamps[r] = s
		miss = append(miss, r)
	}
	read := make([]*indexDir, len(miss))
	errs := make([]error, len(miss))
	var wg sync.WaitGroup
	var next atomic.Int64
	for range min(8, len(miss)) {
		wg.Go(func() {
			for {
				i := int(next.Add(1) - 1)
				if i >= len(miss) {
					return
				}
				r := miss[i]
				read[i], errs[i] = readIndexDir(filepath.Join(t.Roots.GufiIndex, r, "db.db"), stamps[r])
			}
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, false
		}
	}
	t.mu.Lock()
	for i, r := range miss {
		out[r] = read[i]
		t.dirs[r] = read[i]
	}
	t.mu.Unlock()
	for _, d := range out {
		if d.rolled {
			return nil, false
		}
	}
	return out, true
}

// folderMaps reads the label maps' rows from every index folder's db.db,
// each from the cache while that file is unchanged: a stat a folder where a
// walk opens and queries every one. ok is false when the walk must answer
// (a rolled-up or unreadable folder, or more folders than the cache holds).
func (t *Tags) folderMaps(m *tagMaps) bool {
	var rels []string
	root := t.Roots.GufiIndex
	err := filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !e.IsDir() {
			return nil
		}
		if len(rels) == dirCacheMax {
			return fs.ErrInvalid
		}
		rel, _ := filepath.Rel(root, p)
		if rel == "." {
			rel = ""
		}
		rels = append(rels, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return false
	}
	idx, ok := t.indexDirs(rels)
	if !ok {
		return false
	}
	for _, r := range rels {
		if d := idx[r]; d != nil && d.own != nil {
			m.set(true, r, d.own)
		}
	}
	for _, r := range rels {
		d := idx[r]
		if d == nil {
			continue
		}
		names := make([]string, 0, len(d.files))
		for n := range d.files {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			p := n
			if r != "" {
				p = r + "/" + n
			}
			m.set(false, p, d.files[n])
		}
	}
	return true
}

// withAncestors is p and each folder above it, the library's root first.
func withAncestors(p string) []string {
	parts := strings.Split(p, "/")
	out := make([]string, len(parts))
	for j := range parts {
		out[j] = strings.Join(parts[:j], "/")
	}
	return out
}

// plainRel is a path the walk could give: no empty, "." or ".." part.
func plainRel(p string) bool {
	if p == "" {
		return true
	}
	for _, s := range strings.Split(p, "/") {
		if s == "" || s == "." || s == ".." {
			return false
		}
	}
	return true
}

// hitLookup gives the label maps' two lookups for paths and the folders
// above them without the maps: the overlay's entries at those paths and the
// index folders they need, read from their db.db. With self, a path that is
// a folder answers dir too. ok is false when the maps must answer.
func (t *Tags) hitLookup(paths []string, self bool) (file, dir func(string) ([]string, bool), ok bool) {
	want, need := map[string]bool{}, map[string]bool{}
	var rels []string
	add := func(a string) {
		want[a] = true
		if !need[a] {
			need[a] = true
			rels = append(rels, a)
		}
	}
	for _, p := range paths {
		if !plainRel(p) {
			return nil, nil, false
		}
		want[p] = true
		for _, a := range withAncestors(p) {
			add(a)
		}
		if self {
			add(p)
		}
	}
	ovFiles, ovDirs := map[string][]string{}, map[string][]string{}
	if !t.Overlay.Empty() {
		for _, e := range t.Overlay.atPaths(want) {
			if e.Dir {
				ovDirs[e.Path] = e.Tags
			} else {
				ovFiles[e.Path] = e.Tags
			}
		}
	}
	idx := map[string]*indexDir{}
	if t.gufiOK() {
		var ok bool
		if idx, ok = t.indexDirs(rels); !ok {
			return nil, nil, false
		}
	}
	file = func(p string) ([]string, bool) {
		if v, ok := ovFiles[p]; ok {
			return v, true
		}
		a := withAncestors(p)
		if d := idx[a[len(a)-1]]; d != nil {
			v, ok := d.files[p[strings.LastIndexByte(p, '/')+1:]]
			return v, ok
		}
		return nil, false
	}
	dir = func(a string) ([]string, bool) {
		if v, ok := ovDirs[a]; ok {
			return v, true
		}
		if d := idx[a]; d != nil && d.own != nil {
			return d.own, true
		}
		return nil, false
	}
	return file, dir, true
}
