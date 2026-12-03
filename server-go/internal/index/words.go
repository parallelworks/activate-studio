package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	_ "modernc.org/sqlite"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pytext"
	"github.com/parallelworks/activate-studio/server-go/internal/ownfile"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// The text phase's writing step: enrich.py's write_dir. Every directory
// db.db of an index tree gets a words fts5 table (empty or not, so a
// MATCH never meets a missing table), holding one row per file with text:
// its inode as text, its name, and its text, read from the file itself
// for the text formats and from the extract cache for the rest (which the
// documents phase filled). The rows, and the table's definition, are
// those enrich.py writes.

// excludeDirs are enrich.py's EXCLUDE_DIRS: no words are read from a
// folder with one of these names in its path.
var excludeDirs = map[string]bool{
	".git": true, "node_modules": true, ".venv": true, "venv": true, "__pycache__": true, "dist": true, "build": true,
	".cache": true, ".pytest_cache": true, "screenshots": true, ".ipynb_checkpoints": true,
}

// WordsOptions are enrich.py's arguments that bear on the words.
type WordsOptions struct {
	KBRoot, Index, Cache string
	Subdir               string
	NoRecurse            bool
	Jobs                 int
	// NoDocuments: PDFs and Office documents index by name only.
	NoDocuments bool
	// Soffice set: the formats LibreOffice reads are read from the cache.
	Soffice bool
	// VisionModel set: an empty image entry is a failed caption, not text.
	VisionModel bool
	// ImagesUseful: OCR or captions can read an image (enrich.py's
	// images_useful); without, an image with no current entry is passed by.
	ImagesUseful bool
	// Extractors are contributed extractors' suffixes, read from the cache.
	Extractors []string
	// Previous is the live index a sync's tree at Index replaces: each
	// folder's rows whose file and text are unchanged are kept from there.
	Previous string
	// Progress gets the directories written of those found.
	Progress func(done, total int)
	// Warn gets a line for a folder or file that cannot be read.
	Warn func(string)
}

// WordsResult is what the step wrote.
type WordsResult struct {
	Dirs  int
	Files int
	// NameOnly counts the files left to their names because their own
	// permissions are narrower than their folder's (posixaccess).
	NameOnly int
	// Documents counts, per suffix of a document format, the files seen
	// and those with no text (enrich.py's --report).
	Documents map[string]*DocCount
	// Kept counts the files whose rows were kept from Previous.
	Kept int
}

// DocCount is one document type's count.
type DocCount struct {
	Files  int `json:"files"`
	NoText int `json:"noText"`
}

// pySuffix is os.path.splitext(name)[1].lower(): leading dots belong to
// the name, so ".bashrc" has no suffix.
func pySuffix(name string) string {
	i := strings.LastIndexByte(name, '.')
	if i <= 0 {
		return ""
	}
	if strings.TrimLeft(name[:i], ".") == "" {
		return ""
	}
	return strings.ToLower(name[i:])
}

type wordFile struct {
	name, suffix string
	ino          uint64
	text         bool // read from the file itself
}

type wordDir struct {
	db       string
	rel      string
	files    []wordFile
	nameOnly int
}

