package libapi

// The GUFI common external database preview (docs/EXTDB-PREVIEW.md):
// with Settings, Feature previews, "GUFI common external database schema"
// on (extdbPreview, EXTDB_PREVIEW=1), a library's next index pass writes
// its external databases in GUFI's common schema, as GUFI main's queries
// read them: ext_ur.db, ext_gr.db, ext_or.db and ext_<uid>_<gid>.db
// beside each db.db, from a spread tree under <its folder>/spread/ext.
// A library written so is recorded in its extdb.json and stays in that
// format, also once the preview is off: nothing is rewritten back, and
// its passes go on writing GUFI's format, so every library stays
// searchable with nothing read again. With the preview off, a library
// with no record is written exactly as before (extdb.LegacyPrefix).
//
// A library built on another system is written so there, by its build or
// by Write now, and keeps its record on that system and in its definition
// (userlibs/extdb.go); the viewer's own are listed here too.
//
// A folder library (the main library, a folder built here, a copy) has
// its text and vectors in its own index tables already (words, gchunks,
// gvec); they are exported to the common schema after each change to its
// index (extdb.ExportTree), with no file read. A bucket library's text
// pass writes the common schema itself (buckettext.go).

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/embed"
	"github.com/parallelworks/activate-studio/server-go/internal/embedendpoint"
	"github.com/parallelworks/activate-studio/server-go/internal/extdb"
	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
	"github.com/parallelworks/activate-studio/server-go/internal/userlibs"
)

// ExtdbIssue is the preview's tracking issue.
const ExtdbIssue = "https://github.com/parallelworks/activate-studio/issues/1048"

// extRecord is a library's extdb.json: the format its external databases
// are written in, and what its last write did.
type extRecord struct {
	// Format is extdb.Prefix once the library is written in GUFI's
	// format; there is no record before.
	Format string `json:"format"`
	// Fsid is its records' extra_info, kept so a later write keys them
	// the same (a computer's name can change).
	Fsid      string `json:"fsid"`
	WrittenAt string `json:"writtenAt,omitempty"`
	Files     int    `json:"files"`
	Shards    int    `json:"shards"`
	// Vectors counts the shards with ext_vectors, Chunks the vectors.
	Vectors int    `json:"vectors"`
	Chunks  int    `json:"chunks,omitempty"`
	Error   string `json:"error,omitempty"`
	// ExtOnly: its text and vectors are kept in its shards alone, the
	// Studio's own tables dropped from its db.db files once written there;
	// Dropped counts the db.db files they were dropped from.
	ExtOnly bool `json:"extOnly,omitempty"`
	Dropped int  `json:"dropped,omitempty"`
	// Kept counts the files whose text stays in the index's own tables
	// (extdb.ExportStats.Left): a file replaced while it was indexed, or,
	// in a write before TextInodes, one whose inode is above 2^63-1.
	Kept int `json:"kept,omitempty"`
	// EmbedModel and EmbedEndpoint name the endpoint model the library's
	// vectors in its shards were made with, and where: a change to either
	// replaces them, so a query of the new model is never compared with
	// passages of the old one.
	EmbedModel    string `json:"embedModel,omitempty"`
	EmbedEndpoint string `json:"embedEndpoint,omitempty"`
	// EmbedChars is the input window the model's vectors were cut at, in
	// characters: the limit its server reports, the one set in Settings,
	// the one a write learned, or the default.
	EmbedChars int `json:"embedChars,omitempty"`
	// TextInodes: its last write keyed records by inode as text, so a
	// file whose inode is above 2^63-1 (a Samba share on macOS) went into
	// its shards like any other. A write before kept such files' text in
	// the index's own tables (Kept); extConvertEarlier writes them once.
	TextInodes bool `json:"textInodes,omitempty"`
	// Writer marks a write running: set as it begins, cleared as it ends
	// or fails. One left where no write runs is a write stopped partway,
	// or one running elsewhere (extWriterState).
	Writer *extWriter `json:"writer,omitempty"`
}

// extWriter is the process writing a library, on which computer, and
// since when.
type extWriter struct {
	Pid   int    `json:"pid"`
	Host  string `json:"host"`
	Since string `json:"since"`
}

// extWrites is the folder libraries' writes: one waiting or running per
// library at a time.
type extWrites struct {
	mu      sync.Mutex
	timers  map[string]*time.Timer
	running map[string]bool
	again   map[string]bool
	// anyway: the next write of the library runs though another may
	// still be running (Write anyway).
	anyway map[string]bool
}

// extDelay is how long a folder library's write waits after a change to
// its index, so a burst of changes makes one write.
var extDelay = 10 * time.Second

// extDir is where a library's preview files are: its record, its spread
// tree and (for a folder library) its export artifact.
func (b *builds) extDir(id string) string {
	if id == libraries.PrimaryID {
		return filepath.Join(b.s.a.Cfg.IndexDir, "extdb")
	}
	return b.s.Reg.BuiltLibraryDir(id)
}

func (b *builds) extRecordFile(id string) string { return filepath.Join(b.extDir(id), "extdb.json") }

// extRecordOf is a library's record; the zero one where it has none.
func (b *builds) extRecordOf(id string) extRecord {
	var rec extRecord
	if raw, err := os.ReadFile(b.extRecordFile(id)); err == nil {
		json.Unmarshal(raw, &rec)
	}
	return rec
}

