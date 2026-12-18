package index

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/dbstamp"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
)

// A sync looks only at folders whose files changed, so a folder database
// changed underneath (deleted, replaced by another tool, restored from a
// backup, damaged) went unseen until its files changed. Now every database
// the Studio writes carries a stamp (dbstamp), and a stats file beside the
// sync's record keeps each index folder's and database file's inode, size,
// modified time, mode and owner. Each sync stats them, unopened; only a
// folder whose database differs from what was recorded is opened and
// judged, and a database that is the Studio's own for this folder and holds
// what its folder holds now is kept, as a restored one is.

// Why a folder is indexed again, as the footer and log say it.
const (
	whyMissing  = "index missing"
	whyOutside  = "changed outside the Studio"
	whyDamaged  = "damaged"
	whySettings = "built at other settings"
	whyStale    = "older than its folder"
	whyAccess   = "its permissions could not be put back"
)

// SettingsDigest is the digest of what decides what an index's folder
// databases hold, from the record it was last built or synced at: its
// depth, the file types it does not read, and whether text is kept per
// file. A database stamped at another digest was built for other settings.
func SettingsDigest(r DepthRecord) string {
	b, _ := json.Marshal(struct {
		Depth     Depth    `json:"d"`
		SkipTypes []string `json:"t,omitempty"`
		FileLevel bool     `json:"f,omitempty"`
	}{r.Depth, r.SkipTypes, posixaccess.FileLevel()})
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}

// ---- the stats file ----

// fileID is a file's identity as a sync records it.
type fileID struct {
	Ino   uint64 `json:"i,omitempty"`
	Size  int64  `json:"s,omitempty"`
	Mtime int64  `json:"m"`
	Mode  uint32 `json:"p,omitempty"`
	Uid   uint32 `json:"u,omitempty"`
	Gid   uint32 `json:"g,omitempty"`
}

func idOf(path string, st os.FileInfo) fileID {
	uid, gid := ownerOf(st)
	id := fileID{Ino: inodeOf(path, st), Mtime: st.ModTime().UnixNano(), Mode: uint32(st.Mode().Perm()), Uid: uid, Gid: gid}
	if !st.IsDir() {
		id.Size = st.Size()
	}
	return id
}

// folderIDs are an index folder's own identity, its db.db's, and its
// external database files'.
type folderIDs struct {
	Dir fileID            `json:"d"`
	DB  fileID            `json:"f"`
	Ext map[string]fileID `json:"x,omitempty"`
}

func (a folderIDs) same(b folderIDs) bool {
	if a.Dir != b.Dir || a.DB != b.DB || len(a.Ext) != len(b.Ext) {
		return false
	}
	for k, v := range a.Ext {
		if w, ok := b.Ext[k]; !ok || w != v {
			return false
		}
	}
	return true
}

// IDsPath is where the stats file of the sync record state is kept:
// sweep-state-ids.tsv beside sweep-state.json for the main library,
// sync-state-ids.tsv beside sync-state.json for an added one.
func IDsPath(state string) string { return strings.TrimSuffix(state, ".json") + "-ids.tsv" }

// CheckedPath marks that a library's databases were judged once since the
// upgrade that brought stamps: until then a database with no stamp but its
// depth's tables is kept, since none had one.
func CheckedPath(state string) string { return strings.TrimSuffix(state, ".json") + "-checked" }

// IndexIDs is a library's stats file.
type IndexIDs struct {
	path string
	m    map[string]folderIDs
	// Lost: there was none to read, or it would not read.
	Lost bool
}

// LoadIDs is the stats file kept beside the sync record state.
func LoadIDs(state string) IndexIDs {
	x := IndexIDs{path: IDsPath(state), m: map[string]folderIDs{}}
	st, err := os.Stat(x.path)
	if err != nil {
		x.Lost = true
		return x
	}
	// Each sync reads the file the last one wrote: kept in memory while
	// the file is as this process last read or wrote it.
	idsCache.Lock()
	c, hit := idsCache.m[x.path]
	idsCache.Unlock()
	if hit && c.size == st.Size() && c.mtime.Equal(st.ModTime()) {
		x.m = c.m
		return x
	}
	b, err := os.ReadFile(x.path)
	if err != nil {
		x.Lost = true
		return x
	}
	m, ok := parseIDs(b)
	if !ok {
		x.Lost = true
		return x
	}
	x.m = m
	remember(x.path, m)
	return x
}

