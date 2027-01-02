package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"

	"github.com/parallelworks/activate-studio/server-go/internal/dataless"
	"github.com/parallelworks/activate-studio/server-go/internal/embed"
	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pytext"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/ownfile"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
	"github.com/parallelworks/activate-studio/server-go/internal/skipfile"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// The text phase's writing step: enrich.py's write_dir. Every directory
// db.db of an index tree gets a words fts5 table (empty or not, so a
// MATCH never meets a missing table), holding one row per file with text:
// its inode as text, its name, and its text, read from the file itself
// for the text formats and from the extract cache for the rest (which the
// documents phase filled). The rows, and the table's definition, are
// those enrich.py writes.

// excludeDirs are enrich.py's EXCLUDE_DIRS and the Studio's own folder: with
// no WordsOptions.Skip, no words are read from a folder with one of these
// names in its path.
var excludeDirs = map[string]bool{
	".git": true, "node_modules": true, ".venv": true, "venv": true, "__pycache__": true, "dist": true, "build": true,
	".cache": true, ".pytest_cache": true, "screenshots": true, ".ipynb_checkpoints": true, ".activate-studio": true,
}

// WordsOptions are enrich.py's arguments that bear on the words.
type WordsOptions struct {
	KBRoot, Index, Cache string
	Subdir               string
	NoRecurse            bool
	Jobs                 int
	// Root is the library's folder, which KBRoot is or is in; empty is
	// KBRoot. A symbolic link's text is read only where its target is in
	// it, or where links may lead to its folder (extract.LinkRead).
	Root string
	// NoDocuments: PDFs and Office documents index by name only.
	NoDocuments bool
	// Soffice set: the formats LibreOffice reads are read from the cache.
	Soffice bool
	// Download reads text files that are online only (package dataless),
	// which downloads them; off, they index by name.
	Download bool
	// VisionModel set: an empty image entry is a failed caption, not text.
	VisionModel bool
	// ImagesUseful: OCR or captions can read an image (enrich.py's
	// images_useful); without, an image with no current entry is passed by.
	ImagesUseful bool
	// Extractors are contributed extractors' suffixes, read from the cache.
	Extractors []string
	// Skip: no words are read from a folder with one of these names in its
	// path; the index's skip file. Nil is excludeDirs.
	Skip map[string]bool
	// SkipTypes: no words are read from a file of one of these types
	// (skipfile.CleanTypes); it keeps its name in the index alone.
	SkipTypes []string
	// Previous is the live index a sync's tree at Index replaces: each
	// folder's rows whose file and text are unchanged are kept from there.
	Previous string
	// KeepVectors: the meaning phase runs after, with --previous-vectors,
	// so a folder whose words are kept also keeps its gchunks, gvec and
	// gvecmodel, for that phase to update in place, less the hashes of the
	// passages of the files whose rows it writes anew (embed.ForgetPassages).
	KeepVectors bool
	// ahead holds clones of Previous started before the text phase
	// (startClonesAhead); those it takes no folder's rows from are removed.
	ahead *clonesAhead
	// realRoot is Root with its links resolved (extract.RealRoot).
	realRoot string
	// Mirror, when set, gives the index its source's permissions: the text
	// of a file that not everyone who can open its folder can read stays
	// out, access control lists included.
	Mirror *posixaccess.Mirror
	// Progress gets the directories written of those found.
	Progress func(done, total int)
	// Warn gets a line for a folder or file that cannot be read.
	Warn func(string)
	// Unread gets each text file that could not be read, its path below
	// KBRoot (slash separated) and why (extract.ReasonFor). It is called
	// from several goroutines.
	Unread func(extract.Unread)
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
	// Missing counts the documents in scope the extract cache holds text
	// for (the documents pass read them) that got no row here; Absent
	// names the first extract.UnreadMax of them, with why (notIndexed).
	Missing int
	Absent  []extract.Unread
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
	// st is the file as it was listed, and dir its folder; dirAccess is
	// who can open the folder, read where the index takes its source's
	// permissions (WordsOptions.Mirror).
	st, dir   os.FileInfo
	dirAccess posixaccess.Access
}

// root is the library's folder.
func (o WordsOptions) root() string {
	if o.Root != "" {
		return o.Root
	}
	return o.KBRoot
}

type wordDir struct {
	db       string
	rel      string
	files    []wordFile
	nameOnly int
	// listed: its source folder was listed.
	listed bool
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
	skip := o.Skip
	if skip == nil {
		skip = excludeDirs
	}
	if o.Root == "" {
		o.Root = o.KBRoot
	}
	o.realRoot = extract.RealRoot(o.Root)
	var dirs []wordDir
	var listed atomic.Int64
	stopListed := make(chan struct{})
	if o.Progress != nil {
		go func() {
			t := time.NewTicker(500 * time.Millisecond)
			defer t.Stop()
			for {
				select {
				case <-stopListed:
					return
				case <-t.C:
					o.Progress(int(listed.Load()), 0)
				}
			}
		}()
	}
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
		listed.Add(1)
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
		if st, err := reach.Stat(o.root(), src); err != nil {
			warn(fmt.Sprintf("  cannot list %s: %s", src, pyErr(err)))
		} else if st.IsDir() && !excludedRel(rel, skip) {
			wd.files, wd.nameOnly, wd.listed = listWordFiles(src, st, rel, cacheable, o, warn)
		}
		dirs = append(dirs, wd)
		return nil
	})
	close(stopListed)
	if err != nil {
		return WordsResult{}, err
	}
	res := WordsResult{Dirs: len(dirs), Documents: map[string]*DocCount{}}
	for _, wd := range dirs {
		res.NameOnly += wd.nameOnly
	}
	var mu sync.Mutex
	done := 0
	texted := map[string]bool{}
	if o.Progress != nil {
		o.Progress(0, len(dirs))
	}
	defer o.ahead.discard()
	sem := make(chan struct{}, wordsJobs(o.Jobs))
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
			n, kept, seen, names, err := writeDir(wd, o, sem)
			mu.Lock()
			defer mu.Unlock()
			for _, name := range names {
				texted[filepath.ToSlash(filepath.Join(wd.rel, name))] = true
			}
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
	if firstErr == nil {
		res.Missing, res.Absent = notIndexed(o, dirs, texted, cacheable, skip, fileLevel)
	}
	return res, firstErr
}

