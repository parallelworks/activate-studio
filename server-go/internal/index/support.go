package index

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
	"github.com/parallelworks/activate-studio/server-go/internal/embedendpoint"
	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/skipfile"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
	"github.com/parallelworks/activate-studio/server-go/internal/staging"
)

// ---- dirScan.ts ----

// Scan is scanLatestDetail's answer.
type Scan struct {
	// Latest is each folder's latest change in whole milliseconds (its own
	// time and the newest of the files directly in it), by its path below
	// the root ("" for the root), in walk order.
	Latest map[string]int64
	// Ctime is each folder's newest ctime, its own and its files', in
	// whole milliseconds (Ctimes).
	Ctime map[string]int64
	// Ino is each folder's inode, 0 where the platform has none (Ctimes).
	Ino map[string]uint64
	// Mounts is each folder's Mount, its device against its parent's.
	Mounts map[string]Mount
	// Files is how many files each folder holds directly.
	Files map[string]int
	// Held is how many of those are not a file manager's own
	// (finderFiles). A scan of one folder alone (ScanOne) has none.
	Held  map[string]int
	Order []string
	// Denied are the folders that could not be listed for want of
	// permission.
	Denied []string
	// Kept are the folders a sync keeps as the last pass indexed them
	// (Keep), taken out of the rest.
	Kept   []string
	Locked []Locked
}

// finderFiles are the files Finder, and Windows Explorer, write in a folder
// they show. Their times do not move their folder's: opening a folder in a
// file manager is no change to its files, and would have the next sync read
// it again. Nor do they keep a folder from being empty (EmptyNow).
var finderFiles = map[string]bool{".DS_Store": true, ".localized": true, "desktop.ini": true, "Thumbs.db": true}

// FinderFile says name is one of finderFiles: a transfer's sync counts a
// source with only those as one with no files.
func FinderFile(name string) bool { return finderFiles[name] }

// untimed are the files a scan counts but does not time, and which keep no
// folder from being empty: a file manager's own (finderFiles), and an
// editor's lock file (extract.LockFile), there while a document is open, which
// the index leaves out (LeaveOutOwn).
func untimed(name string) bool { return finderFiles[name] || extract.LockFile(name) }

// ScanLatest is dirScan.ts's scanLatestDetail over what gufi_dir2index
// indexes: the folders the skip file names (and the defaults skipfile.Set
// adds) are passed over, and every other folder and file is taken, dot
// names too, so a hidden folder or file changed is synced as the build
// indexed it. Finder's own files (finderFiles) are counted, not timed.
func ScanLatest(root string, skip []string) Scan {
	return ScanLatestProgress(root, skip, nil)
}

// ScanLatestProgress is ScanLatest, calling progress about every half
// second with the number of folders read so far: a scan of a big tree on a
// slow file system can run for hours, and this is what tells it is moving.
// progress runs on a goroutine of its own and returns before ScanLatestProgress
// does.
func ScanLatestProgress(root string, skip []string, progress func(done int)) Scan {
	return ScanLatestUntil(context.Background(), root, skip, progress)
}

// ScanLatestUntil is ScanLatestProgress, which reads no folder more once
// ctx ends: the scan it returns then is cut short, and is not to be used.
func ScanLatestUntil(ctx context.Context, root string, skip []string, progress func(done int)) Scan {
	return scanLatest(ctx, root, skip, progress, false)
}

// ScanOne is ScanLatest of root alone: its own time, ctime and inode and
// the newest of the files directly in it, without the folders in it.
func ScanOne(root string, skip []string) Scan {
	return scanLatest(context.Background(), root, skip, nil, true)
}

