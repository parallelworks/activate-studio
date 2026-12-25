package extdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/dbstamp"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// Shards are named and classed as GUFI main's spread_to_external names
// them, judged against the folder's owner: <prefix>_ur.db when the
// folder's owner owns the file and may read it, <prefix>_gr.db when the
// folder's group is the file's and may read it, <prefix>_or.db when
// others may read it, and <prefix>_<uid>_<gid>.db, of the file's own
// owner and group, for anything else. Attaching a shard is then the
// permission check: its mode lets in those its name says.
const (
	ReadUser  = "ur"
	ReadGroup = "gr"
	ReadOther = "or"
	// ReadNone is the class of a file none of the others fit, whose
	// shard is named by its uid and gid.
	ReadNone = ""
)

// ShardClass is the class of a file of this owner and mode in a folder
// of this owner, in GUFI's order.
func ShardClass(mode, uid, gid, duid, dgid int64) string {
	switch {
	case uid == duid && mode&0o400 != 0:
		return ReadUser
	case gid == dgid && mode&0o040 != 0:
		return ReadGroup
	case mode&0o004 != 0:
		return ReadOther
	}
	return ReadNone
}

// ShardName is the shard of a prefix for a class, and for ReadNone the
// file's uid and gid.
func ShardName(prefix, class string, uid, gid int64) string {
	if class == ReadNone {
		return fmt.Sprintf("%s_%d_%d.db", prefix, uid, gid)
	}
	return prefix + "_" + class + ".db"
}

// shardMode is a shard's permissions: readable by those its class names,
// and for ReadNone the narrowest of its files' own. Unlike GUFI's, the
// owner may always read and write it, so a Studio that is not root (and
// cannot give a shard away) still reads the shards it writes.
func shardMode(class string, fileMode int64) os.FileMode {
	switch class {
	case ReadOther:
		return 0o644
	case ReadGroup:
		return 0o640
	case ReadUser:
		return 0o600
	}
	return os.FileMode(fileMode)&0o666 | 0o600
}

// ShardModeOf is the mode the writer gives the shard named name, known
// for the shards of a class (not those of a uid and gid, whose mode is
// their files' narrowest).
func ShardModeOf(name string) (os.FileMode, bool) {
	for _, class := range []string{ReadUser, ReadGroup, ReadOther} {
		if name == Prefix+"_"+class+".db" {
			return shardMode(class, 0), true
		}
	}
	return 0, false
}

// The shard classes of LegacyPrefix: studio_XX_uid_gid.db, where XX says
// who may read the files whose records it holds, judged against the
// folder: OR when others may read the file, GR when the folder's group
// may, UR when the folder's owner may, and NA for none of those, as the
// Studio named them before the preview.
const (
	legacyOther = "OR"
	legacyGroup = "GR"
	legacyUser  = "UR"
	legacyNone  = "NA"
)

// legacyShardClass is ShardClass for LegacyPrefix.
func legacyShardClass(mode, uid, gid, duid, dgid int64) string {
	switch {
	case mode&0o004 != 0:
		return legacyOther
	case mode&0o040 != 0 && gid == dgid:
		return legacyGroup
	case mode&0o400 != 0 && uid == duid:
		return legacyUser
	}
	return legacyNone
}

// legacyShardMode is shardMode for LegacyPrefix: for NA the file's own.
func legacyShardMode(class string, fileMode int64) os.FileMode {
	switch class {
	case legacyOther:
		return 0o644
	case legacyGroup:
		return 0o640
	case legacyUser:
		return 0o600
	}
	return os.FileMode(fileMode) & 0o666
}

// shardOf is a file's shard name and class in a folder, for a prefix.
func shardOf(prefix string, mode, uid, gid, duid, dgid int64) (name, class string) {
	if Legacy(prefix) {
		class = legacyShardClass(mode, uid, gid, duid, dgid)
		return fmt.Sprintf("%s_%s_%d_%d.db", prefix, class, uid, gid), class
	}
	class = ShardClass(mode, uid, gid, duid, dgid)
	return ShardName(prefix, class, uid, gid), class
}

// modeOf is shardMode for a prefix.
func modeOf(prefix, class string, fileMode int64) os.FileMode {
	if Legacy(prefix) {
		return legacyShardMode(class, fileMode)
	}
	return shardMode(class, fileMode)
}

// ShardPattern matches the names of a prefix's shards.
func ShardPattern(prefix string) *regexp.Regexp {
	if Legacy(prefix) {
		return regexp.MustCompile(`^` + regexp.QuoteMeta(prefix) + `_(OR|GR|UR|NA)_[0-9]+_[0-9]+\.db$`)
	}
	return regexp.MustCompile(`^` + regexp.QuoteMeta(prefix) + `_(ur|gr|or|[0-9]+_[0-9]+)\.db$`)
}