// notIndexed are the documents in scope that the extract cache holds text
// for, so the documents pass read them, but that got no row: a folder
// left out of the index, one that could not be listed, or an entry that
// could not be read back. Each comes with why, so a pass that read a
// document and indexed none of its text says so. Files left out on
// purpose are not counted: those in a skipped folder, gone since, kept
// online only, or (fileLevel) with narrower permissions than their folder.
func notIndexed(o WordsOptions, dirs []wordDir, texted, cacheable, skip map[string]bool, fileLevel bool) (int, []extract.Unread) {
	if o.Cache == "" {
		return 0, nil
	}
	byRel := make(map[string]*wordDir, len(dirs))
	for i := range dirs {
		byRel[filepath.ToSlash(dirs[i].rel)] = &dirs[i]
	}
	root := o.Cache
	if o.Subdir != "" {
		root = filepath.Join(o.Cache, o.Subdir)
	}
	online := !o.Download && dataless.Possible()
	n := 0
	var out []extract.Unread
	// A name too long for its entry was cut short with a hash
	// (kb.ExtractName): its file is found by listing its folder once.
	longNames := map[string]map[string]string{}
	sourceName := func(dir, entry string) (string, bool) {
		// A cut entry's name less ".txt" is a short name of its own, so the
		// folder's long names are looked at first.
		names, seen := longNames[dir]
		if !seen {
			names = map[string]string{}
			if es, err := os.ReadDir(filepath.Join(o.KBRoot, filepath.FromSlash(dir))); err == nil {
				for _, e := range es {
					if n := kb.ExtractName(e.Name()); n != e.Name()+".txt" {
						names[n] = e.Name()
					}
				}
			}
			longNames[dir] = names
		}
		if name, ok := names[entry]; ok {
			return name, true
		}
		return strings.CutSuffix(entry, ".txt")
	}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if o.NoRecurse && p != root {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".txt") {
			return nil
		}
		r, err := filepath.Rel(o.Cache, filepath.Dir(p))
		if err != nil {
			return nil
		}
		dir := filepath.ToSlash(r)
		if dir == "." {
			dir = ""
		}
		name, ok := sourceName(dir, d.Name())
		if !ok {
			return nil
		}
		suffix := pySuffix(name)
		if !cacheable[suffix] || extract.ImageSuffixes[suffix] || extract.TextSuffixes[suffix] || skipfile.TypeOf(name, o.SkipTypes) {
			return nil
		}
		rel := path.Join(dir, name)
		if texted[rel] {
			return nil
		}
		if excludedRel(dir, skip) {
			return nil
		}
		abs := filepath.Join(o.KBRoot, filepath.FromSlash(rel))
		st, err := reach.Stat(o.root(), abs)
		if err != nil || !st.Mode().IsRegular() || ownfile.At(abs) || online && dataless.Is(abs, st) {
			return nil
		}
		var why string
		switch wd := byRel[dir]; {
		case wd == nil:
			why = "its folder is not in the index"
		case !wd.listed:
			why = "its folder could not be listed"
		case slices.ContainsFunc(wd.files, func(f wordFile) bool { return f.name == path.Base(rel) }):
			why = "its text could not be read back"
		case fileLevel:
			return nil
		default:
			why = "its folder's listing did not name it"
		}
		n++
		if len(out) < extract.UnreadMax {
			out = append(out, extract.Unread{Path: rel, Reason: why})
		}
		return nil
	})
	return n, out
}

func excludedRel(rel string, skip map[string]bool) bool {
	if rel == "" {
		return false
	}
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if skip[part] {
			return true
		}
	}
	return false
}