// idsCache holds the stats files this process last read or wrote, by
// path, with the size and modified time they had then. A map in it is
// never changed: a sync makes a new one.
var idsCache = struct {
	sync.Mutex
	m map[string]idsCached
}{m: map[string]idsCached{}}

type idsCached struct {
	size  int64
	mtime time.Time
	m     map[string]folderIDs
}

func remember(path string, m map[string]folderIDs) {
	st, err := os.Stat(path)
	idsCache.Lock()
	defer idsCache.Unlock()
	if err != nil {
		delete(idsCache.m, path)
		return
	}
	idsCache.m[path] = idsCached{size: st.Size(), mtime: st.ModTime(), m: m}
}

// The stats file is read on every sync, so it is plain lines rather than
// JSON, which took 9 ms to read for 4,000 folders: a header, then one line
// per folder, its path, its folder's and its db.db's stats, then each
// external database file's name and stats, tab-separated; a stat is
// inode, size, modified time (ns), mode, uid and gid, space-separated.
const idsHeader = "studio-index-ids 1"

func formatID(b []byte, f fileID) []byte {
	b = strconv.AppendUint(b, f.Ino, 10)
	b = append(b, ' ')
	b = strconv.AppendInt(b, f.Size, 10)
	b = append(b, ' ')
	b = strconv.AppendInt(b, f.Mtime, 10)
	b = append(b, ' ')
	b = strconv.AppendUint(b, uint64(f.Mode), 10)
	b = append(b, ' ')
	b = strconv.AppendUint(b, uint64(f.Uid), 10)
	b = append(b, ' ')
	return strconv.AppendUint(b, uint64(f.Gid), 10)
}

func parseID(s string) (fileID, bool) {
	var v [6]uint64
	for i := range v {
		j := strings.IndexByte(s, ' ')
		f := s
		if i < 5 {
			if j < 0 {
				return fileID{}, false
			}
			f, s = s[:j], s[j+1:]
		}
		var err error
		if i == 1 || i == 2 {
			var n int64
			n, err = strconv.ParseInt(f, 10, 64)
			v[i] = uint64(n)
		} else {
			v[i], err = strconv.ParseUint(f, 10, 64)
		}
		if err != nil {
			return fileID{}, false
		}
	}
	return fileID{Ino: v[0], Size: int64(v[1]), Mtime: int64(v[2]), Mode: uint32(v[3]), Uid: uint32(v[4]), Gid: uint32(v[5])}, true
}

func formatIDs(m map[string]folderIDs) []byte {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	b := make([]byte, 0, len(m)*120)
	b = append(b, idsHeader+"\n"...)
	for _, k := range keys {
		v := m[k]
		b = append(b, k...)
		b = append(b, '\t')
		b = formatID(b, v.Dir)
		b = append(b, '\t')
		b = formatID(b, v.DB)
		names := make([]string, 0, len(v.Ext))
		for n := range v.Ext {
			names = append(names, n)
		}
		slices.Sort(names)
		for _, n := range names {
			b = append(b, '\t')
			b = append(b, n...)
			b = append(b, '\t')
			b = formatID(b, v.Ext[n])
		}
		b = append(b, '\n')
	}
	return b
}

// parseIDs reads a stats file; ok is false for one that is not whole.
func parseIDs(b []byte) (map[string]folderIDs, bool) {
	text := string(b)
	head, rest, found := strings.Cut(text, "\n")
	if !found || head != idsHeader || !strings.HasSuffix(rest, "\n") && rest != "" {
		return nil, false
	}
	m := map[string]folderIDs{}
	for _, line := range strings.Split(strings.TrimSuffix(rest, "\n"), "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) < 3 || len(f)%2 == 0 {
			return nil, false
		}
		d, ok1 := parseID(f[1])
		db, ok2 := parseID(f[2])
		if !ok1 || !ok2 {
			return nil, false
		}
		v := folderIDs{Dir: d, DB: db}
		for i := 3; i+1 < len(f); i += 2 {
			x, ok := parseID(f[i+1])
			if !ok {
				return nil, false
			}
			if v.Ext == nil {
				v.Ext = map[string]fileID{}
			}
			v.Ext[f[i]] = x
		}
		m[f[0]] = v
	}
	return m, true
}