func scanLatest(ctx context.Context, root string, skip []string, progress func(done int), alone bool) Scan {
	passOver := skipfile.Set(skip)
	// Folders are listed and their files stat'd side by side, since on a
	// cluster or network filesystem each stat waits on a server; the
	// result is put together in the order a walk one folder at a time
	// gives.
	type folder struct {
		rel    string
		listed bool
		denied bool
		latest float64
		ctime  int64
		ino    uint64
		mount  Mount
		files  int
		held   int
		locked *Locked
		kids   []*folder
	}
	slots := make(sideBySide, scanWorkers())
	var read atomic.Int64
	stop := make(chan struct{})
	if progress != nil {
		go func() {
			t := time.NewTicker(500 * time.Millisecond)
			defer t.Stop()
			for {
				select {
				case <-stop:
					return
				case <-t.C:
					progress(int(read.Load()))
				}
			}
		}()
	}
	var visit func(abs, rel string, parent uint64, parentOK bool) *folder
	visit = func(abs, rel string, parent uint64, parentOK bool) *folder {
		if ctx.Err() != nil {
			return &folder{rel: rel}
		}
		read.Add(1)
		if scanVisit != nil {
			scanVisit()
		}
		f := &folder{rel: rel}
		entries, err := os.ReadDir(abs)
		if err != nil {
			f.denied = errors.Is(err, fs.ErrPermission)
			return f
		}
		f.listed = true
		f.mount = MountNotKnown
		var dev uint64
		devOK := false
		if st, err := os.Stat(abs); err == nil {
			f.latest, f.ctime, f.ino = msOf(st), ctimeMs(st), inodeOf(abs, st)
			f.locked = lockedEntry(abs, rel, st.Mode(), entries, passOver)
			dev, devOK = deviceOf(abs, st)
			f.mount = mountFrom(dev, devOK, parent, parentOK)
			if testMount(abs, st) {
				f.mount = AMount
			}
		}
		var dirs, files []string
		for _, e := range entries {
			if e.IsDir() {
				// The Studio's own in-progress folders are not listed, read
				// or indexed (staging.Name).
				if !passOver[e.Name()] && !staging.Name(e.Name()) {
					dirs = append(dirs, e.Name())
				}
				continue
			}
			files = append(files, e.Name())
			if !untimed(e.Name()) {
				f.held++
			}
		}
		f.files = len(files)
		if alone {
			dirs = nil
		}
		var wg sync.WaitGroup
		parts := (len(files) + scanFilesPerPart - 1) / scanFilesPerPart
		latest, ctime := make([]float64, parts), make([]int64, parts)
		for p := range parts {
			latest[p], ctime[p] = math.Inf(-1), math.MinInt64
			slots.run(&wg, func() {
				for _, name := range files[p*scanFilesPerPart : min(len(files), (p+1)*scanFilesPerPart)] {
					if untimed(name) {
						continue
					}
					if st, err := os.Stat(filepath.Join(abs, name)); err == nil {
						latest[p] = max(latest[p], msOf(st))
						ctime[p] = max(ctime[p], ctimeMs(st))
					}
				}
			})
		}
		f.kids = make([]*folder, len(dirs))
		for i, d := range dirs {
			r := d
			if rel != "" {
				r = rel + "/" + d
			}
			slots.run(&wg, func() { f.kids[i] = visit(filepath.Join(abs, d), r, dev, devOK) })
		}
		wg.Wait()
		for p := range parts {
			f.latest, f.ctime = max(f.latest, latest[p]), max(f.ctime, ctime[p])
		}
		return f
	}
	s := Scan{Latest: map[string]int64{}, Ctime: map[string]int64{}, Ino: map[string]uint64{}, Mounts: map[string]Mount{}, Files: map[string]int{}, Denied: []string{}}
	if !alone {
		s.Held = map[string]int{}
	}
	var add func(f *folder)
	add = func(f *folder) {
		if !f.listed {
			if f.denied {
				s.Denied = append(s.Denied, f.rel)
			}
			return
		}
		if f.locked != nil {
			s.Locked = append(s.Locked, *f.locked)
		}
		s.Latest[f.rel] = int64(f.latest)
		s.Ctime[f.rel] = f.ctime
		s.Ino[f.rel] = f.ino
		s.Mounts[f.rel] = f.mount
		s.Files[f.rel] = f.files
		if s.Held != nil {
			s.Held[f.rel] = f.held
		}
		s.Order = append(s.Order, f.rel)
		for _, k := range f.kids {
			add(k)
		}
	}
	pdev, pok := parentDevice(root)
	add(visit(root, "", pdev, pok))
	close(stop)
	if progress != nil {
		progress(int(read.Load()))
	}
	return s
}

