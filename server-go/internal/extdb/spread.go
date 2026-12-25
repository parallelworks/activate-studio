package extdb

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// Spread is a spread tree: the pristine copy of the records of one prefix
// family for one file system, sharded by inode so that no path or name is
// involved and an index can be rebuilt from the source and refilled from
// here. The db of inode 123456789 with two digits a level is
// <Top>/<Prefix>/<Fsid>/89/67/45.db, as in GUFI's plan for system-level
// external databases and as GUFI's gufi_spread_shard_path.sh names it from
// the inode's unsigned decimal text (the last two digits, the two before,
// the two before those, zero padded). Every db holds the prefix's tables
// (Schema).
type Spread struct {
	Top, Prefix, Fsid string
	// Alone says only one artifact is loaded into the tree's fsid folder
	// (a library's), so a load that finds no record of it there (the
	// tree an earlier Studio wrote, or a load stopped partway) writes the
	// folder again from the artifact, as new dbs, in place of loading
	// every record into the dbs it holds.
	Alone bool
}

// spreadDigits are the digits of each level: level 1, level 2, and the db
// files within a level 2 folder.
var spreadDigits = [3]int{2, 2, 2}

// Check reports a spread whose names cannot be folder names.
func (s Spread) Check() error {
	if s.Top == "" {
		return errors.New("extdb: a spread tree needs its top folder")
	}
	for _, n := range []string{s.Prefix, s.Fsid} {
		if n == "" || n == "." || n == ".." || strings.ContainsAny(n, "/\\\x00") {
			return fmt.Errorf("extdb: %q cannot name a spread tree folder", n)
		}
	}
	return nil
}

// Path is the db that holds an inode's records.
func (s Spread) Path(inode uint64) string {
	parts := []string{s.Top, s.Prefix, s.Fsid}
	n := inode
	for i, d := range spreadDigits {
		mod := uint64(1)
		for j := 0; j < d; j++ {
			mod *= 10
		}
		part := fmt.Sprintf("%0*d", d, n%mod)
		n /= mod
		if i == len(spreadDigits)-1 {
			part += ".db"
		}
		parts = append(parts, part)
	}
	return filepath.Join(parts...)
}