// Save writes ids as the stats file.
func (x IndexIDs) Save(ids map[string]folderIDs) error {
	if err := os.MkdirAll(filepath.Dir(x.path), 0o755); err != nil {
		return err
	}
	b := formatIDs(ids)
	tmp := x.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, x.path); err != nil {
		return err
	}
	remember(x.path, ids)
	return nil
}

// Recorded is the stats a sync recorded for rel.
func (x IndexIDs) Recorded(rel string) (folderIDs, bool) {
	v, ok := x.m[rel]
	return v, ok
}

// RemoveIDs removes the stats file and the mark of the state file state.
func RemoveIDs(state string) {
	os.Remove(IDsPath(state))
	os.Remove(CheckedPath(state))
}

// isShard is whether name is an external database file the Studio writes
// ShardModeOf is the mode an external database file of that name is
// written with (extdb.ShardModeOf, set by libapi: extdb's tests import
// this package, so it cannot import extdb).
var ShardModeOf = func(name string) (os.FileMode, bool) { return 0, false }

// beside a folder's db.db.
func isShard(name string) bool {
	return strings.HasSuffix(name, ".db") && (strings.HasPrefix(name, "ext_") || strings.HasPrefix(name, "studio_"))
}

// statFolder is the identity of the index folder dir now: an error when
// its db.db is not there.
func statFolder(dir string, ext []string) (folderIDs, error) {
	dst, err := os.Stat(dir)
	if err != nil {
		return folderIDs{}, err
	}
	fst, err := os.Stat(filepath.Join(dir, "db.db"))
	if err != nil {
		return folderIDs{}, err
	}
	ids := folderIDs{Dir: idOf(dir, dst), DB: idOf(filepath.Join(dir, "db.db"), fst)}
	for _, n := range ext {
		if st, err := os.Stat(filepath.Join(dir, n)); err == nil {
			if ids.Ext == nil {
				ids.Ext = map[string]fileID{}
			}
			ids.Ext[n] = idOf(filepath.Join(dir, n), st)
		}
	}
	return ids, nil
}

// statListed is statFolder with the external files found in dir.
func statListed(dir string) (folderIDs, error) {
	var ext []string
	if es, err := os.ReadDir(dir); err == nil {
		for _, e := range es {
			if !e.IsDir() && isShard(e.Name()) {
				ext = append(ext, e.Name())
			}
		}
	}
	return statFolder(dir, ext)
}

// ---- stamping ----

// StampTree stamps the folder databases of the index tree at tree, built
// from the source folder src at settings: all of them, or (alone) the top
// one only. A folder whose source cannot be read is left unstamped, and so
// judged again at its next sync.
func StampTree(tree, src, settings string, alone bool) error {
	var dirs []string
	if alone {
		dirs = []string{""}
	} else {
		dirs = indexDirs(tree)
	}
	return eachParallel(dirs, func(rel string) error {
		db := filepath.Join(tree, rel, "db.db")
		if _, err := os.Stat(db); err != nil {
			return nil
		}
		srcDir := filepath.Join(src, rel)
		sst, err := os.Stat(srcDir)
		if err != nil {
			return nil
		}
		return dbstamp.Write(db, dbstamp.Stamp{Dev: devOf(sst), Ino: inodeOf(srcDir, sst), Settings: settings, Build: dbstamp.NewBuild()})
	})
}

// RestampSettings gives every stamped database in the index tree at tree
// the settings digest settings: a change of depth applied in place.
func RestampSettings(tree, settings string) error {
	return eachParallel(indexDirs(tree), func(rel string) error {
		db := filepath.Join(tree, rel, "db.db")
		h, err := dbstamp.Open(db)
		if err != nil {
			return nil
		}
		defer h.Close()
		s, ok, err := dbstamp.Get(h)
		if err != nil || !ok || s.Settings == settings {
			return nil
		}
		s.Settings = settings
		return dbstamp.Put(h, s)
	})
}

// indexDirs are the folders of the index tree at tree, "" first.
func indexDirs(tree string) []string {
	out := []string{""}
	for i := 0; i < len(out); i++ {
		es, err := os.ReadDir(filepath.Join(tree, out[i]))
		if err != nil {
			continue
		}
		for _, e := range es {
			if e.IsDir() {
				out = append(out, filepath.ToSlash(filepath.Join(out[i], e.Name())))
			}
		}
	}
	return out
}