// legacyShard matches the shards the Studio wrote before
// (studio_UR_501_20.db), removed wherever a refill finds them.
var legacyShard = regexp.MustCompile(`^` + LegacyPrefix + `_(OR|GR|UR|NA)_[0-9]+_[0-9]+\.db$`)

// ShardStats is what refilling an index's shards did.
type ShardStats struct {
	Dirs   int `json:"dirs"`
	Files  int `json:"files"`
	Shards int `json:"shards"`
	// Removed counts shards of the prefix that no file needs any more.
	Removed int `json:"removed"`
	// Unchowned counts shards left owned by this account because only
	// root may give a file to another.
	Unchowned int `json:"unchowned,omitempty"`
	// Legacy counts the earlier Studio's shards removed (studio_*).
	Legacy int `json:"legacy,omitempty"`
	// Vectors counts the shards given ext_vectors, and VectorError is the
	// first failure to make one; such a shard keeps its text alone.
	Vectors     int    `json:"vectors,omitempty"`
	VectorError string `json:"vectorError,omitempty"`
	// Reused counts the shards kept as they were (Keep): whole, and
	// holding what the fill would write.
	Reused int `json:"reused,omitempty"`
}

// vecRunBytes is the most statement text one gufi_sqlite3 run of a
// group's vectors is given. Each statement is an argument, and a system
// limits its arguments together (about 2 MB on Linux, 1 MB on macOS), so
// a group's run larger than that would not start at all.
var vecRunBytes = 512 << 10

// ShardOptions are FillShardsWith's options.
type ShardOptions struct {
	// Keep keeps a folder's shards already in place where they are whole
	// and hold what the fill would write now (shardsProven), as a write
	// stopped partway leaves them; any other is written again.
	Keep bool
	// GufiSqlite3, when set, gives each shard whose files have vectors in
	// the spread tree an ext_vectors (VecShards); without it shards hold
	// text alone.
	GufiSqlite3 string
	Ctx         context.Context
	// Only, when set, picks the folders (paths on disk) whose shards are
	// written; every other folder keeps the shards it has. A library whose
	// text and vectors are in its shards alone has them written again only
	// in the folders an index update wrote the Studio's tables into.
	Only func(dir string) bool
	// Artifact is the artifact the spread tree was loaded from. Where it
	// holds vectors and GufiSqlite3 is set, a folder Only passes by that
	// has a shard with no ext_vectors is written if the spread tree has
	// vectors of that shard's files (v1.235 wrote the shards without them,
	// say). A library with no vectors makes no such lookup.
	Artifact string
	// Check, with Only, keeps a folder Only passes by only where its shards
	// are as a write would give them from its db.db (shardsCurrent), and
	// writes it otherwise; the converter asks for it. Without it such a
	// folder keeps its shards and is counted, as the Studio's own write
	// keeps them: a shard changed outside an index pass stays as it is.
	Check bool
	// Threads bounds how many new shards are synced at once (dropJobs).
	Threads int
}

// OpenedForTest, when set, is called with each database a fill opens to
// read a folder's db.db or shards, so tests can count them.
var OpenedForTest func(path string)

func openedForTest(path string) {
	if OpenedForTest != nil {
		OpenedForTest(path)
	}
}

// hasShard says whether a folder holds a shard of the prefix GUFI's
// format names.
func hasShard(dir string) bool {
	pat := ShardPattern(Prefix)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if pat.MatchString(e.Name()) {
			return true
		}
	}
	return false
}

type indexFile struct {
	inode                 uint64
	mtime, uid, gid, mode int64
}

// IndexEntry is a file of an index folder's db.db.
type IndexEntry struct {
	Name                        string
	Inode                       uint64
	Mtime, Size, UID, GID, Mode int64
}

// WalkIndex calls fn with each folder of the index at root that has a
// db.db, as a path relative to root ("" for root itself, with slashes),
// and the files its db.db lists.
func WalkIndex(root string, fn func(dir string, files []IndexEntry) error) error {
	return walkIndex(root, fn)
}

func walkIndex(root string, fn func(dir string, files []IndexEntry) error) error {
	return filepath.WalkDir(root, func(dir string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		dbFile := filepath.Join(dir, "db.db")
		if _, err := os.Stat(dbFile); err != nil {
			return nil
		}
		files, _, _, err := readEntries(dbFile)
		if err != nil {
			return fmt.Errorf("%s: %w", dbFile, err)
		}
		rel, _ := filepath.Rel(root, dir)
		if rel == "." {
			rel = ""
		}
		return fn(filepath.ToSlash(rel), files)
	})
}