// listWordFiles are the files of a source folder whose text is indexed,
// sorted by name, with their inodes (enrich.py's plan). With file level builds, a
// file that not everyone who can enter the folder may read is left out
// and counted: its folder's db.db is readable by all of them.
func listWordFiles(src string, srcSt os.FileInfo, rel string, cacheable map[string]bool, o WordsOptions, warn func(string)) ([]wordFile, int, bool) {
	folder, err := reach.OpenDir(o.root(), src)
	var entries []reach.Entry
	if err == nil {
		defer folder.Close()
		entries, err = folder.Entries()
	}
	if err != nil {
		warn(fmt.Sprintf("  cannot list %s: %s", src, pyErr(err)))
		return nil, 0, false
	}
	nameOnly := 0
	// Who can open the folder held, and each file in it, opened by its name
	// in that folder; the file read is asked again (mayRead).
	var dirAccess posixaccess.Access
	covers := func(string, os.FileInfo) bool { return true }
	if o.Mirror != nil {
		var err error
		if dirAccess, err = posixaccess.OfFile(folder.File.File); err == nil {
			o.Mirror.Judged(src, dirAccess)
		}
		covers = func(name string, st os.FileInfo) bool {
			// A link is not opened, so what it leads to, maybe below folders
			// its reader cannot pass, is not read.
			file, _, fst, ferr := posixaccess.Opened(folder.At(name))
			return err == nil && ferr == nil && fst.Mode().IsRegular() && os.SameFile(fst, st) &&
				o.Mirror.CoversFile(dirAccess, file)
		}
	}
	// Online only files are left unread: reading one downloads it.
	online := !o.Download && dataless.Possible()
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	var out []wordFile
	for _, e := range entries {
		abs := filepath.Join(src, e.Name())
		// DirEntry.is_file() follows a symbolic link, and so does stat().
		if ownfile.At(abs) {
			continue
		}
		var st os.FileInfo
		if e.Type().IsRegular() {
			st, err = e.Info()
		} else {
			st, err = folder.StatIn(e.Name())
		}
		if err != nil {
			if errors.Is(err, fs.ErrPermission) {
				warn(fmt.Sprintf("  cannot read %s: %s", abs, pyErr(err)))
			}
			continue
		}
		if !st.Mode().IsRegular() || skipfile.TypeOf(e.Name(), o.SkipTypes) {
			continue
		}
		suffix := pySuffix(e.Name())
		isText := extract.TextSuffixes[suffix]
		if !isText && !cacheable[suffix] {
			continue
		}
		inoStat := st
		if e.Type()&fs.ModeSymlink != 0 {
			// GUFI lists a link under its own inode, which its row must
			// carry for a search to join them.
			lst, err := os.Lstat(abs)
			if err != nil || !extract.LinkRead(abs, o.realRoot) {
				continue
			}
			inoStat = lst
		}
		if !isText && extract.ImageSuffixes[suffix] && !o.ImagesUseful {
			// Passed by unless its entry is current: nothing here reads it.
			// An entry written before stamps has no stamp to be current by,
			// and no pass here will write one while images are off, so it is
			// kept while it is not older than the image, as before. A
			// stamped entry the image has outgrown still goes.
			entry := extract.CacheFile(o.Cache, filepath.ToSlash(filepath.Join(rel, e.Name())))
			if ok, _ := extract.Current(entry, abs, st); !ok && !extract.UnstampedFresh(entry, st) {
				continue
			}
		}
		if online && dataless.Is(abs, st) {
			continue
		}
		if !textAllowed(srcSt, st) || !covers(e.Name(), st) {
			nameOnly++
			continue
		}
		out = append(out, wordFile{name: e.Name(), suffix: suffix, ino: inodeOf(abs, inoStat), text: isText, st: st, dir: srcSt, dirAccess: dirAccess})
	}
	return out, nameOnly, true
}

// pyErr is the message Python's PermissionError prints.
func pyErr(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) && errors.Is(err, fs.ErrPermission) {
		return fmt.Sprintf("[Errno 13] Permission denied: '%s'", pe.Path)
	}
	return err.Error()
}

type wordRow struct{ ino, name, text string }

// wordsTable is the words fts5 table's definition.
const wordsTable = "CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf)"