// WriteWords writes the words tables under opts.Index.
func WriteWords(ctx context.Context, o WordsOptions) (WordsResult, error) {
	warn := o.Warn
	if warn == nil {
		warn = func(string) {}
	}
	cacheable := map[string]bool{}
	for s := range extract.ImageSuffixes {
		cacheable[s] = true
	}
	if !o.NoDocuments {
		for s := range extract.DownmarkSuffixes {
			cacheable[s] = true
		}
		for s := range extract.NativeSuffixes {
			cacheable[s] = true
		}
		if o.Soffice {
			for s := range extract.LegacySuffixes {
				cacheable[s] = true
			}
		}
	}
	for _, s := range o.Extractors {
		cacheable[s] = true
	}
	walkRoot := o.Index
	if o.Subdir != "" {
		walkRoot = filepath.Join(o.Index, o.Subdir)
	}
	fileLevel := posixaccess.FileLevel()
	var dirs []wordDir
	err := filepath.WalkDir(walkRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() && p != walkRoot {
				return fs.SkipDir
			}
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		if o.NoRecurse && p != walkRoot {
			return fs.SkipDir
		}
		dbfile := filepath.Join(p, "db.db")
		if _, err := os.Stat(dbfile); err != nil {
			return nil
		}
		rel, _ := filepath.Rel(o.Index, p)
		if rel == "." {
			rel = ""
		}
		wd := wordDir{db: dbfile, rel: rel}
		src := filepath.Join(o.KBRoot, rel)
		if st, err := os.Stat(src); err == nil && st.IsDir() && !excludedRel(rel) {
			wd.files, wd.nameOnly = listWordFiles(src, st, rel, cacheable, o, fileLevel, warn)
		}
		dirs = append(dirs, wd)
		return nil
	})
	if err != nil {
		return WordsResult{}, err
	}
	res := WordsResult{Dirs: len(dirs), Documents: map[string]*DocCount{}}
	for _, wd := range dirs {
		res.NameOnly += wd.nameOnly
	}
	var mu sync.Mutex
	done := 0
	if o.Progress != nil {
		o.Progress(0, len(dirs))
	}
	jobs := max(1, min(o.Jobs, 8))
	sem := make(chan struct{}, jobs)
	var wg sync.WaitGroup
	var firstErr error
	for _, wd := range dirs {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			n, kept, seen, err := writeDir(wd, o)
			mu.Lock()
			defer mu.Unlock()
			if err != nil && firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", wd.db, err)
			}
			res.Files += n
			res.Kept += kept
			for s, c := range seen {
				x := res.Documents[s]
				if x == nil {
					x = &DocCount{}
					res.Documents[s] = x
				}
				x.Files += c.Files
				x.NoText += c.NoText
			}
			done++
			if o.Progress != nil {
				o.Progress(done, len(dirs))
			}
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return res, err
	}
	return res, firstErr
}

func excludedRel(rel string) bool {
	if rel == "" {
		return false
	}
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if excludeDirs[part] {
			return true
		}
	}
	return false
}

// listWordFiles are the files of a source folder whose text is indexed,
// sorted by name, with their inodes (enrich.py's plan). With fileLevel, a
// file that not everyone who can enter the folder may read is left out
// and counted: its folder's db.db is readable by all of them.
func listWordFiles(src string, srcSt os.FileInfo, rel string, cacheable map[string]bool, o WordsOptions, fileLevel bool, warn func(string)) ([]wordFile, int) {
	entries, err := os.ReadDir(src)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			warn(fmt.Sprintf("  cannot list %s: %s", src, pyErr(err)))
		}
		return nil, 0
	}
	nameOnly := 0
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var out []wordFile
	for _, e := range entries {
		// DirEntry.is_file() follows a symbolic link, and so does stat().
		abs := filepath.Join(src, e.Name())
		if ownfile.At(abs) {
			continue
		}
		st, err := os.Stat(abs)
		if err != nil {
			if errors.Is(err, fs.ErrPermission) {
				warn(fmt.Sprintf("  cannot read %s: %s", abs, pyErr(err)))
			}
			continue
		}
		if !st.Mode().IsRegular() {
			continue
		}
		suffix := pySuffix(e.Name())
		isText := extract.TextSuffixes[suffix]
		if !isText && !cacheable[suffix] {
			continue
		}
		if !isText && extract.ImageSuffixes[suffix] && !o.ImagesUseful {
			// Passed by unless its entry is current: nothing here reads it.
			cst, err := os.Stat(extract.CacheFile(o.Cache, filepath.ToSlash(filepath.Join(rel, e.Name()))))
			if err != nil || cst.ModTime().Before(st.ModTime()) {
				continue
			}
		}
		if fileLevel && !posixaccess.Shared(srcSt, st) {
			nameOnly++
			continue
		}
		out = append(out, wordFile{name: e.Name(), suffix: suffix, ino: inodeOf(st), text: isText})
	}
	return out, nameOnly
}

