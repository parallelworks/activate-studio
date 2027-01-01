package index

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/skipfile"
)

// LibraryPaths are where one library the Studio builds of a folder here
// lives (libraryBuild.ts): its folder, its index tree, the folder that
// holds the tree and its staging, its extract cache, its embedding cache
// and its skip file.
type LibraryPaths struct {
	Source, Index, IndexDir, Cache, EmbedCache, SkipFile string
	// SkipTypesFile is its list of file types left out, beside SkipFile.
	SkipTypesFile string
}

// LibraryWork runs the passes of a library build or sync with the tools
// the main folder's jobs use (gufi_dir2index, `studio-server extract`, the
// words writer and `studio-server embed`), under the library's own paths
// and settings. It is not an index job of its own: the caller's job
// (StartOwnJob) shows its progress.
type LibraryWork struct {
	c *jobCtx
}

// LibraryWorkOptions are a LibraryWork's settings and hooks.
type LibraryWorkOptions struct {
	// JobID names the job in the index log.
	JobID int
	// Library is the library's id, which each of its lines in the index
	// log carries (LibraryTag).
	Library string
	// VisionKey is the key images are described with, for a library built
	// for one person: ok false describes none, and why says so in the
	// job's log. Nil is the Studio's own.
	VisionKey func() (key, why string, ok bool)
	Settings  Settings
	Threads   int
	// Denied takes the folders gufi_dir2index could not read, or could not
	// make an index folder for (omissions.ts's record of the library).
	Denied func(paths []string)
	// Embedded is called after embeddings changed, with the delay the map
	// of the library is made again after (semanticMap.ts).
	Embedded func(delay time.Duration)
	// Download reads files that are online only (package dataless), which
	// downloads them; off, they index by name and are counted.
	Download bool
	// Phase is called as a phase (names, documents, text, meaning) starts,
	// moves on and finishes, with a copy of it: its counts, and the note it
	// finished with, such as how many files could not be read.
	Phase func(Phase)
}

// LibraryWork is a LibraryWork over p, with this indexer's tools, log and
// configuration.
func (ix *Indexer) LibraryWork(ctx context.Context, p LibraryPaths, o LibraryWorkOptions) *LibraryWork {
	paths := ix.P
	paths.KBRoot, paths.GufiIndex, paths.IndexDir = p.Source, p.Index, p.IndexDir
	paths.ExtractCache, paths.EmbedCache, paths.SkipFile, paths.SkipTypesFile = p.Cache, p.EmbedCache, p.SkipFile, p.SkipTypesFile
	sub := &Indexer{App: ix.App, P: paths, Settings: ix.Settings, Log: ix.Log, Hooks: ix.Hooks, recs: map[int]*jobRec{}, holdFile: ix.holdFile, phaseStep: ix.phaseStep, library: o.Library}
	sub.Hooks.ScheduleMapRebuild = func(d time.Duration) {
		if o.Embedded != nil {
			o.Embedded(d)
		}
	}
	sub.deniedTo = func(paths []string) {
		if o.Denied != nil {
			o.Denied(paths)
		}
	}
	threads := o.Threads
	if threads <= 0 {
		threads = 1
	}
	rec := &jobRec{pub: &IndexJob{ID: o.JobID, Kind: "folder", Phases: []*Phase{}}, ctx: ctx}
	return &LibraryWork{c: &jobCtx{ix: sub, rec: rec, ctx: ctx, threads: threads, settings: o.Settings, visionKey: o.VisionKey, phaseSeen: o.Phase, download: o.Download, read: &DocumentsRead{}}}
}

// Library is the id of the library w builds.
func (w *LibraryWork) Library() string { return w.c.ix.library }

// Vision is the captioning model the documents pass describes images
// with, "" for none, and the key: "" for the Studio's own.
func (w *LibraryWork) Vision() (model, key string) { return w.c.vision() }

// Names is gufi_dir2index of src into stage; it returns the tree it wrote
// (stage/<base of src>). maxLevel0 indexes the top folder alone.
func (w *LibraryWork) Names(src, stage string, maxLevel0 bool) (string, error) {
	return w.c.names(src, stage, maxLevel0)
}

// Documents is the extraction pass over the library's folder, or one
// folder of it (subdir), or its top folder's own files (noRecurse).
func (w *LibraryWork) Documents(subdir string, noRecurse bool) error {
	return w.c.documents(scope{subdir: subdir, noRecurse: noRecurse}, nil)
}

// Text writes the words tables over index, a tree that mirrors kbRoot,
// from the files there and the extract cache folder cache; a sync passes
// previous, the live index the tree replaces, to keep unchanged rows.
func (w *LibraryWork) Text(kbRoot, index, cache, previous string, noRecurse bool) error {
	return w.c.text(textScope{kbRoot: kbRoot, index: index, cache: cache, previous: previous, noRecurse: noRecurse})
}