func writeDir(wd wordDir, o WordsOptions, sem chan struct{}) (n, kept int, seen map[string]*DocCount, texted []string, err error) {
	var clone *previousClone
	if o.Previous != "" && len(wd.files) > 0 {
		clone = o.ahead.take(wd.db)
		if clone == nil {
			clone = startClone(wd.db, filepath.Join(o.Previous, wd.rel, "db.db"))
		}
		defer clone.discard()
	}
	texts := make([]string, len(wd.files))
	read := make([]bool, len(wd.files))
	records := make([]pagesread.Record, len(wd.files))
	spare(len(wd.files), sem, func(i int) {
		texts[i], records[i], read[i] = readWordTextPages(wd.files[i], wd.rel, o)
	})
	var rows []wordRow
	var pageRows []pagesRow
	seen = map[string]*DocCount{}
	for i, f := range wd.files {
		text, ok := texts[i], read[i]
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
		if document {
			texted = append(texted, f.name)
		}
		if records[i].Partial() {
			pageRows = append(pageRows, pagesRow{fmt.Sprint(f.ino), f.name, records[i]})
		}
	}
	if len(rows) > 0 && clone != nil {
		if k, ok := keepWords(wd.db, clone, rows, o.KeepVectors, o.Mirror != nil); ok {
			if len(pageRows) > 0 {
				if err := writePagesTable(wd.db, pageRows); err != nil {
					return 0, 0, seen, nil, err
				}
			}
			return len(rows), k, seen, texted, nil
		}
	}
	db, err := sql.Open("sqlite", sqliteuri.File(wd.db, "_pragma=busy_timeout(60000)"))
	if err != nil {
		return 0, 0, seen, nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	// The index is rebuilt from the files at will: no waiting for the disk.
	if _, err := db.Exec("PRAGMA synchronous=OFF"); err != nil {
		return 0, 0, seen, nil, err
	}
	tx, err := db.Begin()
	if err != nil {
		return 0, 0, seen, nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DROP TABLE IF EXISTS words"); err != nil {
		return 0, 0, seen, nil, err
	}
	if err := putPages(tx, pageRows); err != nil {
		return 0, 0, seen, nil, err
	}
	// A folder rewritten in place (a change of depth) keeps its passages
	// for search until the meaning phase writes them again.
	if err := embed.ForgetAllPassages(tx); err != nil {
		return 0, 0, seen, nil, err
	}
	if len(rows) == 0 {
		if _, err := tx.Exec(WordsStub); err != nil {
			return 0, 0, seen, nil, err
		}
		return 0, 0, seen, nil, tx.Commit()
	}
	if _, err := tx.Exec(wordsTable); err != nil {
		return 0, 0, seen, nil, err
	}
	st, err := tx.Prepare("INSERT INTO words (tinode, fname, wordf) VALUES (?, ?, ?)")
	if err != nil {
		return 0, 0, seen, nil, err
	}
	for _, r := range rows {
		if _, err := st.Exec(r.ino, r.name, r.text); err != nil {
			st.Close()
			return 0, 0, seen, nil, err
		}
	}
	st.Close()
	return len(rows), 0, seen, texted, tx.Commit()
}

// readWordText is f's text as its words row holds it; ok is false where
// there is none to read.
func readWordText(f wordFile, rel string, o WordsOptions) (text string, ok bool) {
	text, _, ok = readWordTextPages(f, rel, o)
	return text, ok
}

// readWordTextPages is readWordText with the record its cache entry keeps
// of a PDF's pages not read (pagesread), zero for a document read whole.
func readWordTextPages(f wordFile, rel string, o WordsOptions) (text string, pages pagesread.Record, ok bool) {
	abs := filepath.Join(o.KBRoot, rel, f.name)
	if f.text {
		b, err := readTextFile(abs, f, o)
		if err != nil {
			if o.Unread != nil {
				o.Unread(extract.Unread{Path: filepath.ToSlash(filepath.Join(rel, f.name)), Reason: extract.ReasonFor(abs, err)})
			}
			return "", pagesread.Record{}, false
		}
		return pytext.ReadText(b, extract.MaxText), pagesread.Record{}, true
	}
	// An entry is the text of the file listed, not of one that was at its
	// path before, nor of one put there since it was listed: the cache is
	// kept by path, so the file at it now must be the one listed, and where
	// a file's permissions are asked, they must allow it.
	entry := extract.CacheFile(o.Cache, filepath.ToSlash(filepath.Join(rel, f.name)))
	if !extract.Of(entry, abs, f.st) || !stillListed(abs, f, o) {
		return "", pagesread.Record{}, false
	}
	b, err := os.ReadFile(entry)
	if err != nil {
		return "", pagesread.Record{}, false
	}
	text = pytext.ReadText(b, extract.MaxText)
	if extract.ImageSuffixes[f.suffix] && pytext.Strip(text) == "" && o.VisionModel {
		return "", pagesread.Record{}, false
	}
	pages, _ = pagesread.FromHead(text)
	return extract.IndexText(text), pages, true
}

// readTextFile is the head of a text file. One online only, to be
// downloaded, is fetched first (dataless.Fetch).
func readTextFile(abs string, f wordFile, o WordsOptions) ([]byte, error) {
	if o.Download && dataless.Possible() {
		if st, err := os.Stat(abs); err == nil && dataless.Is(abs, st) {
			if err := dataless.Fetch(abs); err != nil {
				return nil, fmt.Errorf("%w: %v", extract.ErrDownload, err)
			}
		}
	}
	in, err := reach.Open(o.root(), abs)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	if err := o.mayRead(f, in.File); err != nil {
		return nil, err
	}
	b, err := readHead(in)
	if err == nil && o.Mirror != nil {
		if headRead != nil {
			headRead(abs)
		}
		// And as it was read: a change while it was is asked of too.
		err = o.mayRead(f, in.File)
	}
	return b, err
}

// headRead, for tests, is called once a file's text is read, before it is
// asked again.
var headRead func(abs string)

// stillListed says whether the file at abs is the one f was listed as, and
// may be read as it was then (mayRead).
func stillListed(abs string, f wordFile, o WordsOptions) bool {
	in, err := reach.Open(o.root(), abs)
	if err != nil {
		return false
	}
	defer in.Close()
	return o.mayRead(f, in.File) == nil
}

// mayRead says whether the text of in, the file f opened to be read, may go
// into its folder's database: it is the file listed, and the questions
// asked of it then (textAllowed, Mirror.CoversFile) have the same answer
// for it as it is now.
func (o WordsOptions) mayRead(f wordFile, in *os.File) error {
	now, err := in.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(f.st, now) || !textAllowed(f.dir, now) {
		return errFileChanged
	}
	if o.Mirror != nil {
		a, err := posixaccess.OfFile(in)
		if err != nil || !o.Mirror.CoversFile(f.dirAccess, a) {
			return errFileChanged
		}
	}
	return nil
}

// textAllowed says whether the text of the file st may be in the index of
// its folder dir, by their permissions. It is asked as the file is listed
// and again of the file opened.
func textAllowed(dir, st os.FileInfo) bool {
	return !posixaccess.FileLevel() || posixaccess.Shared(dir, st)
}

var errFileChanged = errors.New("the file changed while it was read")

// spare runs each(i) for every i below n, on this goroutine and on as many
// more as sem has free slots for: a sync of one big folder reads its files
// side by side, while a build whose folders hold every slot reads each
// folder on its own worker as before.
func spare(n int, sem chan struct{}, each func(int)) {
	var next atomic.Int64
	work := func() {
		for i := int(next.Add(1)) - 1; i < n; i = int(next.Add(1)) - 1 {
			each(i)
		}
	}
	var wg sync.WaitGroup
helpers:
	for range n - 1 {
		select {
		case sem <- struct{}{}:
		default:
			break helpers
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			work()
		}()
	}
	work()
	wg.Wait()
}

// previousClone is the previous index's db.db cloned and read through
// while the folder's texts are read, for keepWords.
type previousClone struct {
	file string
	done chan struct{}
	err  error
}

// cloneStarted, where a test sets it, runs as each clone starts.
var cloneStarted func()

func startClone(db, prev string) *previousClone {
	c := &previousClone{file: db + ".keep", done: make(chan struct{})}
	os.Remove(c.file)
	go func() {
		defer close(c.done)
		if cloneStarted != nil {
			cloneStarted()
		}
		st, err := os.Stat(prev)
		if err == nil && !st.Mode().IsRegular() {
			err = errNotKept
		}
		if err == nil {
			err = clonePrevious(prev, c.file)
		}
		if err == nil {
			err = cacheFile(c.file)
		}
		c.err = err
	}()
	return c
}

// wait is the clone's error, once it is made.
func (c *previousClone) wait() error {
	<-c.done
	return c.err
}

// discard removes the clone, once it is made, where keepWords did not move
// it over db.
func (c *previousClone) discard() {
	<-c.done
	os.Remove(c.file)
}

// wordsJobs is how many folders WriteWords writes at once.
func wordsJobs(jobs int) int { return max(1, min(jobs, 8)) }

// clonesAhead are clones of the previous index's db.db started once a
// sync's names phase has made its tree, while the documents pass still
// runs, so the text phase finds them made and read through.
type clonesAhead struct {
	mu     sync.Mutex
	clones map[string]*previousClone
}

// startClonesAhead starts the clones of previous for the folders of index
// that WriteWords (with these options) writes first.
func startClonesAhead(index, previous string, noRecurse bool, jobs int) *clonesAhead {
	a := &clonesAhead{clones: map[string]*previousClone{}}
	n := wordsJobs(jobs)
	filepath.WalkDir(index, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if len(a.clones) == n {
			return fs.SkipAll
		}
		db := filepath.Join(p, "db.db")
		if _, err := os.Stat(db); err == nil {
			rel, _ := filepath.Rel(index, p)
			a.clones[db] = startClone(db, filepath.Join(previous, rel, "db.db"))
		}
		if noRecurse {
			return fs.SkipAll
		}
		return nil
	})
	return a
}