// configure writes the two configuration databases of GUFI's plan at the
// spread tree's top, fsid.db and extdbprefix.db, and the prefix's .sql,
// once.
func (s Spread) configure() error {
	if err := os.MkdirAll(s.Top, 0o755); err != nil {
		return err
	}
	// The prefix's .sql follows the schema this Studio writes, so one
	// written by an earlier Studio is replaced; LegacyPrefix's is written
	// once, as before.
	sqlPath := filepath.Join(s.Top, s.Prefix+".sql")
	if Legacy(s.Prefix) {
		if _, err := os.Stat(sqlPath); err != nil {
			if err := os.WriteFile(sqlPath, []byte(LegacySchema), 0o644); err != nil {
				return err
			}
		}
	} else if b, err := os.ReadFile(sqlPath); err != nil || string(b) != Schema {
		if err := os.WriteFile(sqlPath, []byte(Schema), 0o644); err != nil {
			return err
		}
	}
	exec := func(file string, stmts ...string) error {
		db, err := sql.Open("sqlite", sqliteuri.File(file, "_pragma=busy_timeout(60000)"))
		if err != nil {
			return err
		}
		defer db.Close()
		for _, st := range stmts {
			if _, err := db.Exec(st); err != nil {
				return fmt.Errorf("%s: %w", file, err)
			}
		}
		return nil
	}
	if err := exec(filepath.Join(s.Top, "fsid.db"),
		"CREATE TABLE IF NOT EXISTS fsid (fsid TEXT PRIMARY KEY, path TEXT, type TEXT, comments TEXT)",
		"INSERT OR IGNORE INTO fsid (fsid) VALUES ("+quote(s.Fsid)+")"); err != nil {
		return err
	}
	stmts := []string{
		"CREATE TABLE IF NOT EXISTS prefix (prefix TEXT PRIMARY KEY, level1digits INT, level2digits INT, sublevel2digits INT, sqlpath TEXT, spreadtop TEXT)",
		"CREATE TABLE IF NOT EXISTS prefixtables (prefix TEXT, tablename TEXT, tabledesc TEXT, PRIMARY KEY (prefix, tablename))",
		fmt.Sprintf("INSERT OR IGNORE INTO prefix VALUES (%s, %d, %d, %d, %s, %s)", quote(s.Prefix), spreadDigits[0], spreadDigits[1], spreadDigits[2], quote(sqlPath), quote(s.Top)),
	}
	desc := map[string]string{"ext_assets": "one row per asset of a file", "ext_bm25": "the text of each asset in chunks (fts5)", "ext_vectors": "a vector of each chunk (vec0, cosine, unit length)"}
	for _, t := range prefixTables(s.Prefix) {
		stmts = append(stmts, fmt.Sprintf("INSERT OR IGNORE INTO prefixtables VALUES (%s, %s, %s)", quote(s.Prefix), quote(t), quote(desc[t])))
	}
	return exec(filepath.Join(s.Top, "extdbprefix.db"), stmts...)
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// openShard opens a db of the prefix's tables, taking the write lock at
// the start of each transaction. With create, its folder is made, and
// with temp the db is a file of its own being written (a shard before it
// is renamed into place): it is written with no journal and no syncs, and
// synced once by the caller. begin starts a transaction that first makes
// the prefix's tables where they are missing, so a new db costs one
// commit.
func openShard(file string, create, temp bool) (*sql.DB, error) {
	if !create {
		if _, err := os.Stat(file); err != nil {
			return nil, err
		}
	} else if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return nil, err
	}
	dsn := sqliteuri.File(file, "_pragma=busy_timeout(60000)&_txlock=immediate&_pragma=synchronous(NORMAL)")
	if temp {
		dsn = sqliteuri.File(file, "_pragma=journal_mode(OFF)&_pragma=synchronous(OFF)&_txlock=immediate")
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// begin starts a write to a db of the prefix's tables, making them first
// where they are missing; with vecRows, studio_vectors too, which a spread
// tree db keeps and a shard holds only until its ext_vectors is made.
func begin(db *sql.DB, file, prefix string, vecRows bool) (*sql.Tx, error) {
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	schema := schemaFor(prefix, tx)
	// A db written with INTEGER inodes takes text ones before anything
	// is written to it.
	if _, err := textInodes(tx, schema); err != nil {
		tx.Rollback()
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	if vecRows && !Legacy(prefix) {
		schema += "\n" + vecRowsTable + "\n" + vecContentColumn(tx) + "\n" + vecPassageColumn(tx)
	}
	if _, err := tx.Exec(schema); err != nil {
		tx.Rollback()
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return tx, nil
}

// SpreadStats is what loading artifacts into a spread tree did.
type SpreadStats struct {
	Files   int `json:"files"`
	Chunks  int `json:"chunks"`
	Vectors int `json:"vectors"`
	DBs     int `json:"dbs"`
	// Note says how a load that wrote the folder again went otherwise.
	Note string `json:"note,omitempty"`
}

const bm25Cols = "inode, mtime, extra_info, outer_file_uuid, asset_id, chunk_sequence, start_position, end_position, page_start, page_end, audio_start_sec, video_start_sec, video_end_sec, content"
const assetCols = "inode, mtime, extra_info, outer_file_uuid, asset_id, component_type, member_path_json, file_metadata, indexing_provenance, mimetype, asset_route"

// LoadSpread puts the records of an extraction artifact into the spread
// tree: for each file with text, its records in the tree replace those of
// the same inode, mtime and extra_info, under the db's write lock. Other
// versions of a file (other mtimes) are kept.
func LoadSpread(s Spread, artifact string) (SpreadStats, error) {
	return LoadSpreadSince(s, artifact, 0)
}

// LoadSpreadPending is LoadSpreadSince of nothing new: only what the tree
// may lack of the artifact, by what it recorded at its last load (all of
// it when it recorded nothing).
func LoadSpreadPending(s Spread, artifact string) (SpreadStats, error) {
	if _, err := os.Stat(artifact); errors.Is(err, fs.ErrNotExist) {
		return SpreadStats{}, nil
	}
	return LoadSpreadSince(s, artifact, math.MaxInt64)
}

// LoadSpreadSince is LoadSpread of only the files the artifact recorded at
// or after since (Unix seconds): what one run added to an artifact that
// runs keep adding to.
func LoadSpreadSince(s Spread, artifact string, since int64) (SpreadStats, error) {
	var st SpreadStats
	if err := s.Check(); err != nil {
		return st, err
	}
	if err := s.configure(); err != nil {
		return st, err
	}
	art, err := sql.Open("sqlite", sqliteuri.File(artifact, "mode=ro&_pragma=busy_timeout(60000)"))
	if err != nil {
		return st, err
	}
	defer art.Close()
	art.SetMaxOpenConns(1)
	// An artifact of an earlier index-extract has no vectors.
	// LegacyPrefix carries none.
	var hasVecs int
	art.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'studio_vectors'").Scan(&hasVecs)
	if Legacy(s.Prefix) {
		hasVecs = 0
	}
	// The tree records the time from which the artifact's records may not
	// be in it: they are loaded too, whatever since says. A write that
	// stopped partway (in its export, here, or before its shards) left
	// records put but never loaded, which the next write's export passes
	// by; a time alone missed them. With nothing recorded (a new tree, or
	// one an earlier Studio loaded), every record is loaded.
	stateFile := s.stateFile(artifact)
	prev := readState(stateFile)
	folder := filepath.Join(s.Top, s.Prefix, s.Fsid)
	if s.Alone {
		// What a load writing the folder again left when it stopped.
		if err := mendFolder(folder); err != nil {
			return st, err
		}
	}
	if !prev.known {
		since = 0
	} else if prev.through < since {
		since = prev.through
	}
	// Everything put before now is in the tree once this load ends: the
	// write that put it has closed the artifact before loading it.
	// Puts are timed to the second, so one made in this second before the
	// query and one made after it would share a time: with any in this
	// second, the query waits for the next, and the record starts there,
	// so the next load does not put those again.
	through := time.Now().Unix()
	var recent int
	art.QueryRow("SELECT EXISTS (SELECT 1 FROM studio_extract_files WHERE at >= ?)", through).Scan(&recent)
	if recent == 1 {
		time.Sleep(time.Until(time.Unix(through+1, 0)))
		through++
	}
	type asset struct {
		inode uint64
		vals  []any
	}
	q, args := "SELECT "+assetCols+" FROM ext_assets", []any{}
	if since > 0 {
		q += " a WHERE EXISTS (SELECT 1 FROM studio_extract_files f WHERE f.inode = a.inode AND f.mtime = a.mtime AND f.extra_info = a.extra_info AND f.at >= ?)"
		args = append(args, since)
	}
	rows, err := art.Query(q, args...)
	if err != nil {
		return st, fmt.Errorf("%s: %w", artifact, err)
	}
	byDB := map[string][]asset{}
	unread, firstBad := 0, any(nil)
	for rows.Next() {
		vals := make([]any, 11)
		ptrs := make([]any, 11)
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			rows.Close()
			return st, err
		}
		// An artifact written before keeps integers; every inode goes
		// into the tree as text. One that is neither (a floating-point
		// number, an inode above 2^63-1 an INTEGER column could not keep)
		// stops the load before anything is written: a load that went on
		// without those files would leave them out of the library's
		// shards without a word.
		ino, ok := InodeOf(vals[0])
		if !ok {
			unread++
			if unread == 1 {
				firstBad = vals[0]
			}
			continue
		}
		vals[0] = InodeArg(ino)
		p := s.Path(ino)
		byDB[p] = append(byDB[p], asset{ino, vals})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return st, err
	}
	if unread > 0 {
		return st, fmt.Errorf("%s: %d of its records have an inode this version cannot read (the first: %v), so nothing was loaded from it; an artifact made by an earlier index-extract with an inode above 2^63-1 is read again by this version's index-extract files", artifact, unread, firstBad)
	}
	paths := make([]string, 0, len(byDB))
	for p := range byDB {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	if len(paths) == 0 {
		// Nothing to load, so nothing written, but what the tree holds.
		if !prev.known || prev.token != "" {
			if err := writeState(stateFile, loadState{through: max(through, prev.through), known: true}); err != nil {
				return st, err
			}
		}
		return st, nil
	}
	// ext_bm25 is found by asset only through a scan; one scan here
	// gives every chunk's rowid by asset.
	if _, err := art.Exec("CREATE TEMP TABLE chunks AS SELECT asset_id AS a, rowid AS r FROM ext_bm25; CREATE INDEX temp.chunks_a ON chunks(a)"); err != nil {
		return st, fmt.Errorf("%s: %w", artifact, err)
	}
	// What a stopped load left beside the dbs goes.
	if prev.token != "" {
		removeStale(folder, prev.token)
	}
	// The token names this load's new dbs while they are written beside
	// their place, so loads of other artifacts into the tree at the same
	// time keep to their own. The state keeps the time recorded before
	// until this load ends: a stop leaves it, and the next load starts
	// there again.
	token := newLoadToken()
	if err := writeState(stateFile, loadState{through: prev.through, known: prev.known, token: token}); err != nil {
		return st, err
	}
	files := map[[3]any]bool{}
	// A new db is a copy of one made once with the prefix's tables, as
	// begin makes them in an empty db: making them in each took most of a
	// load's time where nearly every db is new (10,000 for 10,000 files).
	// It is named with the token, so what a stop leaves goes with the rest.
	tmpl := ""
	defer func() {
		if tmpl != "" {
			os.Remove(tmpl)
		}
	}()
	fresh := func(file string) (bool, error) {
		if _, err := os.Lstat(file); err == nil {
			return false, nil
		}
		if tmpl == "" {
			t := filepath.Join(folder, "template."+token+".tmp")
			if err := os.MkdirAll(folder, 0o755); err != nil {
				return false, err
			}
			os.Remove(t)
			db, err := openShard(t, true, true)
			if err != nil {
				return false, err
			}
			tx, err := begin(db, t, s.Prefix, true)
			if err == nil {
				err = tx.Commit()
			}
			db.Close()
			if err != nil {
				os.Remove(t)
				return false, err
			}
			tmpl = t
		}
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return false, err
		}
		return true, copyNew(tmpl, file)
	}
	// write puts the records of db p into file: p itself, under its write
	// lock and journal, or a new file beside it, with neither.
	write := func(p, file string, temp bool) (chunks, vectors int, err error) {
		isNew := false
		if temp {
			if isNew, err = fresh(file); err != nil {
				return 0, 0, err
			}
		}
		db, err := openShard(file, true, temp)
		if err != nil {
			return 0, 0, err
		}
		defer db.Close()
		var tx *sql.Tx
		if isNew {
			tx, err = db.Begin()
		} else {
			tx, err = begin(db, p, s.Prefix, true)
		}
		if err != nil {
			return 0, 0, err
		}
		seen := map[[3]any]bool{}
		for _, a := range byDB[p] {
			key := [3]any{a.vals[0], a.vals[1], a.vals[2]}
			if !seen[key] {
				seen[key] = true
				if !files[key] {
					files[key] = true
					st.Files++
				}
				if err := deleteKey(tx, a.vals[0], a.vals[1], a.vals[2], !Legacy(s.Prefix)); err != nil {
					tx.Rollback()
					return 0, 0, err
				}
			}
			if _, err := tx.Exec("INSERT INTO ext_assets ("+assetCols+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)", a.vals...); err != nil {
				tx.Rollback()
				return 0, 0, fmt.Errorf("%s: %w", p, err)
			}
			n, err := copyChunks(art, tx, a.vals[4])
			if err != nil {
				tx.Rollback()
				return 0, 0, fmt.Errorf("%s: %w", p, err)
			}
			chunks += n
			if hasVecs > 0 {
				n, err := copyVecRows(art, tx, a.vals[4])
				if err != nil {
					tx.Rollback()
					return 0, 0, fmt.Errorf("%s: %w", p, err)
				}
				vectors += n
			}
		}
		return chunks, vectors, tx.Commit()
	}
	// A tree with no record of the artifact (one an earlier Studio wrote)
	// takes every record of it. Into the dbs it holds that is a journaled,
	// synced write each, many minutes for a large library; so where the
	// tree holds one library's records, the folder is written again beside
	// itself with no journal, synced once, and swapped in whole. Until the
	// swap every version finds the old folder whole, and a stop leaves only
	// the new one to remove. A db the artifact has nothing for is taken
	// over as it is, and one it has records for is copied and the records
	// put into the copy, so the folder holds what loading into it in place
	// gives. Where the disk has not the room for both, or writing it again
	// fails (a quota statfs does not show, say), the records are loaded
	// into the dbs in place.
	if s.Alone && !prev.known {
		if size, err := dirSize(folder); err == nil && size > 0 {
			if !roomFor(s.Top, size) {
				st.Note = fmt.Sprintf("%s: loaded in place, as the disk has not the room for a second copy of it (%d MB)", folder, size>>20)
			} else {
				again := folder + newFolder + token
				err := writeAgain(folder, again, paths, func(p, f string) error {
					if err := beforeWriteAgain("db", f); err != nil {
						return err
					}
					c, v, err := write(p, f, true)
					st.Chunks, st.Vectors, st.DBs = st.Chunks+c, st.Vectors+v, st.DBs+1
					return err
				})
				if err == nil {
					err = swapIn(again, folder, token)
				}
				if errors.Is(err, errFolderAside) {
					return st, err
				}
				if err == nil {
					syncDir(filepath.Dir(folder))
					if err := writeState(stateFile, loadState{through: max(through, prev.through), known: true}); err != nil {
						return st, err
					}
					mendFolder(folder)
					return st, nil
				}
				os.RemoveAll(again)
				st = SpreadStats{Note: fmt.Sprintf("writing %s again: %v; loaded in place instead", folder, err)}
				files = map[[3]any]bool{}
			}
		}
	}
	// A db the tree holds is written in place, journaled and synced, as
	// another load may write it too. A new one (most of them, as each holds
	// the files of one inode suffix) is written beside its place with no
	// journal or syncs: waiting on the disk for each took most of a load.
	// The new ones are synced together after, and only then put in place,
	// so a crash leaves none half written where a later load would trust
	// it.
	var pending []newSpreadDB
	fail := func(err error) (SpreadStats, error) {
		for _, n := range pending {
			os.Remove(n.tmp)
		}
		return st, err
	}
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			c, v, err := write(p, p, false)
			if err != nil {
				return fail(err)
			}
			st.Chunks, st.Vectors, st.DBs = st.Chunks+c, st.Vectors+v, st.DBs+1
			continue
		}
		n := newSpreadDB{p: p, tmp: p + "." + token + ".tmp", dirs: []string{filepath.Dir(p)}}
		// The folders this load makes for it: each one's own folder holds
		// its name.
		for d := filepath.Dir(p); len(d) > len(s.Top); d = filepath.Dir(d) {
			if _, err := os.Stat(d); err == nil {
				break
			}
			n.dirs = append(n.dirs, filepath.Dir(d))
		}
		os.Remove(n.tmp)
		pending = append(pending, n)
		c, v, err := write(p, n.tmp, true)
		if err != nil {
			return fail(err)
		}
		pending[len(pending)-1].chunks, pending[len(pending)-1].vectors = c, v
	}
	tmps := make([]string, len(pending))
	for i, n := range pending {
		tmps[i] = n.tmp
	}
	if err := syncAll(tmps, false, 16); err != nil {
		return fail(err)
	}
	dirs := map[string]bool{}
	for i, n := range pending {
		// A link does not replace a db another load made meanwhile, as a
		// rename would; there, or where the file system has no links, the
		// records are written into the db in place.
		if err := beforeLink(n.p); err != nil {
			return fail(err)
		}
		if err := os.Link(n.tmp, n.p); err == nil {
			os.Remove(n.tmp)
			for _, d := range n.dirs {
				dirs[d] = true
			}
		} else {
			os.Remove(n.tmp)
			if n.chunks, n.vectors, err = write(n.p, n.p, false); err != nil {
				return fail(err)
			}
		}
		pending[i].tmp = ""
		st.Chunks, st.Vectors, st.DBs = st.Chunks+n.chunks, st.Vectors+n.vectors, st.DBs+1
	}
	// Each new db's name, and each new folder's, is on the disk before the
	// state says the records are in the tree. Most new dbs have a folder
	// of their own (the tree's folders are named by an inode's last
	// digits), so these are as many. The state itself is not waited for:
	// lost in a crash, the next load starts from the time before.
	folders := make([]string, 0, len(dirs))
	for d := range dirs {
		folders = append(folders, d)
	}
	syncAll(folders, true, 16)
	if err := writeState(stateFile, loadState{through: max(through, prev.through), known: true}); err != nil {
		return st, err
	}
	return st, nil
}