// ParseInode reads an inode as GUFI writes it (the unsigned number as
// text) and as the Studio's words and gchunks keep it.
func ParseInode(s string) (uint64, bool) {
	n, err := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
	return n, err == nil
}

// FillShards writes the permission shards of every folder of the index
// at root from the spread tree: each file in a folder's db.db whose inode
// and mtime have records there (with this extra_info) gets them in the
// shard of its class, beside db.db. A folder's shards are written whole
// each time, through a temporary file renamed into place, so records of
// files that changed or went are not kept, and a shard no file needs is
// removed.
func FillShards(s Spread, root, extraInfo string) (ShardStats, error) {
	return FillShardsWith(s, root, extraInfo, ShardOptions{})
}

// FillShardsWith is FillShards with options.
func FillShardsWith(s Spread, root, extraInfo string, o ShardOptions) (ShardStats, error) {
	var st ShardStats
	if err := s.Check(); err != nil {
		return st, err
	}
	ctx := o.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	legacy := Legacy(s.Prefix)
	vec := o.GufiSqlite3 != "" && !legacy
	mine := ShardPattern(s.Prefix)
	// Asked once: whether a kept shard without vectors may be missing some.
	askVecs := vec && o.Only != nil && o.Check && o.Artifact != "" && artifactVectors(o.Artifact) > 0
	spreads := map[string]*sql.DB{}
	defer func() {
		for _, db := range spreads {
			if db != nil {
				db.Close()
			}
		}
	}()
	spread := func(inode uint64) *sql.DB {
		p := s.Path(inode)
		db, ok := spreads[p]
		if !ok {
			db, _ = openShard(p, false, false)
			spreads[p] = db
		}
		return db
	}
	// The new shards of up to 50 folders are synced together, a few at a
	// time, and only then renamed into place, each folder's old ones that
	// it no longer holds removed after; the folders are synced after, so
	// the shards are on the disk under their names when the fill ends.
	var group []pendingFolder
	syncs := dropJobs(o.Threads)
	// The schema of a shard written now, for Keep, made at its first use.
	var ref shardRef
	var refErr error
	// noVectors, once set, is why the rest of the fill writes text alone.
	noVectors := ""
	// vectors gives the group's shards with vectors their ext_vectors, in
	// as few gufi_sqlite3 runs as their statements fit (vecRunBytes).
	// gufi_sqlite3 writes a waiting shard with no journal and no sync, so
	// where a run fails it may have left any of its shards torn: each is
	// written again from the spread tree and tried alone, and one that
	// fails alone is written again with its text alone. Where every shard
	// of a run fails alone (a gufi_sqlite3 with no sqlite-vec, say), the
	// rest of the fill is written with text alone (noVectors), not tried
	// three times a shard. A stop ends the fill.
	vectors := func() error {
		type item struct{ gi, i, size int }
		var items []item
		for gi, f := range group {
			for i, ps := range f.tmps {
				if ps.vectors {
					size := 0
					for _, st := range vecStatements(ShardVectors{Path: ps.tmp, Vectors: ps.vecRows}) {
						size += len(st) + 1
					}
					items = append(items, item{gi, i, size})
				}
			}
		}
		for len(items) > 0 {
			n, size := 1, items[0].size
			for n < len(items) && size+items[n].size <= vecRunBytes {
				size += items[n].size
				n++
			}
			run := items[:n]
			items = items[n:]
			var all []ShardVectors
			for _, it := range run {
				ps := group[it.gi].tmps[it.i]
				all = append(all, ShardVectors{Path: ps.tmp, Vectors: ps.vecRows})
			}
			err := VecShards(ctx, o.GufiSqlite3, all)
			if err == nil {
				st.Vectors += len(all)
				continue
			}
			if cerr := ctx.Err(); cerr != nil {
				return cerr
			}
			made := 0
			for _, it := range run {
				f := &group[it.gi]
				ps := &f.tmps[it.i]
				files := f.want[filepath.Base(ps.file)]
				if noVectors == "" {
					again, err := writeShard(ps.file, s.Prefix, files, spread, extraInfo, ps.mode, true)
					if err != nil {
						return err
					}
					*ps = again
					err = VecShards(ctx, o.GufiSqlite3, []ShardVectors{{Path: ps.tmp, Vectors: ps.vecRows}})
					if err == nil {
						st.Vectors++
						made++
						continue
					}
					if cerr := ctx.Err(); cerr != nil {
						return cerr
					}
					if st.VectorError == "" {
						st.VectorError = err.Error()
					}
				}
				text, err := writeShard(ps.file, s.Prefix, files, spread, extraInfo, ps.mode, false)
				if err != nil {
					return err
				}
				*ps = text
			}
			if made == 0 && len(run) > 1 && noVectors == "" {
				noVectors = st.VectorError
				st.VectorError = fmt.Sprintf("gufi_sqlite3 made the vectors of none of %d shards, each tried alone (%s); the rest are written with their text alone", len(run), noVectors)
			}
		}
		return nil
	}
	flush := func() error {
		if err := vectors(); err != nil {
			return err
		}
		for _, f := range group {
			names := make([]string, 0, len(f.want))
			for n := range f.want {
				names = append(names, n)
			}
			sort.Strings(names)
			files := make([]string, 0, len(f.tmps))
			for _, ps := range f.tmps {
				files = append(files, ps.tmp)
			}
			stampShards(f.dbFile, names, files)
		}
		var files []string
		for _, f := range group {
			for _, ps := range f.tmps {
				files = append(files, ps.tmp)
			}
		}
		beforeShardSync()
		if err := syncAll(files, false, syncs); err != nil {
			return err
		}
		var dirs []string
		for len(group) > 0 {
			f := group[0]
			for len(f.tmps) > 0 {
				ps := f.tmps[0]
				unchowned, err := ps.place()
				if err != nil {
					return err
				}
				f.tmps = f.tmps[1:]
				group[0].tmps = f.tmps
				if unchowned {
					st.Unchowned++
				}
				st.Shards++
				st.Files += ps.files
			}
			entries, _ := os.ReadDir(f.dir)
			for _, e := range entries {
				switch {
				case mine.MatchString(e.Name()) && f.want[e.Name()] == nil:
					if os.Remove(filepath.Join(f.dir, e.Name())) == nil {
						st.Removed++
					}
				case !legacy && legacyShard.MatchString(e.Name()):
					if os.Remove(filepath.Join(f.dir, e.Name())) == nil {
						st.Legacy++
					}
				}
			}
			dirs = append(dirs, f.dir)
			group = group[1:]
		}
		syncAll(dirs, true, syncs)
		return nil
	}
	err := filepath.WalkDir(root, func(dir string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		// A fill whose context ended (the server stopping) writes no more
		// folders: its caller's write is stopped partway, not done.
		if err := ctx.Err(); err != nil {
			return err
		}
		dbFile := filepath.Join(dir, "db.db")
		if _, err := os.Stat(dbFile); err != nil {
			return nil
		}
		if o.Only != nil && !o.Only(dir) && !o.Check {
			// Kept as they are, and counted, so the stats are the tree's.
			entries, _ := os.ReadDir(dir)
			for _, e := range entries {
				if mine.MatchString(e.Name()) {
					files, vecs := shardHolds(filepath.Join(dir, e.Name()))
					st.Shards++
					st.Files += files
					if vecs {
						st.Vectors++
					}
				}
			}
			return nil
		}
		if o.Only != nil && !o.Only(dir) {
			// Kept as they are, and counted, so the stats are the tree's,
			// unless a write would give them otherwise.
			hasText := func(f indexFile) bool {
				src := spread(f.inode)
				var n int
				return src != nil && src.QueryRow("SELECT count(*) FROM ext_assets WHERE inode = ? AND mtime = ? AND extra_info IS ?", InodeArg(f.inode), f.mtime, extraInfo).Scan(&n) == nil && n > 0
			}
			var hasVecs func(indexFile) bool
			if askVecs {
				hasVecs = func(f indexFile) bool {
					src := spread(f.inode)
					var n int
					return src != nil && src.QueryRow("SELECT EXISTS (SELECT 1 FROM ext_assets a JOIN studio_vectors v ON v.asset_id = a.asset_id WHERE a.inode = ? AND a.mtime = ? AND a.extra_info IS ?)", InodeArg(f.inode), f.mtime, extraInfo).Scan(&n) == nil && n > 0
				}
			}
			if kept, ok := shardsCurrent(dir, dbFile, s.Prefix, mine, hasText, hasVecs); ok {
				st.Shards, st.Files, st.Vectors = st.Shards+kept.Shards, st.Files+kept.Files, st.Vectors+kept.Vectors
				return nil
			}
		}
		st.Dirs++
		files, duid, dgid, err := readDir(dbFile)
		if err != nil {
			return fmt.Errorf("%s: %w", dbFile, err)
		}
		want := map[string][]indexFile{}
		modes := map[string]int64{}
		classes := map[string]string{}
		for _, f := range files {
			src := spread(f.inode)
			if src == nil {
				continue
			}
			var n int
			if err := src.QueryRow("SELECT count(*) FROM ext_assets WHERE inode = ? AND mtime = ? AND extra_info IS ?", InodeArg(f.inode), f.mtime, extraInfo).Scan(&n); err != nil || n == 0 {
				continue
			}
			name, class := shardOf(s.Prefix, f.mode, f.uid, f.gid, duid, dgid)
			if _, ok := modes[name]; !ok {
				modes[name] = f.mode
			}
			classes[name] = class
			// A ReadNone shard takes the narrowest mode of its files.
			modes[name] &= f.mode
			want[name] = append(want[name], f)
		}
		names := make([]string, 0, len(want))
		for n := range want {
			names = append(names, n)
		}
		sort.Strings(names)
		// Shards a stopped write put in place are kept where they are
		// proven to be what this fill would write.
		if o.Keep && !legacy {
			if ref == nil && refErr == nil {
				ref, refErr = makeShardRef(s.Prefix, spread, extraInfo)
			}
			if refErr == nil {
				shardModes := make(map[string]os.FileMode, len(names))
				for _, name := range names {
					shardModes[name] = modeOf(s.Prefix, classes[name], modes[name])
				}
				if kept, ok := shardsProven(dir, s.Prefix, mine, want, shardModes, spread, extraInfo, vec, ref); ok {
					stampKept(dbFile, dir, names)
					st.Shards, st.Files, st.Vectors = st.Shards+kept.Shards, st.Files+kept.Files, st.Vectors+kept.Vectors
					st.Reused += kept.Shards
					return nil
				}
			}
		}
		var tmps []pendingShard
		for _, name := range names {
			ps, err := writeShard(filepath.Join(dir, name), s.Prefix, want[name], spread, extraInfo, modeOf(s.Prefix, classes[name], modes[name]), vec && noVectors == "")
			if err != nil {
				for _, t := range tmps {
					os.Remove(t.tmp)
				}
				return err
			}
			tmps = append(tmps, ps)
		}
		// Their vectors are made with the group's (vectors, in flush).
		group = append(group, pendingFolder{dir, dbFile, tmps, want})
		if len(group) >= dropBatch {
			return flush()
		}
		return nil
	})
	if err == nil {
		err = flush()
	}
	for _, f := range group {
		for _, ps := range f.tmps {
			os.Remove(ps.tmp)
		}
	}
	return st, err
}