func eachParallel(items []string, fn func(string) error) error {
	var (
		mu    sync.Mutex
		first error
		wg    sync.WaitGroup
	)
	work := make(chan string)
	for range min(8, max(2, runtime.NumCPU())) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for it := range work {
				if err := fn(it); err != nil {
					mu.Lock()
					if first == nil {
						first = err
					}
					mu.Unlock()
				}
			}
		}()
	}
	for _, it := range items {
		work <- it
	}
	close(work)
	wg.Wait()
	return first
}

// ---- the check ----

var errSkipped = errors.New("skipped")

// IntegrityIn is what a sync's check of its index reads.
type IntegrityIn struct {
	// Src is the source folder, Index the index tree built from it.
	Src, Index string
	Scan       Scan
	IDs        IndexIDs
	// Settings is the digest of the record the index was last built or
	// synced at (SettingsDigest).
	Settings string
	// Legacy keeps a database with no stamp that has its depth's tables:
	// the first sync after the upgrade, before any had a stamp.
	Legacy bool
	// Text is whether the depth holds text.
	Text bool
	// Full judges every database: the stats file or the sync record was
	// lost.
	Full bool
	// Skip are folders the sync indexes again anyway (their files
	// changed): not judged, in a check that is not Full.
	Skip func(rel string) bool
	// Damaged are databases a search found damaged, by folder, and
	// CheckAll asks for SQLite's quick_check on every one ("Check index").
	Damaged  []string
	CheckAll bool
}

// IntegrityOut is what the check found.
type IntegrityOut struct {
	// Redo are the folders to index again, with why.
	Redo map[string]string
	// Passed are the folders judged and kept: up to date with their
	// folder, whatever the sync record says.
	Passed map[string]bool
	// IDs are the stats of every folder found as recorded or kept.
	IDs map[string]folderIDs
	// Orphans are index folders with no source folder (Full only).
	Orphans []string
	// Fixed are folders whose permissions were put back.
	Fixed []string
	// Checked counts the databases opened.
	Checked int
}

// CheckIndex is a sync's check of its index: every folder's database
// statted against the stats file, and those that differ, or all of them
// when Full, opened and judged (judge).
func CheckIndex(in IntegrityIn) IntegrityOut {
	out := IntegrityOut{Redo: map[string]string{}, Passed: map[string]bool{}, IDs: map[string]folderIDs{}}
	var mu sync.Mutex
	damaged := map[string]bool{}
	for _, rel := range in.Damaged {
		damaged[rel] = true
	}
	// The index folders statted in parallel, as the scan statted the
	// source's: on a file server each stat is a round trip.
	type statted struct {
		now folderIDs
		err error
	}
	stats := make([]statted, len(in.Scan.Order))
	idx := make([]string, len(in.Scan.Order))
	for i := range idx {
		idx[i] = strconv.Itoa(i)
	}
	eachParallel(idx, func(is string) error {
		i, _ := strconv.Atoi(is)
		rel := in.Scan.Order[i]
		if underAny(rel, in.Scan.Denied) {
			stats[i].err = errSkipped
			return nil
		}
		was, _ := in.IDs.Recorded(rel)
		var names []string
		for n := range was.Ext {
			names = append(names, n)
		}
		stats[i].now, stats[i].err = statFolder(filepath.Join(in.Index, rel), names)
		return nil
	})
	var judge []string
	for i, rel := range in.Scan.Order {
		if stats[i].err == errSkipped {
			continue
		}
		was, had := in.IDs.Recorded(rel)
		now, err := stats[i].now, stats[i].err
		switch {
		case err != nil && errors.Is(err, fs.ErrNotExist):
			if in.Skip != nil && in.Skip(rel) {
				continue
			}
			out.Redo[rel] = whyMissing
		case err != nil:
			continue
		case in.Full || in.CheckAll || damaged[rel] || !had || !now.same(was):
			if !in.Full && in.Skip != nil && in.Skip(rel) && !damaged[rel] && !in.CheckAll {
				continue
			}
			judge = append(judge, rel)
		default:
			out.IDs[rel] = now
		}
	}
	eachParallel(judge, func(rel string) error {
		why, ids := judgeFolder(in, rel, in.CheckAll || damaged[rel])
		mu.Lock()
		defer mu.Unlock()
		out.Checked++
		switch why {
		case "":
			out.Passed[rel] = true
			out.IDs[rel] = ids
		case "fixed":
			out.Passed[rel] = true
			out.IDs[rel] = ids
			out.Fixed = append(out.Fixed, rel)
		default:
			out.Redo[rel] = why
		}
		return nil
	})
	slices.Sort(out.Fixed)
	if in.Full {
		out.Orphans = orphans(in)
	}
	return out
}

