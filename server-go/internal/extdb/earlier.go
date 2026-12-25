package extdb

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// ArtifactFile is the artifact a library's records are kept in (a folder
// library's, a library converted on another system, a bucket library's):
// the text, chunks and vectors read from its files, every inode as text.
// The name says so. A Studio that reads inodes only as integers (v1.235
// and before) does not look for it: it finds no artifact of its own and
// starts one, with INTEGER inodes, at the name it knows
// (EarlierArtifactFile, EarlierBucketArtifactFile). Given an artifact of
// text inodes it would skip every record without a word, and the files
// it read would never reach the library's shards. The next change of the
// artifact's format takes a name of its own in the same way.
const ArtifactFile = "records-inode-text.db"

// EarlierArtifactFile is the artifact of a folder library, and of one
// converted on another system, as a Studio before ArtifactFile names it.
const EarlierArtifactFile = "ext-text.db"

// EarlierBucketArtifactFile is a bucket library's artifact as a Studio
// before ArtifactFile names it.
const EarlierBucketArtifactFile = "text.db"

// FoldStats is what FoldEarlier did.
type FoldStats struct {
	// Moved: there was no artifact, and the earlier one became it.
	Moved bool
	// Taken counts the file versions whose records came from the earlier
	// artifact. Load counts those and the versions both held, which the
	// earlier Studio may have loaded into the spread tree from its own
	// records: all are marked as recorded at Since, so the write that
	// follows loads them (LoadSpreadSince). A fold that a stop cut short
	// is done again by the next write, and marks them again.
	Taken int
	Load  int
	// Dropped counts the file versions the artifact held that match no
	// file the index lists now.
	Dropped int
	Since   int64
}

// Version is one version of a file, as an index lists it.
type Version struct {
	Inode uint64
	Mtime int64
}