// scanFilesPerPart is how many of a folder's files one goroutine stats.
const scanFilesPerPart = 256

// scanWorkers is how many folders, or parts of a folder's files, a scan
// reads at once besides its own. The time goes to waiting on the file
// system, not to the CPUs: over NFS with a 2 ms round trip, 64 at once
// read 150,000 folders 3.8 times as fast as 8, and on a local disk as fast.
func scanWorkers() int { return 64 }

// sideBySide holds the slots of a walk's goroutines besides the caller's.
// Each goroutine blocked in a file system call holds an OS thread, and Go
// stops a program at 10,000 threads; so a walk of a big tree on a slow
// file system starts no more than its slots.
type sideBySide chan struct{}

// run runs fn on another goroutine when a slot is free, else here.
func (s sideBySide) run(wg *sync.WaitGroup, fn func()) {
	select {
	case s <- struct{}{}:
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-s }()
			fn()
		}()
	default:
		fn()
	}
}

// scanVisit, where a test sets it, runs as ScanLatest or surveyDirs enters
// a folder.
var scanVisit func()

// msOf is a file's mtimeMs.
func msOf(st os.FileInfo) float64 { return float64(st.ModTime().UnixNano()) / 1e6 }

// ---- depthState.ts ----

// DepthRecord is what an index was last built or synced at.
type DepthRecord struct {
	Depth        Depth  `json:"depth"`
	OCR          bool   `json:"ocr"`
	MeaningSpeed string `json:"meaningSpeed"`
	// SkipTypes are the file types its files were not read for
	// (skipfile.Types): a change of them reads the text again.
	SkipTypes []string `json:"skipTypes,omitempty"`
	// SkipDirs are the folder names it left out (its skip file). A record
	// written before they were kept has none, so every name listed now
	// counts as newly left out once: an index built before .snapshot was
	// listed holds every snapshot, which the first sync after the upgrade
	// takes out.
	SkipDirs []string `json:"skipDirs,omitempty"`
	// EmbedModel is the endpoint model the passages were embedded with
	// (Settings.EmbedModel, "" for the offline one). A change re-runs the
	// meaning pass over the whole folder, which writes the new model's
	// vectors beside gvec.
	EmbedModel string `json:"embedModel,omitempty"`
	// EmbedEndpoint is the base URL of the endpoint EmbedModel was embedded
	// with. A change of endpoint with the same model name re-runs the pass
	// too: two providers' vectors of one model name are different spaces,
	// and comparing them would rank by the wrong distances.
	EmbedEndpoint string `json:"embedEndpoint,omitempty"`
	// EmbedChars is the input window the endpoint model's passages were
	// cut at: the limit its server reports, the one set in Settings, the
	// one a pass learned, or the default. A change re-cuts and re-embeds,
	// since a passage's stored hash names its cut.
	EmbedChars int `json:"embedChars,omitempty"`
}

// With is r for an index that leaves out the folders named dirs and does
// not read the files of types.
func (r DepthRecord) With(dirs, types []string) DepthRecord {
	r.SkipDirs, r.SkipTypes = nil, nil
	if len(dirs) > 0 {
		r.SkipDirs = slices.Clone(dirs)
	}
	if len(types) > 0 {
		r.SkipTypes = slices.Clone(types)
	}
	return r
}