// judgeFolder opens rel's database and says why it must be indexed again,
// "" when it is kept, or "fixed" when it is kept once its permissions were
// put back, with its stats then.
func judgeFolder(in IntegrityIn, rel string, quick bool) (string, folderIDs) {
	dir := filepath.Join(in.Index, rel)
	src := filepath.Join(in.Src, rel)
	sst, err := os.Stat(src)
	if err != nil {
		return whyMissing, folderIDs{}
	}
	h, err := dbstamp.OpenRead(filepath.Join(dir, "db.db"))
	if err != nil {
		return whyDamaged, folderIDs{}
	}
	defer h.Close()
	tables, err := tablesOf(h)
	if err != nil {
		return whyDamaged, folderIDs{}
	}
	if quick {
		var res string
		if err := h.QueryRow("PRAGMA quick_check").Scan(&res); err != nil || res != "ok" {
			return whyDamaged, folderIDs{}
		}
	}
	if !tables["summary"] || !tables["entries"] {
		return whyOutside, folderIDs{}
	}
	stamp, stamped, err := dbstamp.Get(h)
	if err != nil {
		return whyDamaged, folderIDs{}
	}
	ext := shardsIn(dir)
	switch {
	case stamped:
		if stamp.Ino != inodeOf(src, sst) || stamp.Dev != devOf(sst) {
			return whyOutside, folderIDs{}
		}
		if stamp.Settings != in.Settings {
			return whySettings, folderIDs{}
		}
		// A database indexed again keeps the external files of the one
		// before until the writer writes them again from it: its stamp
		// names none until then.
		if len(stamp.Ext) > 0 && !slices.Equal(stamp.Ext, ext) {
			return whyOutside, folderIDs{}
		}
		for _, n := range stamp.Ext {
			s, ok, err := dbstamp.Read(filepath.Join(dir, n))
			if err != nil {
				return whyDamaged, folderIDs{}
			}
			if !ok || s.Build != stamp.Build {
				return whyOutside, folderIDs{}
			}
		}
	case !in.Legacy:
		return whyOutside, folderIDs{}
	case in.Text && !tables["words"] && len(ext) == 0:
		return whyOutside, folderIDs{}
	}
	if !current(h, rel, sst, in.Scan) {
		return whyStale, folderIDs{}
	}
	why := ""
	if fixed, ok := putBackAccess(dir, sst, ext); !ok {
		return whyAccess, folderIDs{}
	} else if fixed {
		why = "fixed"
	}
	ids, err := statFolder(dir, ext)
	if err != nil {
		return whyMissing, folderIDs{}
	}
	return why, ids
}

func tablesOf(h *sql.DB) (map[string]bool, error) {
	rows, err := h.Query("SELECT name FROM sqlite_master WHERE type = 'table'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	t := map[string]bool{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		t[n] = true
	}
	return t, rows.Err()
}