// FoldEarlier brings the records of an artifact an earlier Studio wrote
// (earlier) into the library's artifact, before a write. Nothing happens
// when there is no earlier artifact. With no artifact yet (the first
// write after an update), the earlier one is renamed to it, and Create
// moves its inodes to text. With both (the Studio went back to a version
// that wrote the earlier one, and came forward again), each may hold
// records the other lacks: for each file the index at tree lists now,
// the version of it that the more recent of the two recorded is kept, and
// a record that matches no listed file goes. One transaction does it,
// and what was taken is read back from the artifact. The earlier
// artifact stays until RemoveEarlier, after the write has loaded the
// records into the spread tree: a stop before that leaves it, and the
// next write folds it in again.
func FoldEarlier(artifact, earlier, prefix, tree string) (FoldStats, error) {
	st := FoldStats{Since: time.Now().Unix()}
	if _, err := os.Stat(earlier); errors.Is(err, fs.ErrNotExist) {
		return st, nil
	} else if err != nil {
		return st, err
	}
	// One that holds no file (the mark keepVectorsForEarlier leaves, which
	// an earlier Studio may have written nothing into) has nothing to
	// fold, and it is not an artifact to become this one.
	if !holdsFiles(earlier) {
		return st, nil
	}
	if _, err := os.Stat(artifact); errors.Is(err, fs.ErrNotExist) {
		// A journal left by a stop is played back by an open, before the
		// file moves without it.
		if err := settle(earlier); err != nil {
			return st, fmt.Errorf("the artifact an earlier Studio wrote, %s: %w", earlier, err)
		}
		if err := os.Rename(earlier, artifact); err != nil {
			return st, err
		}
		st.Moved = true
		return st, nil
	} else if err != nil {
		return st, err
	}
	// What the index lists decides which records go, so it is read whole
	// or not at all: a folder or db.db that cannot be read for a moment,
	// or an index not mounted, would look like files deleted.
	now := map[Version]bool{}
	if err := walkIndexStrict(tree, func(_ string, files []IndexEntry) error {
		for _, f := range files {
			now[Version{f.Inode, f.Mtime}] = true
		}
		return nil
	}); err != nil {
		return st, fmt.Errorf("the files the index lists cannot all be read, so the artifact an earlier Studio wrote (%s) is left as it is, as is this one, until the next write: %w", earlier, err)
	}
	old, err := sql.Open("sqlite", sqliteuri.File(earlier, "mode=ro&_pragma=busy_timeout(60000)"))
	if err != nil {
		return st, err
	}
	defer old.Close()
	old.SetMaxOpenConns(1)
	a, err := CreateAs(artifact, prefix)
	if err != nil {
		return st, err
	}
	defer a.Close()
	unreadable := func(err error) error {
		return fmt.Errorf("the artifact an earlier Studio wrote, %s, cannot be read, so its records cannot be kept: %w", earlier, err)
	}
	ours, err := recordedAt(a.db)
	if err != nil {
		return st, err
	}
	theirs, err := recordedAt(old)
	if err != nil {
		return st, unreadable(err)
	}
	var take, load []Key
	for k, at := range theirs {
		if !now[Version{k.Inode, k.Mtime}] {
			continue
		}
		load = append(load, k)
		if mine, ok := ours[k]; ok && mine > at {
			continue
		}
		take = append(take, k)
	}
	tx, err := a.db.Begin()
	if err != nil {
		return st, err
	}
	defer tx.Rollback()
	// The file versions no listed file matches, by their file's uuid.
	if _, err := tx.Exec("CREATE TEMP TABLE fold_now (i TEXT NOT NULL, t INTEGER NOT NULL, PRIMARY KEY (i, t)) WITHOUT ROWID; CREATE TEMP TABLE fold_uuid (u TEXT PRIMARY KEY) WITHOUT ROWID"); err != nil {
		return st, err
	}
	defer a.db.Exec("DROP TABLE IF EXISTS temp.fold_now; DROP TABLE IF EXISTS temp.fold_uuid")
	ins, err := tx.Prepare("INSERT OR IGNORE INTO fold_now VALUES (?, ?)")
	if err != nil {
		return st, err
	}
	for v := range now {
		if _, err := ins.Exec(InodeArg(v.Inode), v.Mtime); err != nil {
			ins.Close()
			return st, err
		}
	}
	ins.Close()
	gone := "(" + gufi.InodeText("inode") + ", mtime) NOT IN (SELECT i, t FROM fold_now)"
	if err := tx.QueryRow("SELECT count(*) FROM studio_extract_files WHERE " + gone).Scan(&st.Dropped); err != nil {
		return st, err
	}
	if _, err := tx.Exec("INSERT OR IGNORE INTO fold_uuid SELECT outer_file_uuid FROM ext_assets WHERE " + gone); err != nil {
		return st, err
	}
	for k := range ours {
		if !now[Version{k.Inode, k.Mtime}] {
			if _, err := tx.Exec("INSERT OR IGNORE INTO fold_uuid VALUES (?)", k.FileUUID()); err != nil {
				return st, err
			}
		}
	}
	// The versions taken from the earlier artifact go too, and come back
	// as it holds them.
	for _, k := range take {
		if _, err := tx.Exec("INSERT OR IGNORE INTO fold_uuid VALUES (?)", k.FileUUID()); err != nil {
			return st, err
		}
	}
	vecs := hasTable(tx, "studio_vectors")
	for _, t := range []string{"ext_assets", "ext_bm25"} {
		if _, err := tx.Exec("DELETE FROM " + t + " WHERE outer_file_uuid IN (SELECT u FROM fold_uuid)"); err != nil {
			return st, err
		}
	}
	if vecs {
		if _, err := tx.Exec("DELETE FROM studio_vectors WHERE outer_file_uuid IN (SELECT u FROM fold_uuid)"); err != nil {
			return st, err
		}
	}
	if _, err := tx.Exec("DELETE FROM studio_extract_files WHERE " + gone); err != nil {
		return st, err
	}
	// Copied with every inode as text, and as recorded now.
	theirVecs := hasTable(old, "studio_vectors")
	var vecCols string
	if vecs && theirVecs {
		if vecCols, err = sharedColumns(tx, old, "studio_vectors"); err != nil {
			return st, unreadable(err)
		}
	}
	want := map[string][3]int{}
	for _, k := range take {
		u := k.FileUUID()
		var n [3]int
		if n[0], err = copyRows(old, tx, "SELECT "+assetCols+" FROM ext_assets WHERE outer_file_uuid = ?", "INSERT INTO ext_assets ("+assetCols+") VALUES ("+marks(assetCols)+")", u, true); err != nil {
			return st, unreadable(err)
		}
		if n[1], err = copyRows(old, tx, "SELECT "+bm25Cols+" FROM ext_bm25 WHERE outer_file_uuid = ?", "INSERT INTO ext_bm25 ("+bm25Cols+") VALUES ("+marks(bm25Cols)+")", u, true); err != nil {
			return st, unreadable(err)
		}
		if vecCols != "" {
			if n[2], err = copyRows(old, tx, "SELECT "+vecCols+" FROM studio_vectors WHERE outer_file_uuid = ?", "INSERT OR REPLACE INTO studio_vectors ("+vecCols+") VALUES ("+marks(vecCols)+")", u, false); err != nil {
				return st, unreadable(err)
			}
		}
		want[u] = n
		var size, chunks, chars sql.NullInt64
		var state string
		var reader, msg sql.NullString
		if err := old.QueryRow("SELECT size, state, reader, chunks, chars, error FROM studio_extract_files WHERE "+gufi.InodeText("inode")+" = ? AND mtime = ? AND extra_info = ?",
			InodeArg(k.Inode), k.Mtime, k.ExtraInfo).Scan(&size, &state, &reader, &chunks, &chars, &msg); err != nil {
			return st, unreadable(err)
		}
		if _, err := tx.Exec("INSERT OR REPLACE INTO studio_extract_files ("+filesCols+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			InodeArg(k.Inode), k.Mtime, k.ExtraInfo, size, state, reader, chunks.Int64, chars.Int64, msg, st.Since); err != nil {
			return st, err
		}
	}
	for _, k := range load {
		if _, err := tx.Exec("UPDATE studio_extract_files SET at = ? WHERE inode = ? AND mtime = ? AND extra_info = ?", st.Since, InodeArg(k.Inode), k.Mtime, k.ExtraInfo); err != nil {
			return st, err
		}
	}
	if err := tx.Commit(); err != nil {
		return st, err
	}
	// Read back: every version taken is in the artifact as the earlier
	// one held it, its inode as text.
	for _, k := range take {
		u := k.FileUUID()
		var n [3]int
		var ints int
		a.db.QueryRow("SELECT count(*), count(*) FILTER (WHERE typeof(inode) <> 'text') FROM ext_assets WHERE outer_file_uuid = ?", u).Scan(&n[0], &ints)
		a.db.QueryRow("SELECT count(*) FROM ext_bm25 WHERE outer_file_uuid = ?", u).Scan(&n[1])
		if vecCols != "" {
			a.db.QueryRow("SELECT count(*) FROM studio_vectors WHERE outer_file_uuid = ?", u).Scan(&n[2])
		}
		var at int64
		a.db.QueryRow("SELECT at FROM studio_extract_files WHERE inode = ? AND mtime = ? AND extra_info = ?", InodeArg(k.Inode), k.Mtime, k.ExtraInfo).Scan(&at)
		if n != want[u] || ints != 0 || at != st.Since {
			return st, fmt.Errorf("%s: the records of inode %d taken from %s read back as %v of %v (%d not text); the earlier artifact is kept", artifact, k.Inode, earlier, n, want[u], ints)
		}
	}
	st.Taken, st.Load = len(take), len(load)
	return st, nil
}