// PruneLeftOut removes from the index tree at root each folder named in
// names, wherever it is, with what is under it: folders an earlier build
// indexed that a list of what is left out now names. It is how many, and
// the names it found.
func PruneLeftOut(root string, names []string) (int, []string) {
	set := make(map[string]bool, len(names))
	for _, n := range names {
		set[n] = true
	}
	n := 0
	var found []string
	var walk func(dir string)
	walk = func(dir string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			abs := filepath.Join(dir, e.Name())
			if set[e.Name()] {
				RmTree(abs)
				n++
				if !slices.Contains(found, e.Name()) {
					found = append(found, e.Name())
				}
				continue
			}
			walk(abs)
		}
	}
	walk(root)
	slices.Sort(found)
	return n, found
}

// PrunedLine is what the log says of PruneLeftOut's n folders named found.
func PrunedLine(n int, found []string) string {
	what := "1 folder"
	if n != 1 {
		what = fmt.Sprintf("%d folders", n)
	}
	return fmt.Sprintf("took %s named %s out of the index, as they are left out now", what, strings.Join(found, ", "))
}

// DepthChange is what applying a new depth runs over the whole library.
type DepthChange struct {
	Text, Meaning bool
	Label         string
	// LeftOut are the folder names now left out that were not before:
	// their folders are taken out of the index (PruneLeftOut).
	LeftOut []string
	// Lists: only what is left out changed, not the depth.
	Lists bool
}

// Work is whether the change has anything to run.
func (ch *DepthChange) Work() bool {
	return ch != nil && (ch.Text || ch.Meaning || len(ch.LeftOut) > 0)
}

var (
	tessOnce  sync.Once
	tessFound bool
)

// TesseractAvailable is preextract.ts's tesseractAvailable.
func TesseractAvailable() bool {
	tessOnce.Do(func() { tessFound = extract.FindTools().Tesseract != "" })
	return tessFound
}

// DepthRecordOf is the record for settings an index was built with now. A
// model the deployment does not serve is left out: the pass cannot write
// its vectors, so the index is not at it.
func DepthRecordOf(s Settings, indexBase string) DepthRecord {
	model, endpoint, chars := s.EmbedModel, "", 0
	if model != "" {
		e := embedendpoint.Of(indexBase)
		c := e.Resolve()
		if c.BaseURL == "" || !e.Listed(model) {
			model = ""
		} else {
			endpoint = c.BaseURL
			// The window in force without asking the server: the one set in
			// Settings, else the one a pass resolved or learned and kept.
			chars = c.MaxChars
			if chars == 0 {
				chars = embed.ReadWindow(filepath.Join(indexBase, embed.WindowFile), endpoint, model)
			}
			if chars == 0 {
				chars = embed.DefaultEndpointChars
			}
		}
	}
	return DepthRecord{Depth: s.Depth, OCR: s.OCR && TesseractAvailable(), MeaningSpeed: s.MeaningSpeed, EmbedModel: model, EmbedEndpoint: endpoint, EmbedChars: chars}
}

// ReadDepthRecord reads a record; nil when there is none. A record from
// before embedModel was kept has none, which reads as the offline model:
// a library set to an endpoint model then re-embeds on its next sync.
func ReadDepthRecord(file string) *DepthRecord {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var r map[string]any
	if json.Unmarshal(b, &r) != nil || !IsDepth(r["depth"]) {
		return nil
	}
	out := &DepthRecord{Depth: Depth(r["depth"].(string)), OCR: r["ocr"] == true, MeaningSpeed: "standard"}
	if r["meaningSpeed"] == "faster" {
		out.MeaningSpeed = "faster"
	}
	for k, to := range map[string]*[]string{"skipTypes": &out.SkipTypes, "skipDirs": &out.SkipDirs} {
		if l, ok := r[k].([]any); ok {
			for _, t := range l {
				if t, ok := t.(string); ok {
					*to = append(*to, t)
				}
			}
		}
	}
	if v, ok := r["embedModel"].(string); ok {
		out.EmbedModel = v
	}
	if v, ok := r["embedEndpoint"].(string); ok {
		out.EmbedEndpoint = v
	}
	if v, ok := r["embedChars"].(float64); ok && v > 0 {
		out.EmbedChars = int(v)
	}
	return out
}