// pyErr is the message Python's PermissionError prints.
func pyErr(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return fmt.Sprintf("[Errno 13] Permission denied: '%s'", pe.Path)
	}
	return err.Error()
}

type wordRow struct{ ino, name, text string }

// wordsTable is the words fts5 table's definition.
const wordsTable = "CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf)"

func writeDir(wd wordDir, o WordsOptions) (n, kept int, seen map[string]*DocCount, err error) {
	var rows []wordRow
	seen = map[string]*DocCount{}
	for _, f := range wd.files {
		var text string
		ok := false
		if f.text {
			if b, err := readHead(filepath.Join(o.KBRoot, wd.rel, f.name)); err == nil {
				text, ok = pytext.ReadText(b, extract.MaxText), true
			}
		} else {
			cf := extract.CacheFile(o.Cache, filepath.ToSlash(filepath.Join(wd.rel, f.name)))
			if b, err := os.ReadFile(cf); err == nil {
				text, ok = pytext.ReadText(b, extract.MaxText), true
				if extract.ImageSuffixes[f.suffix] && pytext.Strip(text) == "" && o.VisionModel {
					ok = false
				} else {
					text = extract.IndexText(text)
				}
			}
		}
		document := !extract.TextSuffixes[f.suffix] && !extract.ImageSuffixes[f.suffix]
		if document {
			c := seen[f.suffix]
			if c == nil {
				c = &DocCount{}
				seen[f.suffix] = c
			}
			c.Files++
		}
		if !ok || pytext.Strip(text) == "" {
			if document {
				seen[f.suffix].NoText++
			}
			continue
		}
		rows = append(rows, wordRow{fmt.Sprint(f.ino), f.name, text})
	}
	if len(rows) > 0 && o.Previous != "" {
		if k, ok := keepWords(wd.db, filepath.Join(o.Previous, wd.rel, "db.db"), rows); ok {
			return len(rows), k, seen, nil
		}
	}
	db, err := sql.Open("sqlite", sqliteuri.File(wd.db, "_pragma=busy_timeout(60000)"))
	if err != nil {
		return 0, 0, seen, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	// The index is rebuilt from the files at will: no waiting for the disk.
	if _, err := db.Exec("PRAGMA synchronous=OFF"); err != nil {
		return 0, 0, seen, err
	}
	tx, err := db.Begin()
	if err != nil {
		return 0, 0, seen, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DROP TABLE IF EXISTS words"); err != nil {
		return 0, 0, seen, err
	}
	if len(rows) == 0 {
		if _, err := tx.Exec(WordsStub); err != nil {
			return 0, 0, seen, err
		}
		return 0, 0, seen, tx.Commit()
	}
	if _, err := tx.Exec(wordsTable); err != nil {
		return 0, 0, seen, err
	}
	st, err := tx.Prepare("INSERT INTO words (tinode, fname, wordf) VALUES (?, ?, ?)")
	if err != nil {
		return 0, 0, seen, err
	}
	for _, r := range rows {
		if _, err := st.Exec(r.ino, r.name, r.text); err != nil {
			st.Close()
			return 0, 0, seen, err
		}
	}
	st.Close()
	return len(rows), 0, seen, tx.Commit()
}

// wordsShadows are the tables that hold all of an fts5 table.
var wordsShadows = []string{"words_config", "words_content", "words_data", "words_docsize", "words_idx"}

// keepWords writes a folder's words table from the previous index's db.db
// at prev, when its table has the same definition, shadow tables and
// settings: it copies those tables, then deletes and inserts only the rows
// whose inode, name or text differ, when that keeps more text than it
// deletes. The table ends with the same rows and statistics as a fresh
// write, so every MATCH, bm25 and snippet answers the same; only rowids
// differ, and no search orders by them. ok false: nothing was written.
func keepWords(db, prev string, rows []wordRow) (kept int, ok bool) {
	if st, err := os.Stat(prev); err != nil || !st.Mode().IsRegular() {
		return 0, false
	}
	// The table is made on a connection of its own: fts5 reads its shadow
	// tables when a connection first uses it, so the copy below goes
	// through one that never has.
	if err := createWords(db); err != nil {
		return 0, false
	}
	h, err := sql.Open("sqlite", sqliteuri.File(db, "_pragma=busy_timeout(60000)"))
	if err != nil {
		return 0, false
	}
	defer h.Close()
	ctx := context.Background()
	c, err := h.Conn(ctx)
	if err != nil {
		return 0, false
	}
	defer c.Close()
	// secure_delete: a removed file's text leaves the pages it was on.
	for _, q := range []string{"PRAGMA synchronous=OFF", "PRAGMA secure_delete=ON"} {
		if _, err := c.ExecContext(ctx, q); err != nil {
			return 0, false
		}
	}
	if _, err := c.ExecContext(ctx, "ATTACH ? AS prev", sqliteuri.File(prev, "mode=ro")); err != nil {
		return 0, false
	}
	tx, err := c.BeginTx(ctx, nil)
	if err != nil {
		return 0, false
	}
	defer tx.Rollback()
	same := func(q string) bool {
		a, errA := queryText(tx, fmt.Sprintf(q, "main"))
		b, errB := queryText(tx, fmt.Sprintf(q, "prev"))
		return errA == nil && errB == nil && a == b
	}
	names := "'words', '" + strings.Join(wordsShadows, "', '") + "'"
	if !same("SELECT name, sql FROM %s.sqlite_master WHERE name IN ("+names+") ORDER BY name") ||
		!same("SELECT k, v FROM %s.words_config ORDER BY k") {
		return 0, false
	}
	at := make(map[string]int, len(rows))
	for i, r := range rows {
		at[r.name] = i
	}
	keep := make([]bool, len(rows))
	var stale []int64
	keptChars, staleChars := 0, 0
	q, err := tx.Query("SELECT id, c0, c1, c2 FROM prev.words_content")
	if err != nil {
		return 0, false
	}
	for q.Next() {
		var id int64
		var ino, name, text sql.NullString
		if err := q.Scan(&id, &ino, &name, &text); err != nil {
			q.Close()
			return 0, false
		}
		if i, found := at[name.String]; found && name.Valid && ino.Valid && text.Valid && !keep[i] &&
			rows[i].ino == ino.String && rows[i].text == text.String {
			keep[i] = true
			keptChars += len(text.String)
			continue
		}
		stale = append(stale, id)
		staleChars += len(text.String)
	}
	if q.Close(); q.Err() != nil || keptChars <= staleChars {
		return 0, false
	}
	for _, t := range wordsShadows {
		if _, err := tx.Exec("DELETE FROM main." + t); err != nil {
			return 0, false
		}
		if _, err := tx.Exec("INSERT INTO main." + t + " SELECT * FROM prev." + t); err != nil {
			return 0, false
		}
	}
	del, err := tx.Prepare("DELETE FROM main.words WHERE rowid = ?")
	if err != nil {
		return 0, false
	}
	defer del.Close()
	for _, id := range stale {
		if _, err := del.Exec(id); err != nil {
			return 0, false
		}
	}
	ins, err := tx.Prepare("INSERT INTO main.words (tinode, fname, wordf) VALUES (?, ?, ?)")
	if err != nil {
		return 0, false
	}
	defer ins.Close()
	for i, r := range rows {
		if keep[i] {
			kept++
			continue
		}
		if _, err := ins.Exec(r.ino, r.name, r.text); err != nil {
			return 0, false
		}
	}
	// A delete leaves its terms' delete markers in a new segment until a
	// merge reaches the oldest one, so syncs would grow the table. Once the
	// segments beside the largest pass a twentieth of it, optimize makes
	// it one segment, no bigger than a fresh write; rewriting the folder's
	// whole index every sync would cost a large folder more than the rest
	// of its sync.
	if len(stale) > 0 || kept < len(rows) {
		// fts5 holds this sync's writes in memory until commit; flushed,
		// they are segments segmentPages sees.
		if _, err := tx.Exec("INSERT INTO main.words(words) VALUES ('flush')"); err != nil {
			return 0, false
		}
		big, rest, err := segmentPages(tx)
		if err != nil {
			return 0, false
		}
		// A row deleted or replaced keeps its terms in the segments until a
		// merge reaches them: a file removed (or text edited out) must leave
		// db.db at this sync, as a whole write does.
		if len(stale) > 0 || rest*20 > big {
			if _, err := tx.Exec("INSERT INTO main.words(words) VALUES ('optimize')"); err != nil {
				return 0, false
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, false
	}
	return kept, true
}

// fts5 keeps a segment's leaf pages at rowids segid<<37 + page number
// (page numbers below 1<<31; the doclist indexes sit above them).
const segmentShift = 37

// segmentPages is the words index's largest segment and the rest of its
// segments, in leaf pages, found by seeking from one segment to the next.
func segmentPages(tx *sql.Tx) (big, rest int64, err error) {
	next := int64(1) << segmentShift
	for {
		var id int64
		err := tx.QueryRow("SELECT id FROM main.words_data WHERE id >= ? ORDER BY id LIMIT 1", next).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return big, rest, nil
		}
		if err != nil {
			return 0, 0, err
		}
		first := id >> segmentShift << segmentShift
		var last int64
		if err := tx.QueryRow("SELECT max(id) FROM main.words_data WHERE id >= ? AND id < ?", first, first+1<<31).Scan(&last); err != nil {
			return 0, 0, err
		}
		pages := last - first
		if pages > big {
			big, pages = pages, big
		}
		rest += pages
		next = first + 1<<segmentShift
	}
}

// createWords makes db's words table, empty.
func createWords(db string) error {
	h, err := sql.Open("sqlite", sqliteuri.File(db, "_pragma=busy_timeout(60000)"))
	if err != nil {
		return err
	}
	defer h.Close()
	h.SetMaxOpenConns(1)
	if _, err := h.Exec("PRAGMA synchronous=OFF"); err != nil {
		return err
	}
	tx, err := h.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DROP TABLE IF EXISTS words"); err != nil {
		return err
	}
	if _, err := tx.Exec(wordsTable); err != nil {
		return err
	}
	return tx.Commit()
}

// queryText is a query's rows as one string, to compare.
func queryText(tx *sql.Tx, q string) (string, error) {
	rs, err := tx.Query(q)
	if err != nil {
		return "", err
	}
	defer rs.Close()
	cols, err := rs.Columns()
	if err != nil {
		return "", err
	}
	var b strings.Builder
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rs.Next() {
		if err := rs.Scan(ptrs...); err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "%#v\n", vals)
	}
	return b.String(), rs.Err()
}

// WordsStub is the words of a folder with no text: an empty plain table
// with the fts5 table's columns, its hidden ones too, one page where an
// empty fts5 table takes six. Every statement that names words (bm25,
// snippet, MATCH, a builder's text condition beside a name one) prepares
// there, as fts5 overloads its functions on every connection, and finds
// nothing. A table rather than a view, so a Studio from before it (DROP
// TABLE IF EXISTS words) still re-indexes the folder.
const WordsStub = "CREATE TABLE words (tinode, fname, wordf, words, rank)"

// readHead reads a text file, enough of it for MaxText characters: four
// bytes each at most, and twice that for "\r\n" pairs newline
// translation joins.
func readHead(file string) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, int64(extract.MaxText)*8))
}