// setAside and newFolder mark the folders beside a tree's fsid folder
// that a load writing it again makes: the old one, between two renames
// where the system cannot exchange them, and the one it writes.
const (
	setAside  = ".set-aside-"
	newFolder = ".new-"
)

// errFolderAside is a swap that left the fsid folder aside: the next load
// puts it back.
var errFolderAside = errors.New("the folder is set aside")

// mendFolder finishes what a load writing folder again left: where it
// stopped between its two renames, the old folder is put back; the folder
// it was writing, or the old one after the swap, goes.
func mendFolder(folder string) error {
	dir, base := filepath.Split(folder)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	if _, err := os.Stat(folder); errors.Is(err, fs.ErrNotExist) {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), base+setAside) {
				if err := os.Rename(filepath.Join(dir, e.Name()), folder); err != nil {
					return err
				}
				break
			}
		}
	}
	for _, e := range entries {
		if n := e.Name(); strings.HasPrefix(n, base+setAside) || strings.HasPrefix(n, base+newFolder) {
			os.RemoveAll(filepath.Join(dir, n))
		}
	}
	return nil
}

// writeAgain writes folder again as again: put writes the records of each
// db of paths into its new file, a copy of the db where folder holds it;
// the other dbs of folder are linked in as they are. All of it is on the
// disk when it returns.
func writeAgain(folder, again string, paths []string, put func(p, f string) error) error {
	made := []string{}
	ours := map[string]bool{}
	for _, p := range paths {
		rel, err := filepath.Rel(folder, p)
		if err != nil {
			return err
		}
		ours[rel] = true
		f := filepath.Join(again, rel)
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			return err
		}
		if _, err := os.Stat(p); err == nil {
			if err := copyDB(p, f); err != nil {
				return err
			}
		}
		if err := put(p, f); err != nil {
			return err
		}
		made = append(made, f)
	}
	err := filepath.WalkDir(folder, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(folder, p)
		if d.IsDir() || !strings.HasSuffix(p, ".db") || ours[rel] {
			return nil
		}
		f := filepath.Join(again, rel)
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			return err
		}
		if journaled(p) || os.Link(p, f) != nil {
			if err := copyDB(p, f); err != nil {
				return err
			}
			made = append(made, f)
		}
		return nil
	})
	if err != nil {
		return err
	}
	dirs := []string{}
	filepath.WalkDir(again, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			dirs = append(dirs, p)
		}
		return nil
	})
	if err := syncAll(made, false, 16); err != nil {
		return err
	}
	syncAll(dirs, true, 16)
	return beforeWriteAgain("swap", again)
}