// take is db's clone started ahead, nil where there is none.
func (a *clonesAhead) take(db string) *previousClone {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.clones[db]
	delete(a.clones, db)
	return c
}

// discard removes the clones not taken, once they are made.
func (a *clonesAhead) discard() {
	if a == nil {
		return
	}
	a.mu.Lock()
	cs := a.clones
	a.clones = nil
	a.mu.Unlock()
	for _, c := range cs {
		c.discard()
	}
}

// wordsShadows are the tables that hold all of an fts5 table.
var wordsShadows = []string{"words_config", "words_content", "words_data", "words_docsize", "words_idx"}

var errNotKept = errors.New("words written whole")

// keepWords writes a folder's words table from clone, the previous index's
// db.db, when its table has the same definition, shadow tables and
// settings as a fresh one: it deletes and inserts only the rows whose
// inode, name or text differ, when that keeps more text than it deletes,
// gives the clone db's own tables and db's mode and owner, and moves it
// over db. Cloning costs next to nothing where the
// file system shares the blocks, where copying the table's rows costs as
// much as writing them. The table ends with the same rows and statistics
// as a fresh write, so every MATCH, bm25 and snippet answers the same;
// only rowids differ, and no search orders by them. ok false: db is as it
// was. purge: nothing of a row deleted stays in the file, for one that other
// accounts read.
func keepWords(db string, clone *previousClone, rows []wordRow, keepVectors, purge bool) (kept int, ok bool) {
	st, err := os.Stat(db)
	if err != nil {
		return 0, false
	}
	compact := db + ".compact"
	os.Remove(compact)
	defer os.Remove(compact)
	if err := clone.wait(); err != nil {
		return 0, false
	}
	out := clone.file
	kept, compacted, err := graftWords(clone.file, db, compact, rows, keepVectors, purge)
	if compacted {
		out = compact
	}
	if err == nil {
		err = matchFile(out, st)
	}
	if err == nil {
		err = os.Rename(out, db)
	}
	if err != nil {
		return 0, false
	}
	return kept, true
}