func (b *builds) saveExtRecord(id string, rec extRecord) error {
	if err := os.MkdirAll(b.extDir(id), 0o755); err != nil {
		return err
	}
	raw, _ := json.MarshalIndent(rec, "", "  ")
	tmp := b.extRecordFile(id) + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, b.extRecordFile(id))
}

// extPreview is the setting.
func (b *builds) extPreview() bool { return b.s.a.Settings.Effective().ExtdbPreview }

// extOn says whether a library's external databases are written in
// GUFI's format: it was written so before, or the preview is on.
func (b *builds) extOn(id string) bool {
	return b.extRecordOf(id).Format == extdb.Prefix || b.extPreview()
}

// endpointEmbedder is the library's embedding endpoint model: its name and
// a client, or "" and nil for the Studio's own model. The endpoint is the
// one set up in Settings, else the deployment's STUDIO_EMBED_* variables; a
// model the endpoint does not serve is no model, as Settings clears one no
// longer offered.
func (b *builds) endpointEmbedder(id string) (string, *embed.OpenAI) {
	name := b.ix().Settings.Built(id).EmbedModel
	if name == "" {
		return "", nil
	}
	store := embedendpoint.Of(b.s.a.Cfg.IndexBase)
	c := store.Resolve()
	if c.BaseURL == "" || !store.Listed(name) {
		return "", nil
	}
	return name, &embed.OpenAI{BaseURL: c.BaseURL, APIKey: c.Key, Model: name}
}

// endpointBase is a client's base URL as a record keeps it.
func endpointBase(c *embed.OpenAI) string {
	if c == nil {
		return ""
	}
	return strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
}

// markExt records that a library is written in GUFI's format, with what
// a write of its shards did.
func (b *builds) markExt(id, fsid string, sh extdb.ShardStats) {
	rec := b.extRecordOf(id)
	first := rec.Format != extdb.Prefix
	rec.Format, rec.WrittenAt, rec.Error, rec.TextInodes = extdb.Prefix, isoNow(), "", true
	if fsid != "" {
		rec.Fsid = fsid
	}
	rec.Files, rec.Shards, rec.Vectors = sh.Files, sh.Shards, sh.Vectors
	if sh.VectorError != "" {
		rec.Error = "its shards keep text without vectors: " + sh.VectorError
	}
	if err := b.saveExtRecord(id, rec); err != nil {
		b.logLib(id, fmt.Sprintf("library %s: recording its GUFI external databases: %s", b.libName(id), err))
	}
	if first {
		b.logLib(id, fmt.Sprintf("library %s: its external databases are now written in GUFI's common schema", b.libName(id)))
	}
}

// extKept records and logs the files an export left in the index's own
// tables (a file replaced while it was indexed).
func (b *builds) extKept(id string, ex extdb.ExportStats) {
	rec := b.extRecordOf(id)
	if rec.Kept == ex.Left && ex.Left == 0 {
		return
	}
	rec.Kept = ex.Left
	if ex.Left > 0 {
		rec.Error = strings.TrimPrefix(rec.Error+"; "+extdb.LeftNote(ex.Left), "; ")
	}
	if err := b.saveExtRecord(id, rec); err != nil {
		b.log(fmt.Sprintf("library %s: recording its GUFI external databases: %s", b.libName(id), err))
	}
	for _, k := range ex.Kept {
		b.log(fmt.Sprintf("library %s: text kept in the index's own tables: %s: %s", b.libName(id), k.Path, k.Why))
	}
	if ex.Left > len(ex.Kept) {
		b.log(fmt.Sprintf("library %s: text kept in the index's own tables: and %d more files", b.libName(id), ex.Left-len(ex.Kept)))
	}
}

// extFailed records a failed write; the library keeps its format.
func (b *builds) extFailed(id string, err error) {
	rec := b.extRecordOf(id)
	rec.Error = truncRunes(err.Error(), 400)
	b.saveExtRecord(id, rec)
	b.logLib(id, fmt.Sprintf("library %s: writing its GUFI external databases: %s", b.libName(id), err))
}

// extLib is a library the preview writes.
type extLib struct {
	ID, Label, Kind   string
	Index, Source     string
	Bucket            *libraries.BucketOf
	Primary, Building bool
}

// extLibraries are the libraries whose external databases the Studio
// writes: the main library where it is indexed here, and each library
// built here (folders, copies, buckets). An index the Studio only reads
// (connected, or on another computer) is not written.
func (b *builds) extLibraries() []extLib {
	var out []extLib
	labels := map[string]string{}
	for _, l := range b.s.Reg.List(b.s.kbLabel(), libraries.ViewerOf("")) {
		labels[l.ID] = l.Label
		if l.Primary && !l.Remote() {
			out = append(out, extLib{ID: l.ID, Label: l.Label, Kind: "folder", Index: l.IndexRoot, Source: l.SourceRoot, Primary: true})
		}
	}
	defs := b.s.Reg.AddedDefs()
	for _, d := range b.s.Reg.EveryOwned() {
		if d.Bucket != nil {
			defs = append(defs, d)
		}
	}
	for _, d := range defs {
		if d.Build == nil {
			continue
		}
		e := extLib{ID: d.ID, Label: d.Label, Kind: "folder", Index: d.IndexRoot, Building: d.Build.State == "building"}
		if l := labels[d.ID]; l != "" {
			e.Label = l
		}
		if e.Label == "" {
			e.Label = d.ID
		}
		if d.SourceRoot != nil {
			e.Source = *d.SourceRoot
		}
		if d.Bucket != nil {
			e.Kind, e.Bucket = "bucket", d.Bucket
		}
		out = append(out, e)
	}
	return out
}