// beforeShardSync runs, for tests, as a group's waiting shards are about
// to be synced.
var beforeShardSync = func() {}

// pendingFolder is a folder whose new shards are written beside their
// places, and the shards it is to hold.
// stampShards records names, the shards written from dbFile, in its
// stamp, and stamps each of files with its build, so a sync can tell a
// set written from it from a mixed or partial one.
func stampShards(dbFile string, names, files []string) {
	build, err := dbstamp.SetExt(dbFile, names)
	if err != nil || build == 0 {
		return
	}
	for _, f := range files {
		if h, err := dbstamp.Open(f); err == nil {
			dbstamp.PutBuild(h, build)
			h.Close()
		}
	}
}

// stampKept stamps the shards kept in dir as stampShards does those
// written, unless dbFile and they already say they belong together: a
// folder indexed again keeps shards proven the same, and its new stamp
// names none until then.
func stampKept(dbFile, dir string, names []string) {
	files := make([]string, len(names))
	for i, n := range names {
		files[i] = filepath.Join(dir, n)
	}
	if s, ok, err := dbstamp.Read(dbFile); err == nil && ok && slices.Equal(s.Ext, names) {
		same := true
		for _, f := range files {
			if t, ok, err := dbstamp.Read(f); err != nil || !ok || t.Build != s.Build {
				same = false
				break
			}
		}
		if same {
			return
		}
	}
	stampShards(dbFile, names, files)
}