// clonePrevious copies prev to dst under a read lock on prev, so that no
// writer is partway through it.
func clonePrevious(prev, dst string) error {
	h, err := sql.Open("sqlite", sqliteuri.File(prev, "mode=ro&_pragma=busy_timeout(60000)"))
	if err != nil {
		return err
	}
	defer h.Close()
	tx, err := h.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var mode string
	if err := tx.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		return err
	}
	// A WAL database's commits are partly in its log, not its file.
	if mode == "wal" {
		return errors.New("prev is in WAL mode")
	}
	if err := tx.QueryRow("SELECT count(*) FROM sqlite_master").Scan(new(int)); err != nil {
		return err
	}
	return cloneFile(prev, dst)
}

// cacheFile reads file through once. A clone is a new file, none of whose
// pages are cached, and SQLite reads what it needs one page at a time: on
// kb-flat's 46 MB folder, planning on the clone took 219-228 ms against
// 18 ms cached, and one sequential read caches the whole file in 18 ms.
func cacheFile(file string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(io.Discard, f)
	return err
}

// copyFile copies src to a new file dst (on Linux by copy_file_range,
// which shares the blocks where the file system can).
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// matchFile gives dst want's mode and owner.
func matchFile(dst string, want os.FileInfo) error {
	keep := fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky
	if err := os.Chmod(dst, want.Mode()&keep); err != nil {
		return err
	}
	if err := matchOwner(dst, want); err != nil {
		return err
	}
	st, err := os.Stat(dst)
	if err != nil {
		return err
	}
	if st.Mode() != want.Mode() {
		return fmt.Errorf("%s: mode %v, want %v", dst, st.Mode(), want.Mode())
	}
	return nil
}

// graftWords turns file, a clone of the previous db.db, into the new one:
// its words rows changed as keepWords says, its vector tables kept with
// keepVectors, and every other table, view, index and trigger db's, with
// db's rows. compacted: the new one is at compact instead.
func graftWords(file, db, compact string, rows []wordRow, keepVectors, purge bool) (kept int, compacted bool, err error) {
	h, err := sql.Open("sqlite", sqliteuri.File(file, "_pragma=busy_timeout(60000)"))
	if err != nil {
		return 0, false, err
	}
	defer h.Close()
	ctx := context.Background()
	c, err := h.Conn(ctx)
	if err != nil {
		return 0, false, err
	}
	defer c.Close()
	exec := func(q string, args ...any) error {
		_, err := c.ExecContext(ctx, q, args...)
		return err
	}
	// The clone is this sync's alone until it is moved over db.
	// secure_delete: a removed file's text leaves the pages it was on.
	for _, q := range []string{"PRAGMA journal_mode=OFF", "PRAGMA synchronous=OFF", "PRAGMA secure_delete=ON"} {
		if err := exec(q); err != nil {
			return 0, false, err
		}
	}
	if err := exec("ATTACH ? AS fresh", sqliteuri.File(db, "mode=ro")); err != nil {
		return 0, false, err
	}
	ro, err := c.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	if err := sameWordsTable(ro, "main"); err != nil {
		ro.Rollback()
		return 0, false, err
	}
	if err := graftable(ro); err != nil {
		ro.Rollback()
		return 0, false, err
	}
	keep, stale, err := planWords(ro, rows)
	ro.Rollback()
	if err != nil {
		return 0, false, err
	}
	// The previous index's other virtual tables (gvec, whose vec0 module
	// only gufi_sqlite3 carries) leave the schema here, as DROP TABLE
	// cannot reach them; their shadow tables are plain tables after.
	if err := exec("PRAGMA writable_schema=ON"); err != nil {
		return 0, false, err
	}
	vtabs := "DELETE FROM main.sqlite_master WHERE type = 'table' AND name <> 'words' AND rootpage = 0 AND sql LIKE 'CREATE VIRTUAL TABLE %'"
	if keepVectors {
		vtabs += " AND name <> 'gvec'"
	}
	if err := exec(vtabs); err != nil {
		exec("PRAGMA writable_schema=RESET")
		return 0, false, err
	}
	if err := exec("PRAGMA writable_schema=RESET"); err != nil {
		return 0, false, err
	}
	tx, err := c.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	later, err := replaceSchema(tx, keepVectors)
	if err != nil {
		return 0, false, err
	}
	var optimize bool
	if kept, optimize, err = applyWords(tx, rows, keep, stale); err != nil {
		return 0, false, err
	}
	// A deleted row's words stay in the segment they were written in until a
	// merge takes it, and its passages in pages the meaning phase, which does
	// not clear what it frees, writes over. optimize makes the segments anew,
	// and the vectors go below with it. With 2,000 files and 54 MB of text in
	// the folder it takes a sync's text step from 0.10 to 0.30 s.
	optimize = optimize || purge && len(stale) > 0
	if keepVectors {
		var written []string
		for i, r := range rows {
			if !keep[i] {
				written = append(written, r.name)
			}
		}
		if err := embed.ForgetPassages(tx, written); err != nil {
			return 0, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, false, err
	}
	if optimize {
		// optimize writes the new segment before it frees the old ones.
		// Kept vectors would leave it no free pages to write into, and the
		// old segments' pages free after: the vectors go first, as without
		// KeepVectors, and the meaning phase writes them whole.
		if keepVectors {
			before, err := freePages(ctx, c)
			if err != nil {
				return 0, false, err
			}
			if err := dropKeptVectors(ctx, c); err != nil {
				return 0, false, err
			}
			after, err := freePages(ctx, c)
			if err != nil {
				return 0, false, err
			}
			later += after - before
			keepVectors = false
		}
		if err := exec("INSERT INTO main.words(words) VALUES ('optimize')"); err != nil {
			return 0, false, err
		}
	}
	// A clone keeps the pages the previous file had free, and optimize
	// frees the old segments; the meaning phase fills about later pages
	// again. Past a tenth of the rest, the folder is compacted, so a synced
	// folder stays within about a tenth of a fresh write's size.
	free, err := freePages(ctx, c)
	if err != nil {
		return 0, false, err
	}
	var pages int
	if err := c.QueryRowContext(ctx, "PRAGMA main.page_count").Scan(&pages); err != nil {
		return 0, false, err
	}
	if waste := free - later; waste*10 > pages-waste {
		// VACUUM makes every table again, and vec0 is not here: the
		// meaning phase writes the vectors whole.
		if keepVectors {
			if err := dropKeptVectors(ctx, c); err != nil {
				return 0, false, err
			}
		}
		return kept, true, exec("VACUUM main INTO ?", compact)
	}
	return kept, false, nil
}

func freePages(ctx context.Context, c *sql.Conn) (n int, err error) {
	err = c.QueryRowContext(ctx, "PRAGMA main.freelist_count").Scan(&n)
	return n, err
}

// dropKeptVectors removes the passages and vectors a graft kept.
func dropKeptVectors(ctx context.Context, c *sql.Conn) error {
	if err := embed.DropVectors(ctx, c); err != nil {
		return err
	}
	_, err := c.ExecContext(ctx, "DROP TABLE IF EXISTS main.gchunks")
	return err
}

// dropVectorTables removes the vector tables and passages of every db.db
// in an index tree (its top one alone with noRecurse).
func dropVectorTables(index string, noRecurse bool) error {
	var dbs []string
	if noRecurse {
		dbs = []string{filepath.Join(index, "db.db")}
	} else if err := filepath.WalkDir(index, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() == "db.db" {
			dbs = append(dbs, p)
		}
		return err
	}); err != nil {
		return err
	}
	ctx := context.Background()
	for _, f := range dbs {
		if !exists(f) {
			continue
		}
		if err := func() error {
			db, err := sql.Open("sqlite", sqliteuri.File(f, "_pragma=busy_timeout(60000)"))
			if err != nil {
				return err
			}
			defer db.Close()
			conn, err := db.Conn(ctx)
			if err != nil {
				return err
			}
			defer conn.Close()
			if err := embed.DropVectors(ctx, conn); err != nil {
				return err
			}
			_, err = conn.ExecContext(ctx, "DROP TABLE IF EXISTS main.gchunks")
			return err
		}(); err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
	}
	return nil
}