// WriteDepthRecord writes a record, through a temporary file.
func WriteDepthRecord(file string, r DepthRecord) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", file, os.Getpid())
	b, _ := json.Marshal(r)
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// DepthChangeOf is depthChange: nil when the records are the same. A
// change of the endpoint model is a change of what search by meaning
// reads, so it runs the meaning pass over the whole folder even where the
// depth and its speed are unchanged.
func DepthChangeOf(was, now DepthRecord) *DepthChange {
	types := !slices.Equal(was.SkipTypes, now.SkipTypes)
	dirs := !slices.Equal(was.SkipDirs, now.SkipDirs)
	same := was.Depth == now.Depth && was.OCR == now.OCR && was.MeaningSpeed == now.MeaningSpeed && was.EmbedModel == now.EmbedModel && was.EmbedEndpoint == now.EmbedEndpoint && was.EmbedChars == now.EmbedChars
	if same && !types && !dirs {
		return nil
	}
	var leftOut []string
	for _, n := range now.SkipDirs {
		if !slices.Contains(was.SkipDirs, n) {
			leftOut = append(leftOut, n)
		}
	}
	newText := rank(was.Depth) < rank(DepthText) && rank(now.Depth) >= rank(DepthText)
	newOCR := now.OCR && !was.OCR
	// Files of a type now left out lose their text, and those of one no
	// longer left out are read.
	types = types && rank(now.Depth) >= rank(DepthText)
	text := newText || newOCR || types
	_, _, m0 := DepthParts(was.Depth)
	_, _, m1 := DepthParts(now.Depth)
	meaning := m1 != "off" && (slices.Index(MeaningLevels, string(m1)) > slices.Index(MeaningLevels, string(m0)) || was.MeaningSpeed != now.MeaningSpeed || was.EmbedModel != now.EmbedModel || was.EmbedEndpoint != now.EmbedEndpoint || was.EmbedChars != now.EmbedChars || text)
	var parts []string
	if newText || newOCR {
		switch {
		case newText && newOCR:
			parts = append(parts, "text and OCR")
		case newText:
			parts = append(parts, "text")
		default:
			parts = append(parts, "OCR")
		}
	}
	if len(leftOut) > 0 {
		parts = append(parts, "the folders left out")
	}
	if types {
		parts = append(parts, "the file types left out")
	}
	if meaning {
		parts = append(parts, "search by meaning")
	}
	return &DepthChange{Text: text, Meaning: meaning, Label: strings.Join(parts, " and "), LeftOut: leftOut, Lists: same}
}

// ---- omissions.ts, the index's part ----

// DeniedRecord is what a build or sync could not read.
type DeniedRecord struct {
	Folders []string `json:"folders"`
	Files   int      `json:"files"`
	At      string   `json:"at"`
	// More is how many more folders there were than it names.
	More int `json:"more,omitempty"`
}

func (ix *Indexer) deniedFile() string { return filepath.Join(ix.P.IndexBase, "denied.json") }

// ReadDenied is readDenied("kb").
func (ix *Indexer) ReadDenied() *DeniedRecord { return ReadDeniedFile(ix.deniedFile()) }

// ReadDeniedFile reads a denied.json.
func ReadDeniedFile(file string) *DeniedRecord {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var r DeniedRecord
	if json.Unmarshal(b, &r) != nil || r.Folders == nil || (len(r.Folders) == 0 && r.Files == 0) {
		return nil
	}
	return &r
}