// Meaning embeds index with the library's embedding cache; prune drops
// cache entries the index no longer uses (a whole build only).
func (w *LibraryWork) Meaning(index string, noRecurse, prune bool) error {
	return w.c.meaning(meaningScope{index: index, noRecurse: noRecurse, prune: prune}, nil)
}

// DocumentsRead is what a documents pass said of the files it did not
// read: documents no reader could read, and files left online only.
// Counted is false where no pass ran (nothing had changed).
type DocumentsRead struct {
	Failed, OnlineOnly int
	Counted            bool
	// Unread names the first extract.UnreadMax files of Failed, with why;
	// the text pass adds the text files it could not read.
	Unread []extract.Unread
	// NotIndexed counts the documents read whose text the text pass did
	// not put in the index (WordsResult.Missing).
	NotIndexed int
}

// OnPhase sets LibraryWorkOptions.Phase, before the passes run.
func (w *LibraryWork) OnPhase(fn func(Phase)) { w.c.phaseSeen = fn }

// Read is what the last documents pass of w said.
func (w *LibraryWork) Read() DocumentsRead {
	var r DocumentsRead
	w.c.with(func(*IndexJob) { r = *w.c.read; r.Unread = append([]extract.Unread(nil), r.Unread...) })
	return r
}

// VerifyTree checks GUFI reads the tree a build wrote.
func (w *LibraryWork) VerifyTree(tree string) error { return w.c.ix.verifyTree(w.c.ctx, tree) }

// ---- indexModes.ts, for the library builds ----

// RmTree removes a tree as rm -rf does, opening its folders first when one
// keeps the removal out.
func RmTree(p string) error { return rmTree(p) }

// OpenDir gives a folder read, write and search permission for its owner.
func OpenDir(p string) { openDir(p) }

// OpenIndex opens the index folders of the locked folders, parents first.
func OpenIndex(built string, locked []Locked) { openIndex(built, locked) }

// RecoverSwap is recoverSwap: the newest of olds with a db.db put back at
// dest when a stop cut a swap off between its renames; "" otherwise.
func RecoverSwap(dest string, olds []string) string { return recoverSwap(dest, olds) }

// CountDbs counts the db.db files written so far under a tree.
func CountDbs(root string) int { return countDbs(root) }

// LockedUnder is lockedUnder: the locked folders at or below rel, with
// paths made relative to it.
func LockedUnder(locked []Locked, rel string) []Locked {
	if rel == "" {
		return locked
	}
	var out []Locked
	for _, l := range locked {
		switch {
		case l.Rel == rel:
			out = append(out, Locked{Rel: "", Dirs: l.Dirs})
		case strings.HasPrefix(l.Rel, rel+"/"):
			out = append(out, Locked{Rel: l.Rel[len(rel)+1:], Dirs: l.Dirs})
		}
	}
	return out
}

// MissingIndexDirs are the folders of scan, by their path below the root,
// that have no db.db in the tree built of it. gufi_dir2index, meeting a
// folder it may not open, sometimes stops before it has indexed the
// readable folders beside it; a build indexes these again.
func MissingIndexDirs(built string, scan Scan) []string {
	denied := map[string]bool{}
	for _, d := range scan.Denied {
		denied[d] = true
	}
	under := func(rel string) bool {
		for d := range denied {
			if d == "" || rel == d || strings.HasPrefix(rel, d+"/") {
				return true
			}
		}
		return false
	}
	var out []string
	for _, rel := range scan.Order {
		if under(rel) {
			continue
		}
		if _, err := os.Stat(filepath.Join(built, rel, "db.db")); err != nil {
			out = append(out, rel)
		}
	}
	return out
}

// SkipDirs are the folder names every pass over this index leaves out: the
// lines of its skip file, written with skipfile.Default only when there is
// none, so a person's edits to it stay. The main folder's is the list for
// all libraries, and one an earlier Studio wrote, unchanged, becomes
// today's default (skipfile.Dirs).
func (ix *Indexer) SkipDirs() []string {
	if ix.library != "" {
		return skipfile.Ensure(ix.P.SkipFile, func() []string { return skipfile.Default })
	}
	return skipfile.Dirs(ix.P.SkipFile)
}

// SkipTypes are the file types (".iso") whose files keep their names in
// this index but are not read: no documents pass, text or meaning.
func (ix *Indexer) SkipTypes() []string {
	if ix.P.SkipTypesFile == "" {
		return nil
	}
	return skipfile.Types(ix.P.SkipTypesFile)
}

// LibraryTag is what the index log's lines about library id carry, in
// their brackets: "[12 folder library=papers]" for its passes, and
// "[library=papers]" for the rest of its build.
func LibraryTag(id string) string { return "library=" + id }