var wordsRef = sync.OnceValues(func() ([2]string, error) {
	h, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return [2]string{}, err
	}
	defer h.Close()
	h.SetMaxOpenConns(1)
	if _, err := h.Exec(wordsTable); err != nil {
		return [2]string{}, err
	}
	tx, err := h.Begin()
	if err != nil {
		return [2]string{}, err
	}
	defer tx.Rollback()
	return wordsDefinition(tx, "main")
})

// wordsDefinition is a words table's definition, shadow tables and
// settings in schema, to compare.
func wordsDefinition(tx *sql.Tx, schema string) ([2]string, error) {
	names := "'words', '" + strings.Join(wordsShadows, "', '") + "'"
	tables, err := queryText(tx, "SELECT name, sql FROM "+schema+".sqlite_master WHERE name IN ("+names+") ORDER BY name")
	if err != nil {
		return [2]string{}, err
	}
	config, err := queryText(tx, "SELECT k, v FROM "+schema+".words_config ORDER BY k")
	return [2]string{tables, config}, err
}

// sameWordsTable reports whether schema's words table is one this build
// writes.
func sameWordsTable(tx *sql.Tx, schema string) error {
	ref, err := wordsRef()
	if err != nil {
		return err
	}
	if got, err := wordsDefinition(tx, schema); err != nil || got != ref {
		return errNotKept
	}
	return nil
}

// graftable reports whether main can take fresh's schema whole: the same
// page size and vacuum mode, no virtual table in fresh, and no internal
// table (sqlite_stat1) in either to carry over. main's sqlite_sequence
// (gvec's vec0 tables count by AUTOINCREMENT) stays, emptied as they are
// dropped; the meaning phase counts in it again.
func graftable(tx *sql.Tx) error {
	for _, p := range []string{"page_size", "auto_vacuum"} {
		var a, b int
		if err := tx.QueryRow("PRAGMA main." + p).Scan(&a); err != nil {
			return err
		}
		if err := tx.QueryRow("PRAGMA fresh." + p).Scan(&b); err != nil {
			return err
		}
		if a != b {
			return fmt.Errorf("%s %d, the new db.db's %d", p, a, b)
		}
	}
	var n int
	q := `SELECT (SELECT count(*) FROM main.sqlite_master WHERE type = 'table' AND name LIKE 'sqlite\_%' ESCAPE '\' AND name <> 'sqlite_sequence') +
		(SELECT count(*) FROM fresh.sqlite_master WHERE type = 'table' AND (name LIKE 'sqlite\_%' ESCAPE '\' OR (rootpage = 0 AND sql LIKE 'CREATE VIRTUAL TABLE %')))`
	if err := tx.QueryRow(q).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return errors.New("internal or virtual tables to carry over")
	}
	return nil
}