func shardsIn(dir string) []string {
	var out []string
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		if !e.IsDir() && isShard(e.Name()) {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	return out
}

// current is whether a folder database holds its folder as it is now, by
// GUFI's own record of the folder in it: its name where it sits, and its
// times no older than the folder's and its files' now. A database restored
// from before an edit, a file added or a file removed is older than its
// folder.
func current(h *sql.DB, rel string, sst os.FileInfo, sc Scan) bool {
	var (
		name                             string
		mtime, ctime, maxmtime, maxctime sql.NullInt64
	)
	err := h.QueryRow("SELECT name, mtime, ctime, maxmtime, maxctime FROM summary LIMIT 1").Scan(&name, &mtime, &ctime, &maxmtime, &maxctime)
	if err != nil {
		if err = h.QueryRow("SELECT name, mtime, ctime FROM summary LIMIT 1").Scan(&name, &mtime, &ctime); err != nil {
			return false
		}
	}
	if rel != "" && filepath.Base(filepath.FromSlash(name)) != filepath.Base(filepath.FromSlash(rel)) {
		return false
	}
	if mtime.Valid && mtime.Int64 != sst.ModTime().Unix() {
		return false
	}
	latest := max(mtime.Int64, maxmtime.Int64)
	if v, ok := sc.Latest[rel]; ok && latest < v/1000 {
		return false
	}
	newest := max(ctime.Int64, maxctime.Int64)
	if v, ok := sc.Ctime[rel]; ok && ctime.Valid && newest < v/1000 {
		return false
	}
	return true
}

// putBackAccess gives the index folder dir its source folder's mode and
// owner, as a build does, and each external file the mode its writer gives
// it. fixed: something was put back; ok: dir ends with them.
func putBackAccess(dir string, sst os.FileInfo, ext []string) (fixed, ok bool) {
	if runtime.GOOS == "windows" {
		return false, true
	}
	dst, err := os.Stat(dir)
	if err != nil {
		return false, false
	}
	if dst.Mode().Perm() != sst.Mode().Perm() {
		if os.Chmod(dir, sst.Mode().Perm()) != nil {
			return false, false
		}
		fixed = true
	}
	// Only root gives an index folder its source's owner; a Studio that is
	// not root owns what it builds.
	du, dg := ownerOf(dst)
	su, sg := ownerOf(sst)
	if !lockingUser() && (du != su || dg != sg) {
		if matchOwner(dir, sst) != nil {
			return fixed, false
		}
		fixed = true
	}
	for _, n := range ext {
		want, known := ShardModeOf(n)
		if !known {
			continue
		}
		p := filepath.Join(dir, n)
		if st, err := os.Stat(p); err == nil && st.Mode().Perm() != want {
			if os.Chmod(p, want) != nil {
				return fixed, false
			}
			fixed = true
		}
	}
	return fixed, true
}

// orphans are the index folders whose source folder is gone, keeping one
// whose source could not be read.
func orphans(in IntegrityIn) []string {
	var out []string
	for _, rel := range indexDirs(in.Index)[1:] {
		if _, ok := in.Scan.Latest[rel]; ok || underAny(rel, in.Scan.Denied) {
			continue
		}
		if slices.ContainsFunc(out, func(o string) bool { return strings.HasPrefix(rel, o+"/") }) {
			continue
		}
		if _, err := os.Lstat(filepath.Join(in.Src, rel)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		out = append(out, rel)
	}
	return out
}

// Keep records ids, the stats of the folders now: those checked or kept
// as they were, and each of indexed, statted now.
func (x IndexIDs) Keep(index string, ids map[string]folderIDs, indexed []string) error {
	next := make(map[string]folderIDs, len(ids)+len(indexed))
	for k, v := range ids {
		next[k] = v
	}
	for _, rel := range indexed {
		dir := filepath.Join(index, rel)
		if v, err := statListed(dir); err == nil {
			next[rel] = v
		} else {
			delete(next, rel)
		}
	}
	return x.Save(next)
}

// KeepTree records the stats of every folder of the index tree at index:
// a full build's.
func (x IndexIDs) KeepTree(index string) error {
	next := map[string]folderIDs{}
	var mu sync.Mutex
	eachParallel(indexDirs(index), func(rel string) error {
		if v, err := statListed(filepath.Join(index, rel)); err == nil {
			mu.Lock()
			next[rel] = v
			mu.Unlock()
		}
		return nil
	})
	return x.Save(next)
}

// TakeAccess gives the index folder dest the mode and owner GUFI gave the
// folder built from the same source (built): a folder indexed again alone
// swaps in only its db.db, so its folder would keep permissions its
// source no longer has.
func TakeAccess(dest, built string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	bst, err := os.Stat(built)
	if err != nil {
		return err
	}
	if dst, err := os.Stat(dest); err == nil && dst.Mode().Perm() != bst.Mode().Perm() {
		if err := os.Chmod(dest, bst.Mode().Perm()); err != nil {
			return err
		}
	}
	return matchOwner(dest, bst)
}