type pendingFolder struct {
	dir    string
	dbFile string
	tmps   []pendingShard
	want   map[string][]indexFile
}

// shardHolds is how many files a shard holds, and whether it has
// ext_vectors.
func shardHolds(file string) (files int, vectors bool) {
	openedForTest(file)
	db, err := sql.Open("sqlite", sqliteuri.File(file, "mode=ro&_pragma=busy_timeout(30000)"))
	if err != nil {
		return 0, false
	}
	defer db.Close()
	db.QueryRow("SELECT count(*) FROM ext_assets").Scan(&files)
	var n int
	db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'ext_vectors'").Scan(&n)
	return files, n > 0
}

// shardsCurrent says whether a folder's shards are as a write would give
// them from its db.db as it is, reading the spread tree only for files no
// shard holds: each reads, holds its files' text (and vectors, where it has ext_vectors), and
// each of its records is of a file db.db lists, with the same mtime, that
// the file's mode and owner put in that shard; and the shard has the mode,
// and where this account could give it them the owner and group, a write
// would; and a file db.db lists that none of them holds has no text in the
// spread tree (hasText); and, where hasVecs is given, a shard with no
// ext_vectors holds no file with vectors there. A file whose text changed,
// or that went, or whose mode, owner or group (or the folder's) changed, or
// a shard or record of one gone, or vectors a shard lacks, fails it. Its
// counts are the shards'.
func shardsCurrent(dir, dbFile, prefix string, mine *regexp.Regexp, hasText, hasVecs func(indexFile) bool) (ShardStats, bool) {
	var kept ShardStats
	files, duid, dgid, err := readDir(dbFile)
	if err != nil {
		return kept, false
	}
	byInode := make(map[uint64]indexFile, len(files))
	order := make(map[uint64]int, len(files))
	for i, f := range files {
		byInode[f.inode] = f
		order[f.inode] = i
	}
	held := make(map[uint64]bool, len(files))
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !mine.MatchString(e.Name()) {
			continue
		}
		file := filepath.Join(dir, e.Name())
		// One open for all it asks: each open reads the schema again,
		// which is most of what a kept folder costs.
		openedForTest(file)
		db, err := sql.Open("sqlite", sqliteuri.File(file, "mode=ro&_pragma=busy_timeout(30000)"))
		if err != nil {
			return kept, false
		}
		db.SetMaxOpenConns(1)
		n, vecs, ok := shardReadsDB(db)
		if !ok {
			db.Close()
			return kept, false
		}
		rows, err := db.Query("SELECT inode, mtime FROM ext_assets")
		if err != nil {
			db.Close()
			return kept, false
		}
		var class string
		var mode int64
		first, firstAt, seen := indexFile{}, -1, 0
		good := true
		for good && rows.Next() {
			var v any
			var mtime int64
			if rows.Scan(&v, &mtime) != nil {
				good = false
				break
			}
			inode, ok := InodeOf(v)
			f, listed := byInode[inode]
			if !ok || !listed || f.mtime != mtime {
				good = false
				break
			}
			name, c := shardOf(prefix, f.mode, f.uid, f.gid, duid, dgid)
			if name != e.Name() {
				good = false
				break
			}
			if seen == 0 {
				mode = f.mode
			}
			class, mode = c, mode&f.mode
			if at := order[inode]; firstAt < 0 || at < firstAt {
				first, firstAt = f, at
			}
			held[inode] = true
			if !vecs && hasVecs != nil && hasVecs(f) {
				good = false
				break
			}
			seen++
		}
		good = good && rows.Err() == nil
		rows.Close()
		db.Close()
		if !good || seen == 0 {
			return kept, false
		}
		fi, err := os.Stat(file)
		if err != nil || fi.Mode().Perm() != modeOf(prefix, class, mode).Perm() {
			return kept, false
		}
		if uid, gid, ok := ownerOf(fi); ok && (uid != first.uid || gid != first.gid) && canChown(first.uid, first.gid) {
			return kept, false
		}
		kept.Shards++
		kept.Files += n
		if vecs {
			kept.Vectors++
		}
	}
	if kept.Shards == 0 {
		return kept, false
	}
	for _, f := range files {
		if !held[f.inode] && hasText(f) {
			return kept, false
		}
	}
	return kept, true
}