// journaled says whether a db has a journal beside it, which a copy of its
// file alone would lack.
func journaled(p string) bool {
	for _, j := range []string{"-journal", "-wal"} {
		if _, err := os.Stat(p + j); err == nil {
			return true
		}
	}
	return false
}

// copyDB copies the db src to the new file dst: its file as it is, or,
// with a journal beside it, what SQLite reads of it.
func copyDB(src, dst string) error {
	if journaled(src) {
		db, err := sql.Open("sqlite", sqliteuri.File(src, "_pragma=busy_timeout(60000)"))
		if err != nil {
			return err
		}
		defer db.Close()
		_, err = db.Exec("VACUUM INTO ?", dst)
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// exchange swaps two folders' names in one step, where the system can.
var exchange = exchangeDirs

// swapIn puts again in folder's place: one exchange where the system has
// it, two renames otherwise. Unless it returns errFolderAside, folder is
// whole when it returns, the new one with no error and the old one with
// one.
func swapIn(again, folder, token string) error {
	if exchange(again, folder) == nil {
		return nil
	}
	aside := folder + setAside + token
	if err := os.Rename(folder, aside); err != nil {
		return err
	}
	err := beforeWriteAgain("renamed", folder)
	if err == nil {
		err = os.Rename(again, folder)
	}
	if err != nil {
		if rerr := os.Rename(aside, folder); rerr != nil {
			return fmt.Errorf("writing %s again: %v; putting it back from %s: %v; the next write puts it back: %w", folder, err, aside, rerr, errFolderAside)
		}
		return err
	}
	return nil
}

// beforeWriteAgain is called as a load writing the folder again passes a
// step: "db" before each db it writes, "swap" before the swap, "renamed"
// between the two renames. Tests stop or fail it there.
var beforeWriteAgain = func(step, p string) error { return nil }

// dirSize is what the files below dir hold.
func dirSize(dir string) (int64, error) {
	var n int64
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n, err
}

// roomFor says whether the disk at top has the room for another folder of
// size bytes, with a tenth and 64 MiB more; where it cannot tell, yes (a
// load that runs out loads in place).
var roomFor = func(top string, size int64) bool {
	free, ok := freeBytes(top)
	return !ok || free >= size+size/10+64<<20
}

// beforeLink is called before a new db is put in place. Tests make the db
// there first, as another load would, or fail the load there.
var beforeLink = func(p string) error { return nil }

// newSpreadDB is a db a load writes beside its place, p, before it is
// synced and put there.
type newSpreadDB struct {
	p, tmp          string
	chunks, vectors int
	// dirs are the folders whose entries name it, or a folder made for it.
	dirs []string
}

// syncAll syncs files or folders, workers at a time: the disk takes them
// together, where one after another each waits on it. With folders, one a
// file system cannot sync is left to write its entries when it does.
func syncAll(paths []string, folders bool, workers int) error {
	jobs := make(chan string)
	errs := make(chan error, len(paths))
	var wg sync.WaitGroup
	for w := 0; w < min(max(1, workers), len(paths)); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range jobs {
				// A file is opened for writing: Windows syncs no other.
				f, err := os.OpenFile(p, os.O_RDWR, 0)
				if folders {
					f, err = os.Open(p)
				}
				if err == nil {
					err = f.Sync()
					f.Close()
				}
				if err != nil && !folders {
					errs <- fmt.Errorf("syncing %s: %w", p, err)
				}
			}
		}()
	}
	for _, p := range paths {
		jobs <- p
	}
	close(jobs)
	wg.Wait()
	close(errs)
	return <-errs
}