func (b *builds) extLibrary(id string) (extLib, bool) {
	for _, l := range b.extLibraries() {
		if l.ID == id {
			return l, true
		}
	}
	return extLib{}, false
}

// extChanged is told of a change to a library's index: a folder library
// in GUFI's format (or with the preview on) is written again soon.
func (b *builds) extChanged(id string) {
	if b.stopping.Load() || !b.extOn(id) {
		return
	}
	if l, ok := b.extLibrary(id); !ok || l.Kind != "folder" {
		return
	}
	b.extSchedule(id, extDelay)
}

func (b *builds) extSchedule(id string, delay time.Duration) {
	w := &b.ext
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.timers == nil {
		w.timers, w.running, w.again, w.anyway = map[string]*time.Timer{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	}
	if w.running[id] {
		w.again[id] = true
		return
	}
	if t := w.timers[id]; t != nil {
		t.Stop()
	}
	w.timers[id] = time.AfterFunc(delay, func() { b.extRun(id) })
}

// extWriting says whether a library's write waits or runs.
func (b *builds) extWriting(id string) bool {
	w := &b.ext
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.running[id] || w.timers[id] != nil
}

// extMark marks id's record with this process as its writer, or clears
// the mark.
func (b *builds) extMark(id string, on bool) {
	rec := b.extRecordOf(id)
	if on {
		host, _ := os.Hostname()
		rec.Writer = &extWriter{Pid: os.Getpid(), Host: host, Since: isoNow()}
	} else if rec.Writer == nil {
		return
	} else {
		rec.Writer = nil
	}
	if err := b.saveExtRecord(id, rec); err != nil {
		b.logLib(id, fmt.Sprintf("library %s: recording its write in GUFI's format: %s", b.libName(id), err))
	}
}

// markState reads a write's mark where this process runs no write of the
// library: stopped where its process, on this computer, is gone, is no
// Studio, or is this one; otherwise it may still be running, and who says
// by whom. A process on another computer cannot be told from here.
func markState(m *extWriter) (stopped bool, who string) {
	if m == nil {
		return false, ""
	}
	if host, _ := os.Hostname(); m.Host == host && (m.Pid == os.Getpid() || !studioRuns(m.Pid)) {
		return true, ""
	}
	return false, fmt.Sprintf("process %d on %s since %s", m.Pid, m.Host, m.Since)
}

// extStoppedNote is what a library's row says of a write stopped partway.
const extStoppedNote = "Writing stopped partway. Press Write now to finish it."

func (b *builds) extRun(id string) {
	counted := b.begin()
	if counted {
		defer b.runs.Done()
	}
	w := &b.ext
	w.mu.Lock()
	delete(w.timers, id)
	if w.running[id] || !counted {
		w.mu.Unlock()
		return
	}
	w.running[id] = true
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		delete(w.running, id)
		again := w.again[id]
		delete(w.again, id)
		w.mu.Unlock()
		if again {
			b.extSchedule(id, extDelay)
		}
	}()
	l, ok := b.extLibrary(id)
	if !ok {
		return
	}
	// The main library's index jobs swap folders of its tree: its write
	// waits for them.
	if l.Primary && b.ix().Running() {
		w.mu.Lock()
		w.again[id] = true
		w.mu.Unlock()
		return
	}
	unlock := b.lock(id)
	defer unlock()
	w.mu.Lock()
	anyway := w.anyway[id]
	delete(w.anyway, id)
	w.mu.Unlock()
	if _, who := markState(b.extRecordOf(id).Writer); who != "" && !anyway {
		b.logLib(id, fmt.Sprintf("library %s: not written in GUFI's format: a write may still be running (%s); Write anyway in Feature previews writes it", b.libName(id), who))
		return
	}
	b.extMark(id, true)
	var err error
	if l.Kind == "bucket" {
		err = b.extWriteBucket(l)
	} else {
		err = b.extWriteFolder(l)
	}
	// A write the server's stop cut short keeps its mark, as one a crash
	// ended does: the next start says it stopped partway.
	if !b.stopping.Load() {
		b.extMark(id, false)
	}
	if err != nil && !b.stopping.Load() {
		b.extFailed(id, err)
	}
	if l.Kind == "folder" && !b.stopping.Load() {
		b.extTextCheck(l)
	}
}

// extTextCheck looks, after a write in GUFI's format, for documents a
// folder library read whose text its index holds in neither format
// (textNotInIndex): each is named in the index log with why, and
// its card counts them, as a text pass's own check does.
func (b *builds) extTextCheck(l extLib) {
	cache := ""
	if l.Primary {
		cache = filepath.Join(b.s.a.Cfg.IndexDir, "extract")
	} else if d := b.s.Reg.AddedDef(l.ID); d != nil && d.Build != nil {
		cache = d.Build.CacheRoot
	}
	n, list := textNotInIndex(l.Index, cache)
	if n == 0 {
		return
	}
	name := b.libName(l.ID)
	for _, u := range list {
		b.log(fmt.Sprintf("library %s: text: not in the index: %s: %s", name, u.Path, u.Reason))
	}
	if n > len(list) {
		b.log(fmt.Sprintf("library %s: text: and %d more documents read are not in the index", name, n-len(list)))
	}
	b.log(fmt.Sprintf("library %s: %d documents were read, but their text is not in the index; Rebuild puts it back from what was read", name, n))
	if l.Primary {
		return
	}
	b.s.Reg.UpdateBuild(l.ID, func(lb *libraries.LocalBuild) {
		lb.NotIndexed = max(lb.NotIndexed, int64(n))
	})
}