// canChown says whether this account may give a file this owner and
// group, as a write of its shard tries to.
func canChown(uid, gid int64) bool {
	if os.Geteuid() == 0 {
		return true
	}
	if uid != int64(os.Geteuid()) {
		return false
	}
	if gid == int64(os.Getegid()) {
		return true
	}
	groups, _ := os.Getgroups()
	for _, g := range groups {
		if int64(g) == gid {
			return true
		}
	}
	return false
}

// shardReads is how many files a shard holds, whether it has ext_vectors,
// and whether it reads at all.
func shardReads(file string) (files int, vectors bool, ok bool) {
	db, err := sql.Open("sqlite", sqliteuri.File(file, "mode=ro&_pragma=busy_timeout(30000)"))
	if err != nil {
		return 0, false, false
	}
	defer db.Close()
	return shardReadsDB(db)
}

// shardReadsDB is shardReads on a shard open.
func shardReadsDB(db *sql.DB) (files int, vectors bool, ok bool) {
	if err := db.QueryRow("SELECT count(*) FROM ext_assets").Scan(&files); err != nil {
		return 0, false, false
	}
	// Its files' text, which search by words reads: asked of the table that
	// holds the chunks, which needs no fts5 set up as ext_bm25 does, and
	// of the schema, that ext_bm25 itself is there.
	var text int
	if err := db.QueryRow("SELECT EXISTS (SELECT 1 FROM ext_bm25_content) AND EXISTS (SELECT 1 FROM sqlite_master WHERE name = 'ext_bm25')").Scan(&text); err != nil || (files > 0 && text == 0) {
		return files, false, false
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'ext_vectors'").Scan(&n); err != nil {
		return 0, false, false
	}
	// And its vectors' rows, which vec0 keeps in a table of its own.
	if n > 0 {
		var rows int
		if err := db.QueryRow("SELECT count(*) FROM ext_vectors_rowids").Scan(&rows); err != nil {
			return files, true, false
		}
	}
	return files, n > 0, true
}