// syncDir syncs a folder's entries. A file system that cannot sync a
// folder is left to write them when it does.
func syncDir(dir string) {
	if f, err := os.Open(dir); err == nil {
		f.Sync()
		f.Close()
	}
}

// loadState is what a spread tree records of loading one artifact into
// it: through, the time (Unix seconds) from which the artifact's records
// may not be in the tree, when known; and the token of a load that began
// and has not ended.
type loadState struct {
	through int64
	known   bool
	token   string
}

// stateFile is the file in the spread tree's top folder that keeps its
// loadState for artifact.
func (s Spread) stateFile(artifact string) string {
	abs, err := filepath.Abs(artifact)
	if err != nil {
		abs = artifact
	}
	h := sha256.Sum256([]byte(abs))
	return filepath.Join(s.Top, fmt.Sprintf(".load-%s-%s-%x", s.Prefix, s.Fsid, h[:6]))
}

// readState reads a loadState: "<through or -> <token or ->".
func readState(file string) loadState {
	b, err := os.ReadFile(file)
	if err != nil {
		return loadState{}
	}
	f := strings.Fields(string(b))
	var st loadState
	if len(f) > 0 {
		if n, err := strconv.ParseInt(f[0], 10, 64); err == nil {
			st.through, st.known = n, true
		}
	}
	if len(f) > 1 && f[1] != "-" {
		st.token = f[1]
	}
	return st
}