// extEarlierDelay is how long after the Studio starts it looks for
// libraries an earlier Studio converted.
var extEarlierDelay = 30 * time.Second

// extConvertEarlier writes again, at start, each folder library (the main
// library included) that a Studio before v1.219 converted: its record
// names GUFI's format with no extOnly, and its db.db files still hold the
// Studio's words, gchunks, gvec and gvecmodel, so search reads its text
// twice. Each is scheduled as Write now schedules it, with the preview on
// or off, once the indexer is under way: the main library's write runs as
// one of its index jobs, in turn with them, and another library's holds
// its build lock. The write reads its shards back with gufi_query before
// it drops anything, and where that fails keeps both formats and records
// why. A library never converted, a bucket library (no tables to drop),
// one being built (its build's write does it) and one on another system
// (whose conversion there drops them, since v1.218) are left alone.
//
// It also writes, once, each folder library whose last write kept files'
// text in its own tables (Kept) before records were keyed by inode as
// text (TextInodes): files on a Samba share mounted on macOS, whose
// inodes are above 2^63-1. Its records and shards written before keep
// their INTEGER inodes, which search reads as they are; only the folders
// that still hold the Studio's tables are written.
func (b *builds) extConvertEarlier(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(extEarlierDelay):
	}
	for _, l := range b.extLibraries() {
		if b.stopping.Load() || ctx.Err() != nil {
			return
		}
		// A write stopped partway (a restart, a crash) is said. Where it
		// got as far as writing the library in GUFI's format with the
		// Studio's tables still there, it is finished now, as a library an
		// earlier Studio left so is; otherwise Write now finishes it. One
		// that may still be running elsewhere is left to it.
		if b.extWriting(l.ID) {
			// Its mark is this process's own write.
		} else if stopped, who := markState(b.extRecordOf(l.ID).Writer); who != "" {
			b.logLib(l.ID, fmt.Sprintf("library %s: a write in GUFI's format may still be running (%s); it is not written at start", b.libName(l.ID), who))
			continue
		} else if stopped {
			if l.Kind == "folder" && !l.Building && b.extRecordOf(l.ID).Format == extdb.Prefix && hasOwnTables(l.Index) {
				b.logLib(l.ID, fmt.Sprintf("library %s: writing it in GUFI's format stopped partway; finishing it now", b.libName(l.ID)))
				b.extSchedule(l.ID, 0)
			} else {
				b.logLib(l.ID, fmt.Sprintf("library %s: writing it in GUFI's format stopped partway; Write now finishes it", b.libName(l.ID)))
			}
			continue
		}
		if l.Kind != "folder" || l.Building {
			continue
		}
		// One written in GUFI's format by an earlier Studio may have lost
		// text its write could not put: its card says so.
		if b.extRecordOf(l.ID).Format == extdb.Prefix {
			b.extTextCheck(l)
		}
		rec := b.extRecordOf(l.ID)
		// Both artifacts: the Studio went back to a version that writes
		// the earlier one (v1.235 and before) and came forward again. The
		// write folds in what that version read (extdb.FoldEarlier), with
		// no change to wait for. An earlier artifact alone (an update)
		// becomes the artifact at the library's next write.
		dir := b.extDir(l.ID)
		if rec.Format == extdb.Prefix && exists(filepath.Join(dir, extdb.EarlierArtifactFile)) && exists(filepath.Join(dir, extdb.ArtifactFile)) {
			b.logLib(l.ID, fmt.Sprintf("library %s: an earlier Studio wrote it since; taking what it read", b.libName(l.ID)))
			b.extSchedule(l.ID, 0)
			continue
		}
		if rec.Format != extdb.Prefix || !hasOwnTables(l.Index) {
			continue
		}
		switch {
		case !rec.ExtOnly:
			b.logLib(l.ID, fmt.Sprintf("library %s: converted by an earlier Studio, it keeps its text in both formats; writing it in GUFI's format alone", b.libName(l.ID)))
		case rec.Kept > 0 && !rec.TextInodes:
			// Written before inodes were text in GUFI's format: the files
			// whose inode is above 2^63-1 kept their text in the index's
			// own tables, and go into its shards now. Only the folders
			// that hold those tables are written (ExtOnly), once.
			b.logLib(l.ID, fmt.Sprintf("library %s: %d files kept their text in the index's own tables when it was written in GUFI's format; writing them there now that GUFI's format keeps every inode", b.libName(l.ID), rec.Kept))
		default:
			continue
		}
		b.extSchedule(l.ID, 0)
	}
}