// earlierVectorsMark is the one vector row keepVectorsForEarlier leaves:
// its asset and file are no file's.
const earlierVectorsMark = "studio-keeps-vectors"

// keepVectorsForEarlier leaves at earlier, the artifact a Studio before
// ArtifactFile writes a library converted elsewhere to (EarlierArtifactFile),
// a db holding one vector row and nothing else, where there is none. v1.235
// and before write that library's shards with vectors only where the
// index's own tables or that artifact hold some, and after a conversion
// here neither does: going back, every shard lost its vectors at the first
// write there, with no word, until this version wrote it again. The row
// matches no file, so that Studio passes it over everywhere else, and
// FoldEarlier here takes nothing from it.
func keepVectorsForEarlier(earlier string) error {
	if _, err := os.Stat(earlier); err == nil {
		return nil
	}
	db, err := sql.Open("sqlite", sqliteuri.File(earlier, "_pragma=busy_timeout(60000)"))
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.Exec(vecRowsTable+"\nINSERT OR IGNORE INTO studio_vectors ("+vecRowCols+") VALUES (?, ?, 0, 0, ?, ?, 1, zeroblob(4), NULL)",
		earlierVectorsMark, earlierVectorsMark, earlierVectorsMark, earlierVectorsMark)
	return err
}