// writeState replaces a loadState whole.
func writeState(file string, st loadState) error {
	through, token := "-", "-"
	if st.known {
		through = strconv.FormatInt(st.through, 10)
	}
	if st.token != "" {
		token = st.token
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	tmp := file + ".new"
	if err := os.WriteFile(tmp, []byte(through+" "+token+"\n"), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// loadClock is the clock a load's token is drawn from; tests change it.
var loadClock = time.Now

// loadSeq counts this process's loads.
var loadSeq atomic.Int64

// newLoadToken names one load's new dbs while they are written: its own
// in this process by a count, and in another (a container's, whose pid
// may be this one's) by a random part, whatever the clock. Two loads
// that drew one token wrote one file beside a new db, and lost records
// or found it locked.
func newLoadToken() string {
	b := make([]byte, 4)
	rand.Read(b)
	return fmt.Sprintf("%d-%d-%d-%s", os.Getpid(), loadClock().UnixNano(), loadSeq.Add(1), hex.EncodeToString(b))
}

// removeStale removes the files a stopped load left beside the dbs below
// top, named with its token.
func removeStale(top, token string) {
	suffix := "." + token + ".tmp"
	filepath.WalkDir(top, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, suffix) {
			os.Remove(p)
		}
		return nil
	})
}

const vecRowCols = "asset_id, outer_file_uuid, chunk_id, passage, vector_mechanism, vector_model_name, vector_native_dimensions, embedding, chunk_content"

// deleteKey removes one version of a file's records, with vecs its
// studio_vectors too.
func deleteKey(tx *sql.Tx, inode, mtime, extra any, vecs bool) error {
	tables := []string{"ext_bm25"}
	if vecs {
		tables = append(tables, "studio_vectors")
	}
	for _, t := range tables {
		if _, err := tx.Exec("DELETE FROM "+t+" WHERE asset_id IN (SELECT asset_id FROM ext_assets WHERE inode = ? AND mtime = ? AND extra_info IS ?)", inode, mtime, extra); err != nil {
			return err
		}
	}
	_, err := tx.Exec("DELETE FROM ext_assets WHERE inode = ? AND mtime = ? AND extra_info IS ?", inode, mtime, extra)
	return err
}

// copyChunks copies an asset's ext_bm25 rows from src into tx.
func copyChunks(src *sql.DB, tx *sql.Tx, assetID any) (int, error) {
	rows, err := src.Query("SELECT "+bm25Cols+" FROM ext_bm25 WHERE rowid IN (SELECT r FROM temp.chunks WHERE a = ?)", assetID)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		vals := make([]any, 14)
		ptrs := make([]any, 14)
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return n, err
		}
		vals[0] = inodeValue(vals[0])
		if _, err := tx.Exec("INSERT INTO ext_bm25 ("+bm25Cols+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)", vals...); err != nil {
			return n, err
		}
		n++
	}
	return n, rows.Err()
}