// RecordDeniedFile is recordDenied: nothing denied clears it.
func RecordDeniedFile(file string, folders []string, files, more int) {
	if len(folders) == 0 && files == 0 && more == 0 {
		os.Remove(file)
		return
	}
	var uniq []string
	seen := map[string]bool{}
	for _, f := range folders {
		if !seen[f] {
			seen[f] = true
			uniq = append(uniq, f)
		}
	}
	if over := len(uniq) - 200; over > 0 {
		uniq = uniq[:200]
		more += over
	}
	os.MkdirAll(filepath.Dir(file), 0o755)
	b, _ := json.Marshal(DeniedRecord{Folders: uniq, Files: files, At: isoNow(), More: more})
	os.WriteFile(file, b, posixaccess.OwnFile(0o644))
}

// setDenied records the folders of the library that could not be read, by
// their paths in it, and how many more there were.
func (ix *Indexer) setDenied(rels []string, more int) {
	ix.mu.Lock()
	ix.kbDenied, ix.deniedMore, ix.deniedKnown = rels, more, true
	ix.mu.Unlock()
	abs := make([]string, len(rels))
	for i, rel := range rels {
		abs[i] = filepath.Join(ix.P.KBRoot, rel)
	}
	RecordDeniedFile(ix.deniedFile(), abs, 0, more)
}

// deniedNow is the folders the passes so far could not read, by their paths
// in the library, and how many more there were. Before the first pass of a
// start it is what denied.json says.
func (ix *Indexer) deniedNow() (rels []string, more int) {
	ix.mu.Lock()
	rels, more, known := slices.Clone(ix.kbDenied), ix.deniedMore, ix.deniedKnown
	ix.mu.Unlock()
	if known {
		return rels, more
	}
	d := ix.ReadDenied()
	if d == nil {
		return nil, 0
	}
	return ix.inLibrary(d.Folders), d.More
}

// inLibrary is the paths in the library of the folders abs, without those
// outside it.
func (ix *Indexer) inLibrary(abs []string) []string {
	var out []string
	for _, p := range abs {
		rel, err := filepath.Rel(ix.P.KBRoot, p)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		if rel == "." {
			rel = ""
		}
		out = append(out, filepath.ToSlash(rel))
	}
	return out
}

// scannedDenied records the folders a sync's scan could not list. One that it
// can list again and the index has not stays until it is indexed
// (placedDenied), so that no one takes its files for gone meanwhile.
func (ix *Indexer) scannedDenied(s Scan) {
	now := slices.Clone(s.Denied)
	was, _ := ix.deniedNow()
	for _, d := range was {
		if _, listed := s.Latest[d]; listed && !underAny(d, s.Denied) && !exists(filepath.Join(ix.P.GufiIndex, d, "db.db")) {
			now = append(now, d)
		}
	}
	ix.setDenied(now, 0)
}

// placedDenied records what the walk of the folder rel (names) could not
// read, once its index is in place: that is all there is to say of rel and
// what is below it, or of rel's own files where the walk was of it alone.
// What is known of the rest of the library stays.
func (c *jobCtx) placedDenied(rel string, alone bool) {
	if c.ix.deniedTo != nil || c.apart {
		return
	}
	was, more := c.ix.deniedNow()
	if rel == "" && !alone {
		more = 0
	}
	now := slices.DeleteFunc(was, func(d string) bool { return d == rel || !alone && underAny(d, []string{rel}) })
	c.ix.setDenied(append(now, c.ix.inLibrary(c.denied)...), more)
}

var (
	deniedLineRe = gufi.DeniedLine
	errorLineRe  = regexp.MustCompile(`(?i)^Error\b|Could not|cannot|failed`)
)

// DeniedPaths are the absolute paths named in permission errors a tool
// printed, one per line.
func DeniedPaths(stderr string) []string { return gufi.DeniedPaths(stderr) }