// holdsFiles says whether an artifact records any file. One that cannot
// be read is taken to, so the fold that follows says why.
func holdsFiles(artifact string) bool {
	db, err := sql.Open("sqlite", sqliteuri.File(artifact, "mode=ro&_pragma=busy_timeout(60000)"))
	if err != nil {
		return true
	}
	defer db.Close()
	var tables int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'studio_extract_files'").Scan(&tables); err != nil {
		return true
	}
	if tables == 0 {
		return false
	}
	var any int
	if err := db.QueryRow("SELECT EXISTS (SELECT 1 FROM studio_extract_files)").Scan(&any); err != nil {
		return true
	}
	return any == 1
}

// RemoveEarlier removes the artifact an earlier Studio wrote, once a write
// has folded it in (FoldEarlier) and loaded what it took into the spread
// tree.
func RemoveEarlier(earlier string) error {
	for _, f := range []string{earlier, earlier + "-journal", earlier + "-wal", earlier + "-shm"} {
		if err := os.Remove(f); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// settle opens a db and reads it, which plays back a journal a stop left.
func settle(file string) error {
	db, err := sql.Open("sqlite", sqliteuri.File(file, "_pragma=busy_timeout(60000)"))
	if err != nil {
		return err
	}
	defer db.Close()
	var n int
	return db.QueryRow("SELECT count(*) FROM sqlite_master").Scan(&n)
}

// recordedAt is when each file version an artifact records was recorded.
func recordedAt(db *sql.DB) (map[Key]int64, error) {
	rows, err := db.Query("SELECT inode, mtime, extra_info, at FROM studio_extract_files")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[Key]int64{}
	bad := 0
	for rows.Next() {
		var ino any
		var k Key
		var at int64
		if err := rows.Scan(&ino, &k.Mtime, &k.ExtraInfo, &at); err != nil {
			return nil, err
		}
		n, ok := InodeOf(ino)
		if !ok {
			// A floating-point inode (above 2^63-1 in an INTEGER column)
			// names no file: Create removes it, and the file is read again.
			if _, real := ino.(float64); real {
				continue
			}
			bad++
			continue
		}
		k.Inode = n
		out[k] = at
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if bad > 0 {
		return nil, fmt.Errorf("%d of its records have an inode that is neither a number nor its decimal text", bad)
	}
	return out, nil
}

// copyRows copies the rows a query of src selects for one value into
// tx, the first column (an inode, when inode is set) as text; the count
// copied.
func copyRows(src *sql.DB, tx *sql.Tx, query, insert string, arg any, inode bool) (int, error) {
	rows, err := src.Query(query, arg)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return 0, err
	}
	n := 0
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return n, err
		}
		if inode {
			ino, ok := InodeOf(vals[0])
			if !ok {
				return n, fmt.Errorf("a record of %v has an inode that is no number: %v", arg, vals[0])
			}
			vals[0] = InodeArg(ino)
		}
		if _, err := tx.Exec(insert, vals...); err != nil {
			return n, err
		}
		n++
	}
	return n, rows.Err()
}