// replaceSchema drops everything of main's but its words table, and its
// vector tables with keepVectors, and makes fresh's tables, views, indexes
// and triggers there, with fresh's rows and user_version and
// application_id. later is the pages that dropping what fresh lacks
// (gchunks, gvec's tables) frees, which the meaning phase writes again.
func replaceSchema(tx *sql.Tx, keepVectors bool) (later int, err error) {
	keep := map[string]bool{"words": true}
	for _, t := range wordsShadows {
		keep[t] = true
	}
	if keepVectors {
		for _, t := range []string{"gvec", "gchunks", "gvecmodel"} {
			keep[t] = true
		}
	}
	type object struct{ typ, name, sql string }
	list := func(schema string) ([]object, error) {
		rs, err := tx.Query("SELECT type, name, sql FROM " + schema + ".sqlite_master WHERE sql IS NOT NULL AND name NOT LIKE 'sqlite\\_%' ESCAPE '\\' ORDER BY rowid")
		if err != nil {
			return nil, err
		}
		defer rs.Close()
		var out []object
		for rs.Next() {
			var o object
			if err := rs.Scan(&o.typ, &o.name, &o.sql); err != nil {
				return nil, err
			}
			if !keep[o.name] && !(keepVectors && strings.HasPrefix(o.name, "gvec_")) {
				out = append(out, o)
			}
		}
		return out, rs.Err()
	}
	old, err := list("main")
	if err != nil {
		return 0, err
	}
	made, err := list("fresh")
	if err != nil {
		return 0, err
	}
	inFresh := map[string]bool{}
	for _, o := range made {
		inFresh[o.name] = true
	}
	free := func() (n int, err error) {
		err = tx.QueryRow("PRAGMA main.freelist_count").Scan(&n)
		return n, err
	}
	drop := func(fresh bool) error {
		for _, typ := range []string{"trigger", "view", "index", "table"} {
			for _, o := range old {
				if o.typ != typ || inFresh[o.name] != fresh {
					continue
				}
				if _, err := tx.Exec("DROP " + strings.ToUpper(typ) + " IF EXISTS main." + sqlIdent(o.name)); err != nil {
					return err
				}
			}
		}
		return nil
	}
	before, err := free()
	if err != nil {
		return 0, err
	}
	if err := drop(false); err != nil {
		return 0, err
	}
	after, err := free()
	if err != nil {
		return 0, err
	}
	if err := drop(true); err != nil {
		return 0, err
	}
	for _, o := range made {
		if _, err := tx.Exec(o.sql); err != nil {
			return 0, err
		}
	}
	for _, o := range made {
		if o.typ != "table" {
			continue
		}
		if _, err := tx.Exec("INSERT INTO main." + sqlIdent(o.name) + " SELECT * FROM fresh." + sqlIdent(o.name)); err != nil {
			return 0, err
		}
	}
	for _, p := range []string{"user_version", "application_id"} {
		var v int64
		if err := tx.QueryRow("PRAGMA fresh." + p).Scan(&v); err != nil {
			return 0, err
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA main.%s = %d", p, v)); err != nil {
			return 0, err
		}
	}
	return after - before, nil
}

func sqlIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// planWords matches main's words rows to rows: keep marks the rows whose
// inode, name and text a row of main has, stale lists main's other rows.
// errNotKept: keeping would delete as much text as it keeps.
func planWords(tx *sql.Tx, rows []wordRow) (keep []bool, stale []int64, err error) {
	at := make(map[string]int, len(rows))
	for i, r := range rows {
		at[r.name] = i
	}
	keep = make([]bool, len(rows))
	keptChars, staleChars := 0, 0
	q, err := tx.Query("SELECT id, c0, c1, c2 FROM main.words_content")
	if err != nil {
		return nil, nil, err
	}
	defer q.Close()
	for q.Next() {
		var id int64
		var ino, name, text sql.NullString
		if err := q.Scan(&id, &ino, &name, &text); err != nil {
			return nil, nil, err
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
	if err := q.Err(); err != nil {
		return nil, nil, err
	}
	if keptChars <= staleChars {
		return nil, nil, errNotKept
	}
	return keep, stale, nil
}

// applyWords deletes main's stale words rows and inserts the rows not
// kept.
func applyWords(tx *sql.Tx, rows []wordRow, keep []bool, stale []int64) (kept int, optimize bool, err error) {
	del, err := tx.Prepare("DELETE FROM main.words WHERE rowid = ?")
	if err != nil {
		return 0, false, err
	}
	defer del.Close()
	for _, id := range stale {
		if _, err := del.Exec(id); err != nil {
			return 0, false, err
		}
	}
	ins, err := tx.Prepare("INSERT INTO main.words (tinode, fname, wordf) VALUES (?, ?, ?)")
	if err != nil {
		return 0, false, err
	}
	defer ins.Close()
	for i, r := range rows {
		if keep[i] {
			kept++
			continue
		}
		if _, err := ins.Exec(r.ino, r.name, r.text); err != nil {
			return 0, false, err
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
			return 0, false, err
		}
		big, rest, err := segmentPages(tx)
		if err != nil {
			return 0, false, err
		}
		optimize = rest*20 > big
	}
	return kept, optimize, nil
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
func readHead(f io.Reader) ([]byte, error) {
	return io.ReadAll(io.LimitReader(f, int64(extract.MaxText)*8))
}