// copyVecRows copies an asset's studio_vectors rows from src into tx.
func copyVecRows(src *sql.DB, tx *sql.Tx, assetID any) (int, error) {
	cols := vecRowCols
	var col, pass int
	src.QueryRow("SELECT count(*) FROM pragma_table_info('studio_vectors') WHERE name = 'chunk_content'").Scan(&col)
	src.QueryRow("SELECT count(*) FROM pragma_table_info('studio_vectors') WHERE name = 'passage'").Scan(&pass)
	if col == 0 {
		// Written before studio_vectors had chunk_content.
		cols = strings.Replace(cols, ", chunk_content", ", NULL", 1)
	}
	if pass == 0 {
		// Written before a chunk could be several passages.
		cols = strings.Replace(cols, ", passage", ", 0", 1)
	}
	rows, err := src.Query("SELECT "+cols+" FROM studio_vectors WHERE asset_id = ?", assetID)
	if err != nil {
		return 0, err
	}
	var all [][]any
	for rows.Next() {
		vals := make([]any, 9)
		ptrs := make([]any, 9)
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			rows.Close()
			return 0, err
		}
		all = append(all, vals)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, v := range all {
		if _, err := tx.Exec("INSERT OR REPLACE INTO studio_vectors ("+vecRowCols+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)", v...); err != nil {
			return 0, err
		}
	}
	return len(all), nil
}

// MigrateSpread moves a spread tree the Studio wrote under LegacyPrefix to
// Prefix, once: the folder is renamed, and its dbs get the new views the
// next time they are written. It reports whether it moved one.
func MigrateSpread(top string) (bool, error) {
	old, cur := filepath.Join(top, LegacyPrefix), filepath.Join(top, Prefix)
	if _, err := os.Stat(old); err != nil {
		return false, nil
	}
	if _, err := os.Stat(cur); err == nil {
		return false, nil
	}
	if err := os.Rename(old, cur); err != nil {
		return false, err
	}
	os.Remove(filepath.Join(top, LegacyPrefix+".sql"))
	return true, nil
}

// copyNew copies src to a new file dst, which must not be there.
func copyNew(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dst)
	}
	return err
}