// ShardFiles counts the files a folder's shards in GUFI's format hold.
func ShardFiles(dir string) int { return len(ShardInodes(dir)) }

// ShardInodes are the inodes of the files a folder's shards in GUFI's
// format hold records of, whether a shard keeps them as text or, written
// before, as integers.
func ShardInodes(dir string) []uint64 {
	pat := ShardPattern(Prefix)
	entries, _ := os.ReadDir(dir)
	seen := map[uint64]bool{}
	var out []uint64
	for _, e := range entries {
		if !pat.MatchString(e.Name()) {
			continue
		}
		db, err := sql.Open("sqlite", sqliteuri.File(filepath.Join(dir, e.Name()), "mode=ro&_pragma=busy_timeout(30000)"))
		if err != nil {
			continue
		}
		rows, err := db.Query("SELECT DISTINCT inode FROM ext_assets")
		if err == nil {
			for rows.Next() {
				var v any
				if rows.Scan(&v) != nil {
					continue
				}
				if n, ok := InodeOf(v); ok && !seen[n] {
					seen[n] = true
					out = append(out, n)
				}
			}
			rows.Close()
		}
		db.Close()
	}
	return out
}

// readDir is a folder's files from its db.db, and the folder's owner.
func readDir(dbFile string) ([]indexFile, int64, int64, error) {
	openedForTest(dbFile)
	es, duid, dgid, err := readEntries(dbFile)
	out := make([]indexFile, len(es))
	for i, e := range es {
		out[i] = indexFile{inode: e.Inode, mtime: e.Mtime, uid: e.UID, gid: e.GID, mode: e.Mode}
	}
	return out, duid, dgid, err
}

// readEntries is a folder's files from its db.db, and the folder's owner.
// GUFI keeps an inode as unsigned text; an index from an earlier GUFI with
// an INT64 column holds integers, read as the inode's signed pattern.
func readEntries(dbFile string) ([]IndexEntry, int64, int64, error) {
	out, duid, dgid, _, err := readEntriesCounted(dbFile)
	return out, duid, dgid, err
}

// readEntriesCounted is readEntries, with the number of entries passed by
// because their inode could not be read.
func readEntriesCounted(dbFile string) ([]IndexEntry, int64, int64, int, error) {
	db, err := sql.Open("sqlite", sqliteuri.File(dbFile, "mode=ro&_pragma=busy_timeout(60000)"))
	if err != nil {
		return nil, 0, 0, 0, err
	}
	defer db.Close()
	var duid, dgid int64
	if err := db.QueryRow("SELECT uid, gid FROM summary WHERE isroot = 1 LIMIT 1").Scan(&duid, &dgid); err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, 0, 0, 0, err
		}
	}
	rows, err := db.Query("SELECT name, inode, mtime, size, uid, gid, mode FROM entries WHERE type = 'f'")
	if err != nil {
		return nil, 0, 0, 0, err
	}
	defer rows.Close()
	var out []IndexEntry
	bad := 0
	for rows.Next() {
		var ino any
		var f IndexEntry
		var size sql.NullInt64
		if err := rows.Scan(&f.Name, &ino, &f.Mtime, &size, &f.UID, &f.GID, &f.Mode); err != nil {
			return nil, 0, 0, 0, err
		}
		f.Size = size.Int64
		n, ok := InodeOf(ino)
		if !ok {
			bad++
			continue
		}
		f.Inode = n
		out = append(out, f)
	}
	return out, duid, dgid, bad, rows.Err()
}

// pendingShard is a shard written to its temporary file, to be put in
// place by finish.
type pendingShard struct {
	tmp, file string
	files     int
	uid, gid  int64
	mode      os.FileMode
	// vectors says its studio_vectors has rows, for VecShards; vecRows is
	// how many, which sets ext_vectors' chunk size.
	vectors bool
	vecRows int
}