// MissingPaths are the absolute paths named in "not there" errors a tool
// printed, one per line.
func MissingPaths(stderr string) []string { return gufi.MissingPaths(stderr) }

// OnlyDenied reports whether a tool's failure was only folders or files it
// may not read.
func OnlyDenied(stderr string) bool {
	var errs, denied int
	for _, l := range strings.Split(stderr, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || !errorLineRe.MatchString(l) {
			continue
		}
		errs++
		if deniedLineRe.MatchString(l) {
			denied++
		}
	}
	return denied > 0 && denied == errs
}

// DeniedReason is the reason for a folder the Studio may not read.
func DeniedReason(folder string) string {
	if runtime.GOOS == "darwin" {
		return "macOS has not allowed ACTIVATE Studio to read " + folder + "; allow it in System Settings, Privacy & Security, Files and Folders (or Full Disk Access)"
	}
	return "permission denied reading " + folder
}

// ---- textCleanup.ts ----

const textCleanMark = ".studio-text-clean"

// ProvenancePrefix is preextract.ts's PROVENANCE_PREFIX.
const ProvenancePrefix = "<!-- extracted by downmark "

// TextCleanNeeded reports whether an index has words that may still start
// with the converter's provenance line.
func TextCleanNeeded(indexRoot string) bool {
	return exists(filepath.Join(indexRoot, "db.db")) && !exists(filepath.Join(indexRoot, textCleanMark))
}

// MarkTextClean records that an index's words are without the line.
func MarkTextClean(indexRoot string) error {
	if !exists(filepath.Join(indexRoot, "db.db")) {
		return nil
	}
	b, _ := json.Marshal(struct {
		ProvenanceStripped bool   `json:"provenanceStripped"`
		At                 string `json:"at"`
	}{true, isoNow()})
	return os.WriteFile(filepath.Join(indexRoot, textCleanMark), append(b, '\n'), 0o644)
}

var cleanSQL = "UPDATE words SET wordf = ltrim(substr(wordf, instr(wordf, char(10)) + 1), char(10)) " +
	"WHERE wordf LIKE '" + strings.ReplaceAll(ProvenancePrefix, "'", "''") + "%' AND instr(wordf, char(10)) > 0"

// CleanIndexedText takes the provenance line off the start of every words
// row under an index root, in place. private is an index other accounts read
// by access lists: the journals are this account's alone.
func CleanIndexedText(indexRoot string, private bool, stop func() bool) (dbs, rows int, err error) {
	var files []string
	stack := []string{indexRoot}
	for len(stack) > 0 {
		dir := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				stack = append(stack, filepath.Join(dir, e.Name()))
			} else if e.Type().IsRegular() && e.Name() == "db.db" {
				files = append(files, filepath.Join(dir, e.Name()))
			}
		}
	}
	for _, f := range files {
		if stop() {
			return dbs, rows, ErrCancelled
		}
		func() {
			opts := "_pragma=busy_timeout(30000)"
			if private {
				// The write lock is taken at once, for PrivateJournal.
				opts += "&" + sqliteuri.Immediate
			}
			db, err := sql.Open("sqlite", sqliteuri.File(f, opts))
			if err != nil {
				return
			}
			defer db.Close()
			var one int
			if db.QueryRow("SELECT 1 FROM sqlite_master WHERE name = 'words'").Scan(&one) != nil {
				return
			}
			tx, err := db.Begin()
			if err != nil {
				return
			}
			defer tx.Rollback()
			unused := func() {}
			if private {
				if unused, err = sqliteuri.PrivateJournal(f); err != nil {
					return
				}
			}
			r, err := tx.Exec(cleanSQL)
			unused()
			if err == nil && tx.Commit() == nil {
				n, _ := r.RowsAffected()
				rows += int(n)
			}
		}()
		dbs++
	}
	return dbs, rows, nil
}

// ---- small things ----

func isoAt(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func containsStr(xs []string, s string) bool { return slices.Contains(xs, s) }