// hasOwnTables says whether any db.db of an index holds the Studio's own
// text or vector tables.
func hasOwnTables(tree string) bool {
	found := false
	filepath.WalkDir(tree, func(dir string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if t, err := extdb.StudioTables(filepath.Join(dir, "db.db")); err == nil && len(t) > 0 {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}

// fsidFolder is a file system id as a spread tree folder name.
func fsidFolder(fsid string) string {
	return extdb.FsidFolder(fsid)
}

// routeOf is a file's asset_route by its kind.
func routeOf(name string) string {
	suf := strings.ToLower(filepath.Ext(name))
	switch {
	case extract.TextSuffixes[suf]:
		return "text"
	case extract.ImageSuffixes[suf]:
		return "image"
	}
	return "document"
}

// extWriteFolder writes a folder library's external databases in GUFI's
// format from its own index tables, and then keeps its text and vectors
// in them alone: an export into its artifact, the new records into its
// spread tree, the shards of its folders from there, a gufi_query that
// reads them back, and the Studio's own tables dropped from each db.db
// (words, and gchunks, gvec and gvecmodel where the vectors went into the
// shards). Its first write fills every folder's shards; after that only
// the folders an index update wrote the Studio's tables into again (or
// that have no shards) are written, so a sync costs as much as what it
// changed. The main library's write runs as a job of its index, in turn
// with its syncs, so none swaps a folder of its tree meanwhile; another
// library's holds its lock, as its builds and syncs do.
func (b *builds) extWriteFolder(l extLib) error {
	if !exists(filepath.Join(l.Index, "db.db")) {
		return nil
	}
	if l.Primary {
		if b.ix().FollowsFiles() {
			return fmt.Errorf("the main library's index takes its folders' permissions, which GUFI's common format does not carry yet")
		}
		return b.ix().RunOtherJob(b.ctx, index.KindExtdb, "Writing GUFI's format", func(log func(string)) error {
			return b.extWriteFolderNow(l)
		})
	}
	return b.extWriteFolderNow(l)
}

// ownFolder is a folder of an index whose db.db holds the Studio's own
// text or vector tables, with the file it was when found.
type ownFolder struct {
	tables map[string]bool
	file   os.FileInfo
}

// ownFolders are the folders of an index whose db.db holds the Studio's
// own tables, by path.
func ownFolders(tree string) (map[string]ownFolder, error) {
	out := map[string]ownFolder{}
	err := filepath.WalkDir(tree, func(dir string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		dbFile := filepath.Join(dir, "db.db")
		st, err := os.Stat(dbFile)
		if err != nil {
			return nil
		}
		t, err := extdb.StudioTables(dbFile)
		if err != nil {
			return fmt.Errorf("%s: %w", dbFile, err)
		}
		if len(t) > 0 {
			out[dir] = ownFolder{t, st}
		}
		return nil
	})
	return out, err
}

// hasShard says whether a folder holds a shard in GUFI's format.
func hasShard(dir string) bool {
	pat := extdb.ShardPattern(extdb.Prefix)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if pat.MatchString(e.Name()) {
			return true
		}
	}
	return false
}

// extWriteStep is called as extWriteFolderNow passes a step: "listed"
// once the folders with the Studio's own tables are listed, "exported"
// once their text is in the artifact, "filled" once its shards are in
// place. Tests change what goes on between them.
var extWriteStep = func(step string) {}

func (b *builds) extWriteFolderNow(l extLib) error {
	// One write of an index at a time, a Studio's or studio-remote's: a
	// second says who holds it, and removes nothing of the first's.
	lock, err := extdb.LockTree(l.Index)
	if err != nil {
		return err
	}
	defer lock.Unlock()
	if lock.Missing != "" {
		b.logLib(l.ID, fmt.Sprintf("library %s: %s", b.libName(l.ID), lock.Missing))
	}
	rec := b.extRecordOf(l.ID)
	fsid := rec.Fsid
	if fsid == "" {
		src := l.Source
		if src == "" {
			src = l.Index
		}
		fsid = extdb.Fsid(src)
	}
	dir := b.extDir(l.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	owns, err := ownFolders(l.Index)
	if err != nil {
		return err
	}
	extWriteStep("listed")
	artifact := filepath.Join(dir, extdb.ArtifactFile)
	spread := extdb.Spread{Top: filepath.Join(dir, "spread"), Prefix: extdb.Prefix, Fsid: fsidFolder(fsid), Alone: true}
	// The artifact an earlier Studio wrote (an update, or a step back to
	// one and forward again) is folded into this one first.
	earlier := filepath.Join(dir, extdb.EarlierArtifactFile)
	fold, err := extdb.FoldEarlier(artifact, earlier, extdb.Prefix, l.Index)
	if err != nil {
		return err
	}
	if fold.Taken > 0 || fold.Dropped > 0 {
		b.logLib(l.ID, fmt.Sprintf("library %s: an earlier Studio wrote it since; %d files' text taken from what it read, %d no longer listed dropped", b.libName(l.ID), fold.Taken, fold.Dropped))
	}
	// The library's embedding model: the endpoint's when one is chosen, the
	// Studio's own otherwise. Its vectors are made in the artifact, so they
	// go into the shards with the text; the index's own tables hold only
	// the Studio's model.
	model, client := b.endpointEmbedder(l.ID)
	base := endpointBase(client)
	wantModel, wantBase, wantChars := "", "", 0
	windowFile := filepath.Join(b.s.a.Cfg.IndexBase, embed.WindowFile)
	if client != nil && extVectors() {
		wantModel, wantBase = model, base
		// The window the model reads: the limit its server reports, the one
		// set in Settings, the one a write learned, or the default.
		cfg := embedendpoint.Of(b.s.a.Cfg.IndexBase).Resolve()
		learned := embed.ReadWindow(windowFile, base, model)
		win, why := embed.ResolveEndpointWindow(b.ctx, client, cfg.MaxChars, learned)
		wantChars = win.Cap
		b.logLib(l.ID, fmt.Sprintf("library %s: %s reads at most %d characters (%s)", b.libName(l.ID), model, win.Cap, why))
	}
	changed := rec.EmbedModel != wantModel || rec.EmbedEndpoint != wantBase
	// The old model's vectors go only after the new ones are in: a switch
	// whose endpoint call fails keeps them, and the search with them. The
	// same model at another endpoint keeps its rows: they are re-embedded
	// in place, since the new endpoint answers different vectors.
	prev := rec.EmbedModel
	sameName := wantModel != "" && prev == wantModel && rec.EmbedEndpoint != wantBase
	ex, err := extdb.ExportTree(b.ctx, l.Index, artifact, extdb.ExportOptions{Fsid: fsid, Route: routeOf, Stop: b.stopping.Load, Vectors: extVectors()})
	if err != nil {
		return err
	}
	extWriteStep("exported")
	if wantModel != "" {
		e := extdb.Embedder{Endpoint: client, ModelName: model, MaxChars: wantChars, Force: sameName, WindowFile: windowFile}
		st, err := e.EmbedArtifact(b.ctx, artifact)
		if err != nil {
			return fmt.Errorf("the embedding endpoint %s (%s): %w", client.BaseURL, model, err)
		}
		if st.Window > 0 {
			wantChars = st.Window
		}
	}
	// The endpoint's vectors of files the export passed by are new in the
	// artifact too, so they are loaded as well, as is what the earlier
	// artifact gave.
	since := ex.Since
	if fold.Load > 0 {
		since = min(since, fold.Since)
	}
	// Loaded always: the tree records what it may lack (a write stopped
	// partway), and a load with nothing to put writes nothing.
	ls, err := extdb.LoadSpreadSince(spread, artifact, since)
	if ls.Note != "" {
		b.logLib(l.ID, fmt.Sprintf("library %s: %s", b.libName(l.ID), ls.Note))
	}
	if err != nil {
		return err
	}
	// Before the shards are written, so the folders they are written from
	// no longer hold the old model's rows.
	if changed && prev != "" && prev != wantModel {
		if _, err := extdb.DropModelVectors(b.ctx, artifact, spread, prev); err != nil {
			return fmt.Errorf("removing the vectors of %s: %w", prev, err)
		}
	}
	opts := b.shardOptions()
	// A model change leaves vectors to remove from every folder's shards,
	// not only the folders an index pass wrote to.
	if rec.ExtOnly && !changed {
		opts.Only = func(d string) bool {
			_, own := owns[d]
			return own || !hasShard(d)
		}
	}
	// Shards already in place (a write stopped partway, a write again) are
	// kept where each is proven whole and what would be written now; the
	// vectors of another model are not compared, so a change writes all.
	opts.Keep = !changed
	sh, err := extdb.FillShardsWith(spread, l.Index, fsid, opts)
	if err != nil {
		return err
	}
	extWriteStep("filled")
	if sh.Reused > 0 {
		b.logLib(l.ID, fmt.Sprintf("library %s: %d of its %d shards were already in place, whole and as they would be written; kept", b.libName(l.ID), sh.Reused, sh.Shards))
	}
	// Its records are in the artifact, the spread tree and the shards.
	if err := extdb.RemoveEarlier(earlier); err != nil {
		return err
	}
	b.markExt(l.ID, fsid, sh)
	b.extKept(l.ID, ex)
	if rec = b.extRecordOf(l.ID); rec.EmbedModel != wantModel || rec.EmbedEndpoint != wantBase || rec.EmbedChars != wantChars {
		rec.EmbedModel, rec.EmbedEndpoint, rec.EmbedChars = wantModel, wantBase, wantChars
		if err := b.saveExtRecord(l.ID, rec); err != nil {
			b.logLib(l.ID, fmt.Sprintf("library %s: recording its embedding model: %s", b.libName(l.ID), err))
		}
	}
	defer func() {
		// Search and the library's map read the shards the write just made:
		// the capabilities are refreshed here, not by a probe that lands
		// after the next search has gone out without vectors (as a build's
		// and a bucket text pass's are).
		b.s.Reg.StaleProbe(l.Index)
		b.s.Reg.Probe(b.ctx, l.Index)
		search.InvalidateDbList()
	}()
	if len(owns) == 0 || b.stopping.Load() {
		return nil
	}
	// gufi_query here must read what search will ask of the shards before
	// the Studio's tables go.
	query := filepath.Join(b.s.a.Cfg.GufiBin, "gufi_query")
	got, err := extdb.ReadBack(b.ctx, query, l.Index, 0, sh.Vectors > 0)
	if err != nil {
		return fmt.Errorf("its text stays in the Studio's tables too: gufi_query in %s cannot read GUFI's common external databases: %s", b.s.a.Cfg.GufiBin, err)
	}
	if got.Files != sh.Files || (sh.Files > 0 && got.Chunks == 0) || (sh.Vectors > 0 && got.Vectors == 0) {
		return fmt.Errorf("its text stays in the Studio's tables too: gufi_query in %s read %d of the %d files in its shards", b.s.a.Cfg.GufiBin, got.Files, sh.Files)
	}
	drop := []string{"words"}
	vectorsMoved := opts.GufiSqlite3 != "" && sh.VectorError == ""
	if vectorsMoved {
		drop = append(drop, "gvec", "gvecmodel", "gchunks", "studio_vectors")
	}
	// A folder with text its shards do not hold keeps its tables.
	dirs := make([]string, 0, len(owns))
	for d := range owns {
		dirs = append(dirs, d)
	}
	keep, held, unread := extdb.Droppable(l.Index, dirs, ex)
	for d, why := range held {
		b.log(fmt.Sprintf("library %s: %s keeps its text in the index's own tables: %s", b.libName(l.ID), orStr(extdb.IndexRel(l.Index, d), "its top folder"), why))
	}
	// Folders listed before the export but not read in it (unreadable
	// for a moment): their text is not in the artifact, so they keep it.
	if len(unread) > 0 {
		sort.Strings(unread)
		first := orStr(extdb.IndexRel(l.Index, unread[0]), "its top folder")
		if len(unread) == 1 {
			b.logLib(l.ID, fmt.Sprintf("library %s: 1 folder keeps its text in the index's own tables: the write could not read it (%s); the next write moves it", b.libName(l.ID), first))
		} else {
			b.logLib(l.ID, fmt.Sprintf("library %s: %d folders keep their text in the index's own tables: the write could not read them (the first: %s); the next write moves it", b.libName(l.ID), len(unread), first))
		}
	}
	// A db.db replaced since it was read (a sync that swapped its folder)
	// holds text not written to the shards yet: it is left for the next
	// write.
	var dbs []string
	vecs := false
	for _, d := range keep {
		o := owns[d]
		dbFile := filepath.Join(d, "db.db")
		if st, err := os.Stat(dbFile); err != nil || !os.SameFile(st, o.file) {
			continue
		}
		dbs = append(dbs, dbFile)
		vecs = vecs || o.tables["gvec"]
	}
	sort.Strings(dbs)
	n, busy, derr := extdb.DropStudioTables(b.ctx, opts.GufiSqlite3, dbs, drop)
	if len(busy) > 0 {
		b.logLib(l.ID, fmt.Sprintf("library %s: %s (the first: %s)", b.libName(l.ID), extdb.BusyNote(len(busy)), orStr(extdb.IndexRel(l.Index, filepath.Dir(busy[0])), "its top folder")))
	}
	rec = b.extRecordOf(l.ID)
	rec.ExtOnly = true
	rec.Dropped += n
	if derr != nil {
		rec.Error = truncRunes("dropping the Studio's own tables: "+derr.Error(), 400)
	}
	if err := b.saveExtRecord(l.ID, rec); err != nil {
		b.logLib(l.ID, fmt.Sprintf("library %s: recording its GUFI external databases: %s", b.libName(l.ID), err))
	}
	if derr != nil {
		return fmt.Errorf("dropping the Studio's own tables: %w", derr)
	}
	// Its map is made from the shards' vectors now.
	if vecs && vectorsMoved {
		b.s.Reg.ScheduleMap(l.ID, 5*time.Second)
	}
	return nil
}

// extWriteBucket writes a bucket library's external databases in GUFI's
// format from its text read before: its spread tree and records move to
// GUFI's names and its fsid, its chunks get vectors, and its shards are
// written again. Nothing is read from the bucket.
func (b *builds) extWriteBucket(l extLib) error {
	if l.Bucket == nil || !exists(filepath.Join(l.Index, "db.db")) {
		return nil
	}
	sh, err := b.refillShards(l.ID, l.Bucket, l.Index)
	if err != nil {
		return err
	}
	// A library whose text was never read has nothing to move, and is in
	// GUFI's format from its first text pass.
	if l.Bucket.Fsid == "" {
		b.markExt(l.ID, "", sh)
	}
	// Search and the library's map read the shards the write just made: the
	// capabilities are refreshed here, not by a probe that lands after the
	// next search has gone out without vectors.
	b.s.Reg.StaleProbe(l.Index)
	b.s.Reg.Probe(b.ctx, l.Index)
	search.InvalidateDbList()
	return nil
}

// ---- routes ----

// extdbLibrary is one library in GET /api/extdb.
type extdbLibrary struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Kind is folder, bucket, or remote (built on another system, Host).
	Kind string `json:"kind"`
	Host string `json:"host,omitempty"`
	// Index is its GUFI index (gufi_query's tree), Spread its spread
	// tree's top, ExtTree the ext prefix's folder of it, and Artifact the
	// file its records are kept in.
	Index    string `json:"index"`
	Spread   string `json:"spread"`
	ExtTree  string `json:"extTree"`
	Artifact string `json:"artifact"`
	// Format is "ext" once written in GUFI's format, else "studio".
	Format    string `json:"format"`
	Fsid      string `json:"fsid,omitempty"`
	WrittenAt string `json:"writtenAt,omitempty"`
	Files     int    `json:"files"`
	Shards    int    `json:"shards"`
	Vectors   int    `json:"vectors"`
	Writing   bool   `json:"writing"`
	// Building: a library being built, here or on another system, whose
	// build writes its format; the page follows it until it is done.
	Building bool   `json:"building,omitempty"`
	Error    string `json:"error,omitempty"`
	// ExtOnly: its text (and, where they were moved, its vectors) are in
	// its shards alone, the Studio's own tables dropped from its index.
	ExtOnly bool `json:"extOnly,omitempty"`
	// Kept counts the files whose text stays in its index's own tables.
	Kept int `json:"kept,omitempty"`
	// Stopped: a write stopped partway (extStoppedNote). Running: a write
	// that may still be running elsewhere, by whom; Write now waits for
	// it, and Write anyway does not.
	Stopped string `json:"stopped,omitempty"`
	Running string `json:"running,omitempty"`
}

// extdbStatus is GET /api/extdb: where each library's GUFI index and
// spread tree are, and whether it is written in GUFI's format yet. Only
// the Studio's administrators see it.
func (s *Service) extdbStatus(w http.ResponseWriter, r *http.Request) error {
	if ok, why := mainlib.AdminRequest(s.a, r); !ok {
		return apierr.New(403, "%s", orStr(why, "Only the Studio's administrators see this."))
	}
	b := s.builds
	libs := []extdbLibrary{}
	for _, l := range b.extLibraries() {
		rec := b.extRecordOf(l.ID)
		dir := b.extDir(l.ID)
		e := extdbLibrary{ID: l.ID, Label: l.Label, Kind: l.Kind, Index: l.Index, Spread: filepath.Join(dir, "spread"),
			ExtTree: filepath.Join(dir, "spread", extdb.Prefix), Format: extdb.LegacyPrefix, Writing: b.extWriting(l.ID) || b.texts.isReading(l.ID),
			Building: l.Building}
		e.Artifact = filepath.Join(dir, extdb.ArtifactFile)
		if l.Kind == "bucket" {
			e.Artifact, _ = s.bucketTextPaths(l.ID)
		}
		if rec.Format == extdb.Prefix {
			e.Format, e.Fsid, e.WrittenAt, e.Files, e.Shards, e.Vectors, e.Error = rec.Format, rec.Fsid, rec.WrittenAt, rec.Files, rec.Shards, rec.Vectors, rec.Error
			e.ExtOnly, e.Kept = rec.ExtOnly, rec.Kept
		} else if rec.Error != "" {
			e.Error = rec.Error
		}
		if !e.Writing {
			if stopped, who := markState(rec.Writer); stopped {
				e.Stopped = extStoppedNote
			} else {
				e.Running = who
			}
		}
		libs = append(libs, e)
	}
	for _, x := range userlibs.Of(s.a).ExtRemotes(r) {
		e := extdbLibrary{ID: x.ID, Label: x.Label, Kind: "remote", Host: x.Host, Index: x.Index, Spread: path.Join(x.Dir, "spread"),
			ExtTree: path.Join(x.Dir, "spread", extdb.Prefix), Artifact: path.Join(x.Dir, extdb.ArtifactFile), Format: extdb.LegacyPrefix,
			Writing: x.Writing, Building: x.Building}
		if x.Ext != nil {
			if x.Ext.Format == extdb.Prefix {
				e.Format, e.Fsid, e.WrittenAt, e.Files, e.Shards, e.Vectors = x.Ext.Format, x.Ext.Fsid, x.Ext.WrittenAt, x.Ext.Files, x.Ext.Shards, x.Ext.Vectors
				// Its build drops the Studio's tables once it is converted.
				e.ExtOnly = true
			}
			e.Error = x.Ext.Why
		}
		libs = append(libs, e)
	}
	return writeJSON(w, map[string]any{
		"preview":   b.extPreview(),
		"gufiBin":   s.a.Cfg.GufiBin,
		"issue":     ExtdbIssue,
		"vectorsOn": extVectors(),
		"libraries": libs,
	})
}

// extdbWrite is POST /api/extdb/{id}/write: write a library's external
// databases in GUFI's format now, from what its index already holds.
func (s *Service) extdbWrite(w http.ResponseWriter, r *http.Request) error {
	if ok, why := mainlib.AdminRequest(s.a, r); !ok {
		return apierr.New(403, "%s", orStr(why, "Only the Studio's administrators change this."))
	}
	b := s.builds
	id := r.PathValue("id")
	l, ok := b.extLibrary(id)
	if !ok {
		// One of the viewer's libraries built on another system: written
		// there, as them.
		if u := userlibs.Of(s.a); u.HasExtRemote(r, id) {
			if err := u.ConvertRemote(r, id); err != nil {
				return err
			}
			return writeJSON(w, map[string]any{"writing": true})
		}
		return apierr.New(404, "no library %s is written here", id)
	}
	if !b.extOn(id) {
		return apierr.New(409, "Turn on the GUFI common external database preview first.")
	}
	if l.Building {
		return apierr.New(409, "%s is being built; it is written when its build ends.", l.Label)
	}
	// Write anyway: {"anyway": true} writes it though another write may
	// still be running.
	var body struct {
		Anyway bool `json:"anyway"`
	}
	json.NewDecoder(io.LimitReader(r.Body, 1<<10)).Decode(&body)
	if !b.extWriting(id) {
		if _, who := markState(b.extRecordOf(id).Writer); who != "" && !body.Anyway {
			return apierr.New(409, "Writing may still be running: %s. Write anyway starts a second write; two at once can damage the index.", who)
		}
	}
	if body.Anyway {
		x := &b.ext
		x.mu.Lock()
		if x.anyway == nil {
			x.anyway = map[string]bool{}
		}
		x.anyway[id] = true
		x.mu.Unlock()
	}
	b.extSchedule(id, 0)
	return writeJSON(w, map[string]any{"writing": true})
}

func orStr(s, d string) string {
	if s != "" {
		return s
	}
	return d
}

func writeJSON(w http.ResponseWriter, v any) error {
	apierr.JSON(w, 200, v)
	return nil
}