// writeShard writes one shard whole from the spread tree to a temporary
// file beside it; with vec, the files' vectors go into its studio_vectors.
func writeShard(file, prefix string, files []indexFile, spread func(uint64) *sql.DB, extraInfo string, mode os.FileMode, vec bool) (pendingShard, error) {
	ps := pendingShard{tmp: file + ".tmp", file: file, files: len(files), mode: mode}
	if len(files) > 0 {
		ps.uid, ps.gid = files[0].uid, files[0].gid
	}
	os.Remove(ps.tmp)
	// Its owner alone may read it until it is in place, with its own mode.
	if err := os.MkdirAll(filepath.Dir(ps.tmp), 0o755); err != nil {
		return ps, err
	}
	f, err := os.OpenFile(ps.tmp, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return ps, err
	}
	f.Close()
	db, err := openShard(ps.tmp, true, true)
	if err != nil {
		os.Remove(ps.tmp)
		return ps, err
	}
	tx, err := begin(db, ps.tmp, prefix, vec)
	if err != nil {
		db.Close()
		return ps, err
	}
	fail := func(err error) (pendingShard, error) {
		tx.Rollback()
		db.Close()
		os.Remove(ps.tmp)
		return ps, fmt.Errorf("%s: %w", file, err)
	}
	nvec := 0
	for _, f := range files {
		src := spread(f.inode)
		n, err := copyKey(src, tx, f.inode, f.mtime, extraInfo, vec)
		if err != nil {
			return fail(err)
		}
		nvec += n
	}
	if vec && nvec == 0 {
		if _, err := tx.Exec("DROP TABLE studio_vectors"); err != nil {
			return fail(err)
		}
	}
	ps.vectors = nvec > 0
	ps.vecRows = nvec
	if err := tx.Commit(); err != nil {
		return fail(err)
	}
	db.Close()
	return ps, nil
}

// place renames a written shard, synced, into place with its mode and
// owner, and reports whether it could not be given to the files' owner.
func (ps pendingShard) place() (bool, error) {
	// Written with no syncs, and synced (FillShardsWith) before the rename
	// puts it in place whole.
	// Its owner first, then its mode: a chown clears the set-id bits a
	// mode gave.
	unchowned := false
	if ps.files > 0 && (int64(os.Getuid()) != ps.uid || int64(os.Getgid()) != ps.gid) {
		if os.Chown(ps.tmp, int(ps.uid), int(ps.gid)) != nil {
			unchowned = true
		}
	}
	if err := os.Chmod(ps.tmp, ps.mode); err != nil {
		os.Remove(ps.tmp)
		return false, err
	}
	return unchowned, os.Rename(ps.tmp, ps.file)
}

// copyKey copies one version of a file's records from a spread db, with
// vec its vectors too, and says how many vectors it copied.
func copyKey(src *sql.DB, tx *sql.Tx, inode uint64, mtime int64, extra string, vec bool) (int, error) {
	// A spread tree db written before keeps integers: its INTEGER column
	// reads the text bound here as the number. Every inode goes into the
	// shard as text.
	rows, err := src.Query("SELECT "+assetCols+" FROM ext_assets WHERE inode = ? AND mtime = ? AND extra_info IS ?", InodeArg(inode), mtime, extra)
	if err != nil {
		return 0, err
	}
	var assets [][]any
	for rows.Next() {
		vals := make([]any, 11)
		ptrs := make([]any, 11)
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			rows.Close()
			return 0, err
		}
		assets = append(assets, vals)
	}
	rows.Close()
	nvec := 0
	for _, a := range assets {
		a[0] = inodeValue(a[0])
		if _, err := tx.Exec("INSERT INTO ext_assets ("+assetCols+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)", a...); err != nil {
			return 0, err
		}
		crows, err := src.Query("SELECT "+bm25Cols+" FROM ext_bm25 WHERE asset_id = ?", a[4])
		if err != nil {
			return 0, err
		}
		var chunks [][]any
		for crows.Next() {
			vals := make([]any, 14)
			ptrs := make([]any, 14)
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := crows.Scan(ptrs...); err != nil {
				crows.Close()
				return 0, err
			}
			chunks = append(chunks, vals)
		}
		crows.Close()
		for _, c := range chunks {
			c[0] = inodeValue(c[0])
			if _, err := tx.Exec("INSERT INTO ext_bm25 ("+bm25Cols+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)", c...); err != nil {
				return 0, err
			}
		}
		if vec {
			var has int
			src.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'studio_vectors'").Scan(&has)
			if has > 0 {
				n, err := copyVecRows(src, tx, a[4])
				if err != nil {
					return 0, err
				}
				nvec += n
			}
		}
	}
	return nvec, nil
}