// sharedColumns are the columns a table has in both dbs, in tx's order.
func sharedColumns(tx *sql.Tx, src *sql.DB, table string) (string, error) {
	cols := func(q interface {
		Query(string, ...any) (*sql.Rows, error)
	}) ([]string, error) {
		rows, err := q.Query("SELECT name FROM pragma_table_info('" + table + "') ORDER BY cid")
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			rows.Scan(&s)
			out = append(out, s)
		}
		return out, rows.Err()
	}
	ours, err := cols(tx)
	if err != nil {
		return "", err
	}
	theirs, err := cols(src)
	if err != nil {
		return "", err
	}
	have := map[string]bool{}
	for _, c := range theirs {
		have[c] = true
	}
	var both []string
	for _, c := range ours {
		if have[c] {
			both = append(both, c)
		}
	}
	return strings.Join(both, ", "), nil
}

// marks is a VALUES list's placeholders for a column list.
func marks(cols string) string {
	return strings.TrimSuffix(strings.Repeat("?, ", strings.Count(cols, ",")+1), ", ")
}

// hasTable says whether a db has a table.
func hasTable(q interface {
	QueryRow(string, ...any) *sql.Row
}, name string) bool {
	var n int
	q.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = ?", name).Scan(&n)
	return n > 0
}

// Recorded is when each file version an artifact records was recorded,
// read without writing to it: an earlier artifact is left as an earlier
// Studio reads it. None when there is no artifact.
func Recorded(artifact string) (map[Key]int64, error) {
	if _, err := os.Stat(artifact); errors.Is(err, fs.ErrNotExist) {
		return map[Key]int64{}, nil
	}
	db, err := sql.Open("sqlite", sqliteuri.File(artifact, "mode=ro&_pragma=busy_timeout(60000)"))
	if err != nil {
		return nil, err
	}
	defer db.Close()
	return recordedAt(db)
}

// walkIndexStrict is walkIndex for a walk that decides which records go.
// walkIndex passes by what it cannot read; this stops, with what it could
// not read: an index with no db.db at its top (gone, or not mounted), a
// folder it cannot enter, a db.db it cannot read (one that is not there is
// a folder with no files), and an entry whose inode it cannot read.
func walkIndexStrict(root string, fn func(dir string, files []IndexEntry) error) error {
	if _, err := os.Stat(filepath.Join(root, "db.db")); err != nil {
		return fmt.Errorf("the index %s has no db.db at its top (gone, or not mounted): %w", root, err)
	}
	return filepath.WalkDir(root, func(dir string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("%s cannot be read: %w", dir, err)
		}
		if !d.IsDir() {
			return nil
		}
		dbFile := filepath.Join(dir, "db.db")
		if _, err := os.Stat(dbFile); errors.Is(err, fs.ErrNotExist) {
			return nil
		} else if err != nil {
			return fmt.Errorf("%s cannot be read: %w", dbFile, err)
		}
		files, _, _, bad, err := readEntriesCounted(dbFile)
		if err != nil {
			return fmt.Errorf("%s cannot be read: %w", dbFile, err)
		}
		if bad > 0 {
			return fmt.Errorf("%s: %d of its entries have an inode that cannot be read", dbFile, bad)
		}
		rel, _ := filepath.Rel(root, dir)
		if rel == "." {
			rel = ""
		}
		return fn(filepath.ToSlash(rel), files)
	})
}
