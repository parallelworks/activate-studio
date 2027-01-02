package libraries

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/dataless"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/settings"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// PrimaryID names the main folder's library.
const PrimaryID = "kb"

var idRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

const (
	probeTTL   = 300 * time.Second
	probeRetry = 30 * time.Second
	exactTTL   = 60 * time.Minute
)

// KnownCaps is what a tree was last found to support (library-caps.json).
type KnownCaps struct {
	Caps     Caps          `json:"caps"`
	ProbedAt string        `json:"probedAt"`
	Stale    bool          `json:"stale"`
	Error    string        `json:"error,omitempty"`
	Format   *FormatRecord `json:"format,omitempty"`
	ExactAt  string        `json:"exactAt,omitempty"`
}

// Options wire a Registry.
type Options struct {
	KBRoot      string
	IndexBase   string
	IndexDir    string // INDEX_DIR, where the main index's mark is; IndexBase where ""
	GufiIndex   string // the main folder's index
	GufiBin     string
	AuthEnabled bool
	Getenv      func(string) string
	// Runner runs the probes' GUFI commands on this host.
	Runner   *gufi.Runner
	Settings IndexSettings
	Users    *Users
	// SSHSite makes a site of an ssh library (remote.SSHSite).
	SSHSite SiteFn
	// ReachedLabel is user@host as ssh reaches a site, once known ("" until
	// then); Learn finds it in the background. Both may be nil.
	ReachedLabel func(site string) string
	Learn        func(site string)
	// MainDefault is the main library's name with no name saved for it
	// (KB_LABEL, else the name for the Studio's mode); nil for the latter.
	MainDefault func() string
	// FoldersOn is whether the shared library follows its folders'
	// permissions, or it is not known whether it does (app.FolderGateOn);
	// nil for neither.
	FoldersOn func() bool
	Log       *slog.Logger
}

func (r *Registry) foldersOn() bool { return r.o.FoldersOn != nil && r.o.FoldersOn() }

// Registry is the library list and what each tree supports.
type Registry struct {
	o Options

	mu         sync.Mutex
	added      []Def
	addedStamp string
	// addedErr is what the last read of libraries.json found wrong with
	// it: a list made from that read is saved only once the file has made
	// way for it (internal/unread's MakeWay).
	addedErr   error
	owned      map[string]ownedList // by the owner's folder
	ownedHash  map[string]string    // an owned library's id to that folder
	known      map[string]KnownCaps
	knownKeys  []string
	knownStamp string
	probeCache map[string]probeEntry
	probing    map[string]*probeCall
	generation map[string]int
	counting   map[string]bool

	// The probes and counts that run in the background, which write
	// library-caps.json: Close waits for them.
	bgMu     sync.Mutex
	bg       sync.WaitGroup
	bgClosed bool
	bgCtx    context.Context
	bgCancel context.CancelFunc

	removedHooks  []func(id string)
	progressOf    func(id string) *BuildProgress
	copyRunning   func(id string) (bool, *string)
	bucketListing func(id string) bool
	bucketReading func(id string) bool
	bucketWrites  func(d Def) (bool, string)
	mapSchedule   func(id string, delay time.Duration)
	names         namesStore
	sharedOutFn   func(owner, id string) bool
	sharingFn     func(owner, id string) Sharing
	searches      lastSearches
}

// SetMapScheduler sets what makes a library's semantic map again after a
// delay (semanticMap.ts's scheduleSemanticMapRebuild), for the maps track.
func (r *Registry) SetMapScheduler(fn func(id string, delay time.Duration)) {
	r.mu.Lock()
	r.mapSchedule = fn
	r.mu.Unlock()
}

// ScheduleMap asks for a library's map to be made again after delay; a
// no-op until the maps track sets the scheduler.
func (r *Registry) ScheduleMap(id string, delay time.Duration) {
	r.mu.Lock()
	fn := r.mapSchedule
	r.mu.Unlock()
	if fn != nil {
		fn(id, delay)
	}
}

type probeEntry struct {
	caps Caps
	at   time.Time
}

type probeCall struct {
	done chan struct{}
	gen  int // the tree's generation as it began
	caps Caps
	err  error
}

// New makes the registry.
func New(o Options) *Registry {
	if o.Getenv == nil {
		o.Getenv = os.Getenv
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.Settings == nil {
		o.Settings = NewFileIndexSettings(o.IndexBase)
	}
	if o.Users == nil {
		o.Users = &Users{IndexBase: o.IndexBase, AuthEnabled: o.AuthEnabled}
	}
	bgCtx, bgCancel := context.WithCancel(context.Background())
	return &Registry{o: o, probeCache: map[string]probeEntry{}, probing: map[string]*probeCall{},
		generation: map[string]int{}, counting: map[string]bool{}, progressOf: func(string) *BuildProgress { return nil },
		copyRunning: func(string) (bool, *string) { return false, nil }, bgCtx: bgCtx, bgCancel: bgCancel}
}

// background runs fn in its own goroutine as work Close waits for; false,
// and fn does not run, once the registry is closed.
func (r *Registry) background(fn func()) bool {
	r.bgMu.Lock()
	defer r.bgMu.Unlock()
	if r.bgClosed {
		return false
	}
	r.bg.Add(1)
	go func() {
		defer r.bg.Done()
		fn()
	}()
	return true
}

// StopBackground is Close's first half: no probe or count starts in the
// background any more, and the counts running end.
func (r *Registry) StopBackground() {
	r.bgMu.Lock()
	r.bgClosed = true
	r.bgMu.Unlock()
	r.bgCancel()
}

// Close is the server's stop: no probe or count starts in the background
// any more, the counts running end, and it waits up to d for the probes
// and counts to finish writing. False when some still ran at d.
func (r *Registry) Close(d time.Duration) bool {
	r.StopBackground()
	done := make(chan struct{})
	go func() {
		r.bg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

// Users is the user library store.
func (r *Registry) Users() *Users { return r.o.Users }

// Settings is the index settings the registry reads.
func (r *Registry) Settings() IndexSettings { return r.o.Settings }

// BuiltLibraryDir is builtLibraryDir: where a built library keeps its
// files, in its owner's own folder for a person's bucket library.
func (r *Registry) BuiltLibraryDir(id string) string {
	if ownedRe.MatchString(id) {
		r.mu.Lock()
		hash := r.hashOfLocked(id)
		r.mu.Unlock()
		if hash != "" {
			return filepath.Join(r.o.IndexBase, "users", hash, "buckets", id)
		}
	}
	return filepath.Join(r.o.IndexBase, "libraries", id)
}

func (r *Registry) file() string     { return filepath.Join(r.o.IndexBase, "libraries.json") }
func (r *Registry) capsFile() string { return filepath.Join(r.o.IndexBase, "library-caps.json") }

func (r *Registry) gufiInstalled() bool {
	return config.HasTool(r.o.GufiBin, "gufi_query")
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func abs(p string) string {
	a, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return a
}

// ---- library-caps.json ----

func (r *Registry) knownLocked() map[string]KnownCaps {
	st := fileStamp(r.capsFile())
	if r.known != nil && st == r.knownStamp {
		return r.known
	}
	r.knownStamp = st
	r.known, r.knownKeys = map[string]KnownCaps{}, nil
	b, err := os.ReadFile(r.capsFile())
	if err != nil {
		return r.known
	}
	var raw orderedObject
	if json.Unmarshal(b, &raw) != nil {
		return r.known
	}
	for _, root := range raw.keys {
		var rec struct {
			Caps *struct {
				Index    *bool `json:"index"`
				FullText any   `json:"fullText"`
				Vectors  any   `json:"vectors"`
				ExtVec   any   `json:"extVectors"`
				ExtText  any   `json:"extText"`
				Legacy   any   `json:"extLegacy"`
				TextOnly any   `json:"extTextOnly"`
				VecOnly  any   `json:"extVectorsOnly"`
			} `json:"caps"`
			ProbedAt any           `json:"probedAt"`
			Stale    any           `json:"stale"`
			Error    any           `json:"error"`
			ExactAt  any           `json:"exactAt"`
			Format   *FormatRecord `json:"format"`
		}
		if json.Unmarshal(raw.vals[root], &rec) != nil || rec.Caps == nil || rec.Caps.Index == nil {
			continue
		}
		k := KnownCaps{Caps: Caps{Index: *rec.Caps.Index, FullText: jsTruthy(rec.Caps.FullText), Vectors: jsTruthy(rec.Caps.Vectors), ExtVectors: jsTruthy(rec.Caps.ExtVec),
			ExtText: jsTruthy(rec.Caps.ExtText), ExtLegacy: jsTruthy(rec.Caps.Legacy), ExtTextOnly: jsTruthy(rec.Caps.TextOnly), ExtVectorsOnly: jsTruthy(rec.Caps.VecOnly)},
			ProbedAt: jsString(rec.ProbedAt), Stale: jsTruthy(rec.Stale), Format: validFormat(rec.Format)}
		if jsTruthy(rec.Error) {
			k.Error = jsString(rec.Error)
		}
		if jsTruthy(rec.ExactAt) {
			k.ExactAt = jsString(rec.ExactAt)
		}
		if k.Format != nil && k.Format.RolledUp != nil {
			k.Format.RolledUp = ptr(*k.Format.RolledUp)
		}
		r.known[root] = k
		r.knownKeys = append(r.knownKeys, root)
	}
	return r.known
}

func jsTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x != ""
	}
	return true
}

func jsString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func (r *Registry) setKnownLocked(root string, k KnownCaps) {
	r.knownLocked()
	if _, ok := r.known[root]; !ok {
		r.knownKeys = append(r.knownKeys, root)
	}
	r.known[root] = k
}

func (r *Registry) saveKnownLocked() {
	var b strings.Builder
	b.WriteString("{")
	for i, root := range r.knownKeys {
		k, ok := r.known[root]
		if !ok {
			continue
		}
		if i > 0 {
			b.WriteString(",")
		}
		kj, _ := marshalJS(root, "")
		v, _ := marshalJS(k, " ")
		b.WriteString("\n " + string(kj) + ": " + strings.ReplaceAll(string(v), "\n", "\n "))
	}
	if len(r.knownKeys) > 0 {
		b.WriteString("\n")
	}
	b.WriteString("}")
	os.MkdirAll(filepath.Dir(r.capsFile()), 0o755)
	if err := writeAtomic(r.capsFile(), []byte(b.String())); err != nil {
		r.o.Log.Warn("library capabilities not saved: " + err.Error())
		return
	}
	r.knownStamp = fileStamp(r.capsFile())
}

// Known is knownCaps: what a tree was last found to support; nil if never probed.
func (r *Registry) Known(indexRoot string) *KnownCaps {
	r.mu.Lock()
	defer r.mu.Unlock()
	if k, ok := r.knownLocked()[abs(indexRoot)]; ok {
		return &k
	}
	return nil
}

// SetKnownForTests is setKnownCapsForTests.
func (r *Registry) SetKnownForTests(indexRoot string, caps Caps, exact bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	at := nowISO()
	k := KnownCaps{Caps: caps, ProbedAt: at}
	if exact {
		k.ExactAt = at
	}
	r.setKnownLocked(abs(indexRoot), k)
}

func nowISO() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

// Lacks is lacks: whether a library is known to hold no words or vectors.
func (r *Registry) Lacks(l Library, what string) bool {
	has := l.Caps.FullText
	if what == "vectors" {
		// Vectors in its external databases (ext_vectors) are searched too.
		has = l.Caps.Vectors || l.Caps.ExtVectors
	}
	if has {
		return false
	}
	if l.Remote() {
		// Not counted yet: what it holds is not known.
		if l.ExtCounting {
			return false
		}
		return !(what == "vectors" && l.VectorsUnknown)
	}
	k := r.Known(l.IndexRoot)
	if k == nil || k.ExactAt == "" || k.Stale {
		return false
	}
	if what == "vectors" {
		return !k.Caps.Vectors && !k.Caps.ExtVectors
	}
	return !k.Caps.FullText
}

// LacksOwnVectors says whether a library is known to have none of the
// Studio's own vectors (gvec), wherever else it may have some.
func (r *Registry) LacksOwnVectors(l Library) bool {
	if l.Caps.Vectors {
		return false
	}
	if l.Remote() {
		return !l.VectorsUnknown && !l.ExtCounting
	}
	k := r.Known(l.IndexRoot)
	if k == nil || k.ExactAt == "" || k.Stale {
		return false
	}
	return !k.Caps.Vectors
}

// capsOf is the capabilities a listing shows: a fresh probe, else the
// record, else fallback; a probe runs in the background where none is fresh.
func (r *Registry) capsOf(a string, fallback func() Caps) Caps {
	index := exists(filepath.Join(a, "db.db"))
	r.mu.Lock()
	fresh, hasFresh := r.probeCache[a]
	if hasFresh && time.Since(fresh.at) < probeTTL {
		r.mu.Unlock()
		c := fresh.caps
		c.Index = index
		return c
	}
	k, hasKnown := r.knownLocked()[a]
	r.mu.Unlock()
	if r.gufiInstalled() && index {
		r.background(func() { r.Probe(context.Background(), a) })
	}
	var c Caps
	switch {
	case hasKnown:
		c = k.Caps
	case hasFresh:
		c = fresh.caps
	default:
		c = fallback()
	}
	c.Index = index
	return c
}

// ---- probing ----

func (r *Registry) sqlite(ctx context.Context, script string) (string, error) {
	t0 := time.Now()
	res, err := r.o.Runner.Run(ctx, gufi.Command{Tool: gufi.ToolSQLite3, Stdin: []byte(script), Timeout: 10 * time.Second})
	note(ctx, []string{filepath.Join(r.o.GufiBin, "gufi_sqlite3")}, gufitrace.Run{Start: t0, Engine: "gufi_sqlite3", Script: &script, Hide: true, Source: "libraries"}, res, err)
	if err != nil && len(res.Stdout) == 0 {
		return "", err
	}
	if err == nil && res.ExitCode != 0 && len(res.Stdout) == 0 {
		return "", fmt.Errorf("gufi_sqlite3 exited %d: %s", res.ExitCode, firstLineOf(res.Stderr))
	}
	return string(res.Stdout), nil
}

func firstLineOf(s string) string { return strings.SplitN(strings.TrimSpace(s), "\n", 2)[0] }

// note records a finished local run in the trace and the log.
func note(ctx context.Context, argv []string, o gufitrace.Run, res gufi.Result, err error) {
	o.Elapsed = res.Elapsed
	switch {
	case res.Signal != "":
		o.Signal = res.Signal
	case err != nil && res.ExitCode == 0 && len(res.Stdout) == 0:
		o.Error = firstLineOf(err.Error())
	default:
		code := res.ExitCode
		o.Code = &code
	}
	se := res.Stderr
	o.Stderr, o.Cut = &se, res.StderrCut
	gufitrace.Note(ctx, argv, o)
}

// sampleDbs is up to max db.db files under a tree, breadth first.
func sampleDbs(root string, max int) []string {
	var out []string
	queue := []string{root}
	visited := 0
	for len(queue) > 0 && len(out) < max && visited < 400 {
		dir := queue[0]
		queue = queue[1:]
		visited++
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.Name() == "db.db" {
				out = append(out, filepath.Join(dir, "db.db"))
				break
			}
		}
		for _, e := range entries {
			if e.IsDir() {
				queue = append(queue, filepath.Join(dir, e.Name()))
			}
		}
	}
	return out
}

var extTextRe = regexp.MustCompile(`\bext_bm25(_by_file)?\b`)
var extLegacyRe = regexp.MustCompile(`\bext_bm25_by_file\b`)
var extVecRe = regexp.MustCompile(`\bext_vectors\b`)

// externalTables says whether an external database beside db (a db.db),
// one a search walk attaches (gufi.ExternalPattern), holds text a search
// reads (GUFI's common schema's ext_bm25 or the earlier ext_bm25_by_file,
// legacy) and vectors (ext_vectors). The first such file in the folder is
// looked at.
func (r *Registry) externalTables(ctx context.Context, db string) (text, legacy, vectors bool) {
	ext := externalBeside(filepath.Dir(db))
	if ext == "" {
		return false, false, false
	}
	out, err := r.sqlite(ctx, "ATTACH '"+sqlQuote(sqliteuri.Reader(ext))+"' AS x;\nSELECT name FROM x.sqlite_master WHERE name IN ('ext_bm25','ext_bm25_by_file','ext_vectors');\n")
	if err != nil {
		return false, false, false
	}
	return extTextRe.MatchString(out), extLegacyRe.MatchString(out), extVecRe.MatchString(out)
}

// externalBeside is the first file in dir, other than db.db, whose name
// matches the external database pattern; "" when none does or the pattern
// is off or not a valid expression.
func externalBeside(dir string) string {
	p := gufi.ExternalPattern()
	if p == nil {
		return ""
	}
	re, err := regexp.Compile(*p)
	if err != nil {
		return ""
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if e.Name() != "db.db" && e.Type().IsRegular() && re.MatchString(e.Name()) {
			return filepath.Join(dir, e.Name())
		}
	}
	return ""
}

func sqlQuote(s string) string { return strings.ReplaceAll(s, "'", "''") }

func probeThreads() int { return min(max(runtime.NumCPU(), 1), 8) }

var twoNums = regexp.MustCompile(`(?m)^(\d+)\|(\d+)\s*$`)
var oneNum = regexp.MustCompile(`(?m)^(\d+)\s*$`)

func (r *Registry) aggregate(ctx context.Context, a string, args []string) string {
	if !config.HasTool(r.o.GufiBin, "gufi_query") {
		return ""
	}
	args = append(args, a)
	t0 := time.Now()
	res, err := r.o.Runner.Run(ctx, gufi.Command{Tool: gufi.ToolQuery, Args: args, Timeout: countFor})
	note(ctx, append([]string{filepath.Join(r.o.GufiBin, "gufi_query")}, args...), gufitrace.Run{Start: t0, Hide: true, Source: "libraries"}, res, err)
	return string(res.Stdout)
}

// countFor is how long a walk of a whole tree here may run.
var countFor = 10 * time.Minute

// SetCountForTests makes the walks of a whole tree here run long; it
// returns what puts them back.
func SetCountForTests(d time.Duration) func() {
	was := countFor
	countFor = d
	return func() { countFor = was }
}

// tableCount is a whole tree's count: the directories with words and with
// gvec, and, where gufi_query reads external databases (Ext), those whose
// external databases hold text (ext_bm25, ext_bm25_by_file) and vectors
// (ext_vectors).
type tableCount struct {
	Words, Vectors      int64
	Ext                 bool
	ExtText, ExtVectors int64
}

var fourNums = regexp.MustCompile(`(?m)^(\d+)\|(\d+)\|(\d+)\|(\d+)\s*$`)

// countTables is countTables: directories with words and with vectors, and
// with text and vectors in external databases, so a tree whose sample
// missed text kept deeper in its shards is not taken to have none.
func (r *Registry) countTables(ctx context.Context, a string) (tableCount, bool) {
	tree := func(name string) string {
		return "(SELECT count(*) FROM tree.sqlite_master WHERE name = '" + name + "')"
	}
	if p := gufi.ExternalPattern(); p != nil {
		ext := func(names string) string {
			return "(SELECT count(*) FROM extdb.sqlite_master WHERE name IN (" + names + "))"
		}
		out := r.aggregate(ctx, a, []string{"-n", strconv.Itoa(probeThreads()), "-a", "1", "-d", "|",
			"-I", "CREATE TABLE x (b INT64, v INT64); CREATE TABLE t (w INT64, v INT64, b INT64, e INT64);",
			"-K", "CREATE TABLE agg (w INT64, v INT64, b INT64, e INT64);",
			"--external-copy", *p, "INSERT INTO x SELECT " + ext("'ext_bm25', 'ext_bm25_by_file'") + ", " + ext("'ext_vectors'") + ";",
			"-E", "INSERT INTO t SELECT " + tree("words") + ", " + tree("gvec") + ", (SELECT count(*) FROM x WHERE b > 0) > 0, (SELECT count(*) FROM x WHERE v > 0) > 0; DELETE FROM x;",
			"-J", "INSERT INTO agg SELECT sum(w), sum(v), sum(b), sum(e) FROM t;",
			"-G", "SELECT sum(w), sum(v), sum(b), sum(e) FROM agg;"})
		if m := fourNums.FindStringSubmatch(out); m != nil {
			n := func(s string) int64 { v, _ := strconv.ParseInt(s, 10, 64); return v }
			return tableCount{Words: n(m[1]), Vectors: n(m[2]), Ext: true, ExtText: n(m[3]), ExtVectors: n(m[4])}, true
		}
	}
	// A GUFI before --external-copy: the Studio's own tables alone.
	has := tree
	out := r.aggregate(ctx, a, []string{"-n", strconv.Itoa(probeThreads()), "-a", "1", "-d", "|",
		"-I", "CREATE TABLE t (w INT64, v INT64);",
		"-K", "CREATE TABLE agg (w INT64, v INT64);",
		"-E", "INSERT INTO t SELECT " + has("words") + ", " + has("gvec") + ";",
		"-J", "INSERT INTO agg SELECT sum(w), sum(v) FROM t;",
		"-G", "SELECT sum(w), sum(v) FROM agg;"})
	m := twoNums.FindStringSubmatch(out)
	if m == nil {
		return tableCount{}, false
	}
	w, _ := strconv.ParseInt(m[1], 10, 64)
	v, _ := strconv.ParseInt(m[2], 10, 64)
	return tableCount{Words: w, Vectors: v}, true
}

func (r *Registry) countRolledUp(ctx context.Context, a string) *bool {
	out := r.aggregate(ctx, a, []string{"-n", strconv.Itoa(probeThreads()), "-a", "1", "-d", "|",
		"-I", "CREATE TABLE t (n INT64);", "-K", "CREATE TABLE agg (n INT64);",
		"-E", "INSERT INTO t SELECT count(*) FROM summary WHERE rollupscore > 0;",
		"-J", "INSERT INTO agg SELECT sum(n) FROM t;",
		"-G", "SELECT sum(n) FROM agg;"})
	m := oneNum.FindStringSubmatch(out)
	if m == nil {
		return nil
	}
	n, _ := strconv.ParseInt(m[1], 10, 64)
	return ptr(n > 0)
}

// DetectFormat is detectFormat: which GUFI wrote a tree; nil if unknown.
func (r *Registry) DetectFormat(ctx context.Context, a string) *FormatRecord {
	out, err := r.sqlite(ctx, "ATTACH '"+sqlQuote(sqliteuri.Reader(filepath.Join(a, "db.db")))+"' AS d;\nSELECT group_concat(name) FROM pragma_table_info('summary', 'd');\n")
	if err != nil {
		return nil
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	f := FormatOfColumns(lines[len(lines)-1])
	if f == "" {
		return nil
	}
	if f != FormatOlder {
		return &FormatRecord{Format: f}
	}
	return &FormatRecord{Format: f, RolledUp: r.countRolledUp(ctx, a)}
}

var wordsRe = regexp.MustCompile(`\bwords\b`)
var gvecRe = regexp.MustCompile(`\bgvec\b`)

// Probe is probeLibrary: what a tree supports, one probe at a time per tree.
// One that began before the last StaleProbe may have read the tree as it was
// before a build wrote it: it is waited for, and another is run.
func (r *Registry) Probe(ctx context.Context, indexRoot string) (Caps, error) {
	a := abs(indexRoot)
	r.mu.Lock()
	for {
		if c, ok := r.probeCache[a]; ok && time.Since(c.at) < probeTTL {
			r.mu.Unlock()
			return c.caps, nil
		}
		call, ok := r.probing[a]
		if !ok {
			break
		}
		current := call.gen == r.generation[a]
		r.mu.Unlock()
		<-call.done
		if current {
			return call.caps, call.err
		}
		r.mu.Lock()
	}
	call := &probeCall{done: make(chan struct{}), gen: r.generation[a]}
	r.probing[a] = call
	r.mu.Unlock()
	// A probe outlives the request that started it, as Node's does.
	call.caps, call.err = r.probeNow(context.WithoutCancel(ctx), a)
	r.mu.Lock()
	delete(r.probing, a)
	if r.generation[a] != call.gen {
		delete(r.probeCache, a)
	}
	r.mu.Unlock()
	close(call.done)
	return call.caps, call.err
}

func (r *Registry) probeNow(ctx context.Context, a string) (Caps, error) {
	caps := Caps{}
	tried, failed := 0, 0
	lastError := ""
	exactAt := ""
	count := false
	r.mu.Lock()
	was, hadWas := r.knownLocked()[a]
	r.mu.Unlock()
	// words and gvec: a sampled folder has the Studio's own table.
	words, gvec := false, false
	if exists(filepath.Join(a, "db.db")) {
		caps.Index = true
		if r.gufiInstalled() {
			for _, db := range sampleDbs(a, 12) {
				tried++
				out, err := r.sqlite(ctx, "ATTACH '"+sqlQuote(sqliteuri.Reader(db))+"' AS d;\nSELECT name FROM d.sqlite_master WHERE name IN ('words','gvec');\n")
				if err != nil {
					failed++
					lastError = firstLineOf(err.Error())
					if len(lastError) > 200 {
						lastError = lastError[:200]
					}
					continue
				}
				words = words || wordsRe.MatchString(out)
				gvec = gvec || gvecRe.MatchString(out)
				if !caps.ExtText || !caps.ExtVectors || !caps.ExtLegacy {
					text, legacy, vecs := r.externalTables(ctx, db)
					caps.ExtText = caps.ExtText || text
					caps.ExtLegacy = caps.ExtLegacy || legacy
					caps.ExtVectors = caps.ExtVectors || vecs
				}
				caps.FullText = words || caps.ExtText
				caps.Vectors = gvec
				if words && gvec {
					break
				}
			}
			// Exact from the sample alone only where it found the Studio's
			// own tables both: text or vectors that were seen only in
			// external databases are counted over the whole tree, which
			// says whether any folder has words or gvec (ExtTextOnly,
			// ExtVectorsOnly).
			if words && gvec {
				exactAt = nowISO()
			} else if !(tried > 0 && failed == tried) {
				recent := false
				if hadWas && was.ExactAt != "" && !was.Stale {
					if t, err := time.Parse(time.RFC3339Nano, was.ExactAt); err == nil && time.Since(t) < exactTTL {
						recent = true
					}
				}
				if recent {
					caps.FullText = caps.FullText || was.Caps.FullText
					caps.Vectors = caps.Vectors || was.Caps.Vectors
					caps.ExtVectors = caps.ExtVectors || was.Caps.ExtVectors
					caps.ExtText = caps.ExtText || was.Caps.ExtText
					caps.ExtLegacy = caps.ExtLegacy || was.Caps.ExtLegacy
					caps.ExtTextOnly = was.Caps.ExtTextOnly && !words && caps.ExtText
					caps.ExtVectorsOnly = was.Caps.ExtVectorsOnly && !gvec && caps.ExtVectors
					exactAt = was.ExactAt
				} else {
					count = true
				}
			}
		}
	}
	format := (*FormatRecord)(nil)
	if hadWas {
		format = was.Format
	}
	allFailed := tried > 0 && failed == tried
	if caps.Index && r.gufiInstalled() && !allFailed {
		if f := r.DetectFormat(ctx, a); f != nil {
			format = f
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if allFailed {
		keep := caps
		probedAt := ""
		if hadWas {
			keep, probedAt = was.Caps, was.ProbedAt
		}
		k := KnownCaps{Caps: keep, ProbedAt: probedAt, Stale: true, Error: lastError}
		if hadWas && was.Format != nil {
			k.Format = was.Format
		}
		r.setKnownLocked(a, k)
		r.saveKnownLocked()
		r.probeCache[a] = probeEntry{caps: keep, at: time.Now().Add(-probeTTL + probeRetry)}
		return keep, nil
	}
	sameFormat := func(x, y *FormatRecord) bool {
		if x == nil || y == nil {
			return x == nil && y == nil
		}
		return x.Format == y.Format && ((x.RolledUp == nil && y.RolledUp == nil) || (x.RolledUp != nil && y.RolledUp != nil && *x.RolledUp == *y.RolledUp))
	}
	changed := !hadWas || was.Stale || was.Caps != caps || was.ExactAt != exactAt || !sameFormat(was.Format, format)
	r.setKnownLocked(a, KnownCaps{Caps: caps, ProbedAt: nowISO(), ExactAt: exactAt, Format: format})
	if changed {
		r.saveKnownLocked()
	}
	r.probeCache[a] = probeEntry{caps: caps, at: time.Now()}
	if count {
		r.countInBackgroundLocked(a)
	}
	return caps, nil
}

func (r *Registry) countInBackgroundLocked(a string) {
	if r.counting[a] {
		return
	}
	r.counting[a] = true
	gen := r.generation[a]
	started := r.background(func() {
		c, ok := r.countTables(r.bgCtx, a)
		w, v := c.Words, c.Vectors
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.counting, a)
		if r.generation[a] != gen {
			r.countInBackgroundLocked(a)
			return
		}
		cur, has := r.knownLocked()[a]
		if !ok || !has || cur.Stale || r.bgCtx.Err() != nil {
			return
		}
		// Text and vectors in external databases below the folders the
		// sample read.
		cur.Caps.ExtText = cur.Caps.ExtText || c.ExtText > 0
		cur.Caps.ExtVectors = cur.Caps.ExtVectors || c.ExtVectors > 0
		cur.Caps.FullText = cur.Caps.FullText || w > 0 || cur.Caps.ExtText
		cur.Caps.Vectors = cur.Caps.Vectors || v > 0
		// No folder has words (gvec) beside text (vectors) in external
		// databases: they are read from there alone.
		cur.Caps.ExtTextOnly = cur.Caps.ExtText && w == 0
		cur.Caps.ExtVectorsOnly = cur.Caps.ExtVectors && v == 0
		cur.ExactAt = nowISO()
		r.setKnownLocked(a, cur)
		r.saveKnownLocked()
		if fresh, ok := r.probeCache[a]; ok {
			r.probeCache[a] = probeEntry{caps: cur.Caps, at: fresh.at}
		}
	})
	if !started {
		delete(r.counting, a)
	}
}

// CountedForTests waits until no tree is being counted.
func (r *Registry) CountedForTests() {
	for {
		r.mu.Lock()
		n := len(r.counting)
		r.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// StaleProbe is staleProbe: after a tree was built or changed.
func (r *Registry) StaleProbe(indexRoot string) {
	a := abs(indexRoot)
	r.mu.Lock()
	delete(r.probeCache, a)
	r.generation[a]++
	if k, ok := r.knownLocked()[a]; ok && !k.Stale {
		k.Stale = true
		r.setKnownLocked(a, k)
		r.saveKnownLocked()
	}
	r.mu.Unlock()
	if r.gufiInstalled() {
		r.background(func() { r.Probe(context.Background(), a) })
	}
}

// ---- the stored lists ----

func (r *Registry) loadAddedLocked() []Def {
	st := fileStamp(r.file())
	if r.added != nil && st == r.addedStamp {
		return r.added
	}
	r.addedStamp = st
	r.added = []Def{}
	b, err := unread.Read(r.o.IndexBase, r.file(), false, unread.Array)
	r.addedErr = err
	if err != nil {
		// Read again at the next use: a mode put right leaves the stamp.
		r.addedStamp = ""
		return r.added
	}
	r.added = parseDefs(b)
	return r.added
}

func parseDefs(b []byte) []Def {
	var raw []json.RawMessage
	out := []Def{}
	if json.Unmarshal(b, &raw) != nil {
		return out
	}
	for _, x := range raw {
		var d Def
		if json.Unmarshal(x, &d) == nil && idRe.MatchString(d.ID) && d.IndexRoot != "" {
			out = append(out, d)
		}
	}
	return out
}

// saveAddedLocked saves defs, made from loadAddedLocked under the same
// hold of mu: where that read found fault, only once the file has made way.
func (r *Registry) saveAddedLocked(defs []Def) error {
	if err := unread.MakeWay(r.o.IndexBase, r.file(), unread.Array, r.addedErr); err != nil {
		return err
	}
	os.MkdirAll(filepath.Dir(r.file()), 0o755)
	b, err := marshalJS(defs, "  ")
	if err != nil {
		return err
	}
	if err := writeAtomic(r.file(), b); err != nil {
		return err
	}
	r.added, r.addedStamp, r.addedErr = defs, fileStamp(r.file()), nil
	return nil
}

// PinnedDefs are the libraries the deployment gives (STUDIO_LIBRARIES).
func (r *Registry) PinnedDefs() []Def { return r.pinnedDefs() }

func (r *Registry) pinnedDefs() []Def {
	raw := r.o.Getenv("STUDIO_LIBRARIES")
	if raw == "" {
		return nil
	}
	return parseDefs([]byte(raw))
}

// ---- listing ----

func (r *Registry) primaryIndexed() bool {
	return r.gufiInstalled() && exists(r.o.GufiIndex) && exists(filepath.Join(r.o.GufiIndex, "db.db"))
}

func (r *Registry) primaryLibrary(label string) Library {
	a := abs(r.o.GufiIndex)
	indexed := r.primaryIndexed()
	c := r.capsOf(a, func() Caps { return Caps{Index: indexed, FullText: indexed} })
	if indexed {
		c.Index = true
	} else {
		c = Caps{}
	}
	l := Library{ID: PrimaryID, Label: label, IndexRoot: r.o.GufiIndex, SourceRoot: r.o.KBRoot, Writable: true, Primary: true, Pinned: true,
		Caps: c, Meaning: r.o.Settings.Meaning(PrimaryID), Depth: r.o.Settings.Depth(PrimaryID), Format: r.formatOf(a),
		ExtText: c.ExtTextOnly, ExtVectorsOnly: c.ExtVectorsOnly}
	if r.mainGone() {
		l.Missing = r.o.KBRoot
	} else if Gone(r.o.KBRoot) {
		l.NotMade = r.o.KBRoot
	} else if empty, other := PrimaryEmpty(); empty {
		l.Empty, l.EmptyOther = r.o.KBRoot, other
	} else {
		l.HeldFolders = heldPaths(r.o.KBRoot, PrimaryHeld())
	}
	if why := r.heldWhy(l); why != "" {
		l.Writable, l.HeldWhy = false, why
	}
	return l
}

func (r *Registry) formatOf(a string) *FormatRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	if k, ok := r.knownLocked()[a]; ok {
		return k.Format
	}
	return nil
}

func (r *Registry) fromDef(d Def, pinned bool) Library {
	a := abs(d.IndexRoot)
	l := Library{ID: d.ID, Label: d.Label, IndexRoot: a, Build: d.Build, Pinned: pinned,
		Caps:   r.capsOf(a, func() Caps { return Caps{Index: exists(filepath.Join(a, "db.db"))} }),
		Format: r.formatOf(a), ReadThrough: StoredReadThrough(d.ReadThrough, d.ID, r.o.Log), CopyOf: d.CopyOf, Bucket: d.Bucket}
	l.ExtText, l.ExtVectorsOnly = l.Caps.ExtTextOnly, l.Caps.ExtVectorsOnly
	if d.Bucket != nil && r.bucketWrites != nil {
		l.Writable, l.ReadOnlyWhy = r.bucketWrites(d)
	}
	if l.Label == "" {
		l.Label = filepath.Base(a)
		if l.Label == "" || l.Label == "/" {
			l.Label = d.ID
		}
	}
	if d.SourceRoot != nil && *d.SourceRoot != "" {
		l.SourceRoot = abs(*d.SourceRoot)
	}
	if d.Build != nil {
		l.CacheRoot = d.Build.CacheRoot
		l.Meaning, l.Depth = r.o.Settings.Meaning(d.ID), r.o.Settings.Depth(d.ID)
		// A copy's folder is the Studio's own, made again by its next look.
		if l.SourceRoot != "" && d.CopyOf == nil && d.Bucket == nil && Gone(l.SourceRoot) {
			l.Missing = l.SourceRoot
		} else if d.Build.FolderEmpty && l.SourceRoot != "" {
			l.Empty, l.EmptyOther = l.SourceRoot, d.Build.FolderOther
		} else if l.SourceRoot != "" && d.CopyOf == nil && d.Bucket == nil {
			l.HeldFolders = heldPaths(l.SourceRoot, d.Build.HeldFolders)
		}
	}
	if l.WriteChoice = r.writeChoice(d, pinned); l.WriteChoice != nil && l.WriteChoice.On && l.WriteChoice.Why == "" {
		l.Writable, l.Local = true, true
	}
	if why := r.heldWhy(l); why != "" {
		l.Writable, l.Local, l.HeldWhy = false, false, why
		if l.WriteChoice != nil {
			l.WriteChoice = &WriteChoice{On: l.WriteChoice.On, Why: why}
		}
	}
	return l
}

// Viewer names who a listing is for: nil is the deployment's own listing,
// which never shows a user's libraries; "" is the one user of a Studio
// without sign-in.
type Viewer = *string

// Deployment is the deployment's own listing.
var Deployment Viewer = nil

// ViewerOf is a viewer by id ("" with sign-in off).
func ViewerOf(id string) Viewer { return &id }

func (r *Registry) userLibrariesOf(viewer Viewer) []Library {
	if viewer == nil {
		return nil
	}
	u := r.o.Users
	owner := u.OwnerOf(*viewer)
	if owner == "" {
		return nil
	}
	defs := u.Load(owner)
	r.learnReached(defs)
	var out []Library
	for _, d := range defs {
		if d.IndexRoot == nil || *d.IndexRoot == "" || d.GufiBin == nil {
			continue
		}
		l := Library{ID: d.ID, Label: d.ShownLabel(u.AuthEnabled), DefaultLabel: d.ShownLabel(u.AuthEnabled), IndexRoot: RemoteRootOf(owner, d.ID),
			Caps: Caps{Index: true, FullText: d.FullText != nil && *d.FullText, Vectors: d.Vectors != nil && *d.Vectors},
			Site: d.Site, SSHSite: r.SSHSiteOf(d), Format: d.IndexFormat, ReadThrough: StoredReadThrough(d.ReadThrough, d.ID, r.o.Log)}
		if lbl := r.ReachedLabelOf(d); lbl != "" {
			l.Site = lbl
		}
		if d.Vectors == nil && d.Build == nil {
			l.VectorsUnknown = true
		}
		if d.Ext.ExtText() {
			l.ExtText, l.ExtVectorsOnly = true, d.Ext.ExtVectorsOnly()
			l.Caps.ExtVectors = l.ExtVectorsOnly
			l.Caps.ExtText, l.Caps.ExtTextOnly, l.Caps.ExtVectorsOnly = true, true, l.ExtVectorsOnly
		} else if f := d.ExtFound; f != nil {
			// An index there in GUFI's format that the Studio did not write:
			// what its connection test found.
			l.Caps.ExtText, l.Caps.ExtVectors, l.Caps.ExtLegacy = f.Text, f.Vectors, f.Legacy
			l.Caps.ExtTextOnly, l.Caps.ExtVectorsOnly = f.TextOnly(), f.VectorsOnly()
			l.Caps.FullText = l.Caps.FullText || f.Text
			l.ExtText, l.ExtVectorsOnly = l.Caps.ExtTextOnly, l.Caps.ExtVectorsOnly
			l.ExtCounting = f.Counting()
		}
		// A person's space is theirs to write in, and so are a folder shared
		// with them for writing and a library they built on one of their
		// systems; every write runs as them (UserDef.WritableBy).
		if d.WritableBy(owner, u.AuthEnabled) {
			l.Writable = true
			if d.Mine() {
				l.Mine, l.Own = true, d.Own != nil
			} else {
				l.Space = true
			}
		} else if d.ReadOnly != nil {
			l.ReadOnlyWhy = *d.ReadOnly
		}
		if d.Shared == nil {
			if l.Folder = d.SourceDir; l.Folder == "" && d.SourceRoot != nil {
				l.Folder = *d.SourceRoot
			}
		}
		if d.Shared != nil {
			l.SharedFrom = d.Shared.From
			// Shown by its owner's name for it, where they gave one.
			if n := r.ownerLabelOfShared(d); n != "" {
				l.Label = n
			}
		}
		if d.Build != nil {
			k := kb.StateKey(l.ID, l.IndexRoot)
			l.Meaning, l.Depth = r.o.Settings.Meaning(k), r.o.Settings.Depth(k)
		}
		l.Access = UserAccess(d, l.Writable)
		if u.AuthEnabled {
			var with Sharing
			if r.sharingFn != nil {
				with = r.sharingFn(owner, d.ID)
			}
			l.Access.Who = WhoOpens(d, l.Writable, with)
		}
		out = append(out, l)
	}
	return out
}

// SSHSiteOf is the ssh site of a library over plain ssh; "" for a cluster.
func (r *Registry) SSHSiteOf(d UserDef) string {
	if !d.IsSSH() || d.Destination == nil || *d.Destination == "" || r.o.SSHSite == nil {
		return ""
	}
	port := 0
	if d.Port != nil {
		port = *d.Port
	}
	s, err := r.o.SSHSite(*d.Destination, port, d.SSHOptions)
	if err != nil {
		return ""
	}
	return s
}

// ReachedLabelOf is reachedLabel: user@host as ssh reaches the library.
func (r *Registry) ReachedLabelOf(d UserDef) string {
	site := r.SSHSiteOf(d)
	if site == "" || r.o.ReachedLabel == nil {
		return ""
	}
	return r.o.ReachedLabel(site)
}

func (r *Registry) learnReached(defs []UserDef) {
	if r.o.Learn == nil {
		return
	}
	// Learn returns at once (Pool.Warm starts its own work, which the pool
	// waits for at stop): called here, nothing of it runs untracked.
	for _, d := range defs {
		if site := r.SSHSiteOf(d); site != "" {
			r.o.Learn(site)
		}
	}
}

// List is listLibraries: primary first, pinned, added, then the viewer's own.
func (r *Registry) List(primaryLabel string, viewer Viewer) []Library {
	if primaryLabel == "" {
		// The default name by mode, as the settings give it with no name
		// saved; callers pass the effective one.
		primaryLabel = settings.MainLabelFor(r.o.AuthEnabled)
	}
	seen := map[string]bool{PrimaryID: true}
	out := []Library{r.primaryLibrary(primaryLabel)}
	r.mu.Lock()
	added := append([]Def(nil), r.loadAddedLocked()...)
	r.mu.Unlock()
	for _, group := range []struct {
		defs   []Def
		pinned bool
	}{{r.pinnedDefs(), true}, {added, false}} {
		for _, d := range group.defs {
			if seen[d.ID] {
				continue
			}
			seen[d.ID] = true
			out = append(out, r.fromDef(d, group.pinned))
		}
	}
	for _, u := range append(r.ownedLibrariesOf(viewer), r.userLibrariesOf(viewer)...) {
		if !seen[u.ID] {
			seen[u.ID] = true
			out = append(out, u)
		}
	}
	r.applyNames(out, viewer, r.mainDefault())
	return out
}

// ListRead is whether every list List reads for viewer was read: the
// libraries added here, and the viewer's bucket libraries and their own.
// A library missing from a List whose lists did not all read may still
// be there (the Studio's own work removes nothing for it then).
func (r *Registry) ListRead(viewer Viewer) bool {
	r.mu.Lock()
	r.loadAddedLocked()
	ok := r.addedErr == nil
	r.mu.Unlock()
	if !ok || viewer == nil {
		return ok
	}
	u := r.o.Users
	owner := u.OwnerOf(*viewer)
	if owner == "" {
		return true
	}
	if u.AuthEnabled {
		r.mu.Lock()
		l := r.ownedLocked(ownerHash(owner))
		r.mu.Unlock()
		if l.err != nil {
			return false
		}
	}
	_, err := u.read(owner)
	return err == nil
}

// mainDefault is the main library's name with none saved.
func (r *Registry) mainDefault() string {
	if r.o.MainDefault != nil {
		if n := r.o.MainDefault(); n != "" {
			return n
		}
	}
	return settings.MainLabelFor(r.o.AuthEnabled)
}

// ProbeAll is probeAll: each library's capabilities refreshed.
func (r *Registry) ProbeAll(ctx context.Context, primaryLabel string) []Library {
	libs := r.List(primaryLabel, Deployment)
	for i := range libs {
		libs[i].Caps, _ = r.Probe(ctx, libs[i].IndexRoot)
	}
	return libs
}

// Get is getLibrary.
//
// ctx is the request's or the tool call's: where it may not reach the
// shared library (internal/foldergate), the shared library is refused
// here, where an id becomes it, whatever the caller checked before.
func (r *Registry) Get(ctx context.Context, id, primaryLabel string, viewer Viewer) (Library, error) {
	want := foldergate.FindID(id)
	if strings.ToLower(want) == "all" {
		return Library{}, apierr.New(400, "This action works in one library at a time, and the items are in more than one (All libraries is selected).")
	}
	for _, l := range r.List(primaryLabel, viewer) {
		if l.ID == want {
			if l.Primary {
				if err := foldergate.Require(ctx, r.foldersOn()); err != nil {
					return Library{}, err
				}
			}
			return l, nil
		}
	}
	return Library{}, apierr.New(404, "no library named %s", want)
}

// Find is Get for a library a person or the model names: by its id, else
// by a name it is known by (Library.Names), the one the person sees, the
// one everyone else sees, or the one it had before it was renamed, so what
// was written with either still finds it. A name two libraries share names
// neither. Routes that act on a library by its id use Get.
func (r *Registry) Find(ctx context.Context, name, primaryLabel string, viewer Viewer) (Library, error) {
	l, err := r.Get(ctx, name, primaryLabel, viewer)
	if err == nil || strings.TrimSpace(name) == "" {
		return l, err
	}
	if strings.ToLower(strings.TrimSpace(name)) == "all" {
		return l, err
	}
	if found, ok := byName(r.List(primaryLabel, viewer), strings.TrimSpace(name)); ok {
		if found.Primary {
			if err := foldergate.Require(ctx, r.foldersOn()); err != nil {
				return Library{}, err
			}
		}
		return found, nil
	}
	return l, err
}

// byName is the one library in libs known by name, its shown name first.
func byName(libs []Library, name string) (Library, bool) {
	for _, pick := range []func(Library) []string{
		func(l Library) []string { return []string{l.Label} },
		Library.Names,
	} {
		var found []Library
		for _, l := range libs {
			for _, n := range pick(l) {
				if strings.EqualFold(strings.TrimSpace(n), name) {
					found = append(found, l)
					break
				}
			}
		}
		if len(found) == 1 {
			return found[0], true
		}
		if len(found) > 1 {
			return Library{}, false
		}
	}
	return Library{}, false
}

// RequireWritable is requireWritable.
func RequireWritable(l Library) error {
	if !l.Writable {
		return apierr.New(403, "%s is read only", l.Label)
	}
	return nil
}

var slugNon = regexp.MustCompile(`[^a-z0-9]+`)
var dashEdges = regexp.MustCompile(`^-+|-+$`)
var dashEnd = regexp.MustCompile(`-+$`)

func slug(s string) string {
	s = dashEdges.ReplaceAllString(slugNon.ReplaceAllString(strings.ToLower(s), "-"), "")
	if len(s) > 34 {
		s = s[:34]
	}
	return dashEnd.ReplaceAllString(s, "")
}

// IDFor is libraryIdFor.
func (r *Registry) IDFor(label, indexRoot string) string {
	if indexRoot == "" {
		indexRoot = "."
	}
	base := slug(label)
	if base == "" {
		base = slug(filepath.Base(abs(indexRoot)))
	}
	if base == "" {
		base = "library"
	}
	if strings.HasPrefix(base, "u-") || ownedRe.MatchString(base) {
		base = "lib-" + base
		if len(base) > 34 {
			base = base[:34]
		}
	}
	taken := map[string]bool{PrimaryID: true, "all": true}
	for _, l := range r.List("", Deployment) {
		taken[l.ID] = true
	}
	id := base
	for i := 2; taken[id]; i++ {
		id = base + "-" + strconv.Itoa(i)
	}
	return id
}

// CheckNewID is checkNewId.
func (r *Registry) CheckNewID(id string) error {
	if !idRe.MatchString(id) {
		return apierr.New(400, "a library needs an id (letters, digits, dash, underscore) and an index root")
	}
	if ownedRe.MatchString(id) {
		return apierr.New(409, "ids like %s are the Studio's own for people's bucket libraries", id)
	}
	if id == "all" {
		return apierr.New(409, "all is reserved: it names every library at once")
	}
	if id == PrimaryID || slices.ContainsFunc(r.List("", Deployment), func(l Library) bool { return l.ID == id }) {
		return apierr.New(409, "a library named %s already exists", id)
	}
	return nil
}

func truncRunes(s string, n int) string {
	u := utf16Units(s)
	if len(u) > n {
		return utf16String(u[:n])
	}
	return s
}

// Add is addLibrary: an existing index, after a probe finds a db.db.
func (r *Registry) Add(ctx context.Context, def Def) (Library, error) {
	if def.ID == "" && def.IndexRoot != "" {
		def.ID = r.IDFor(def.Label, def.IndexRoot)
	}
	if !idRe.MatchString(def.ID) || def.IndexRoot == "" {
		return Library{}, apierr.New(400, "a library needs an id (letters, digits, dash, underscore) and an index root")
	}
	if err := r.CheckNewID(def.ID); err != nil {
		return Library{}, err
	}
	a := abs(def.IndexRoot)
	if !exists(a) {
		return Library{}, apierr.New(400, "no such directory: %s", def.IndexRoot)
	}
	if def.SourceRoot != nil && *def.SourceRoot != "" && !exists(abs(*def.SourceRoot)) {
		return Library{}, apierr.New(400, "no such directory: %s", *def.SourceRoot)
	}
	caps, _ := r.Probe(ctx, a)
	if !caps.Index {
		return Library{}, apierr.New(400, "%s does not look like a GUFI index (no db.db at its root)", def.IndexRoot)
	}
	var src *string
	if def.SourceRoot != nil && *def.SourceRoot != "" {
		src = ptr(abs(*def.SourceRoot))
	}
	r.mu.Lock()
	err := r.saveAddedLocked(append(append([]Def{}, r.loadAddedLocked()...), Def{ID: def.ID, Label: truncRunes(def.Label, 60), IndexRoot: a, SourceRoot: src}))
	r.mu.Unlock()
	if err != nil {
		return Library{}, err
	}
	// A library the deployment adds: never the shared one.
	return r.Get(context.Background(), def.ID, "", Deployment)
}

// AddBuilt is addBuiltLibrary.
func (r *Registry) AddBuilt(def Def) (Library, error) {
	if err := r.CheckNewID(def.ID); err != nil {
		return Library{}, err
	}
	d := Def{ID: def.ID, Label: truncRunes(def.Label, 60), IndexRoot: abs(def.IndexRoot), Build: def.Build, CopyOf: def.CopyOf, Bucket: def.Bucket,
		Write: def.Write && def.Build != nil && def.CopyOf == nil && def.Bucket == nil}
	if def.SourceRoot != nil && *def.SourceRoot != "" {
		d.SourceRoot = ptr(abs(*def.SourceRoot))
	}
	r.mu.Lock()
	err := r.saveAddedLocked(append(append([]Def{}, r.loadAddedLocked()...), d))
	r.mu.Unlock()
	if err != nil {
		return Library{}, err
	}
	// A library the deployment adds: never the shared one.
	return r.Get(context.Background(), def.ID, "", Deployment)
}

// AddedDef is addedDef.
func (r *Registry) AddedDef(id string) *Def {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, d := range r.loadAddedLocked() {
		if d.ID == id {
			c := d
			return &c
		}
	}
	return nil
}

// AddedDefs is every library added in Settings.
func (r *Registry) AddedDefs() []Def {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Def{}, r.loadAddedLocked()...)
}

// ModifyAdded changes one added library's definition; false if none.
func (r *Registry) ModifyAdded(id string, fn func(*Def)) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ownedRe.MatchString(id) {
		return r.modifyOwnedLocked(id, fn)
	}
	defs := append([]Def{}, r.loadAddedLocked()...)
	for i := range defs {
		if defs[i].ID == id {
			fn(&defs[i])
			r.saveAddedLocked(defs)
			return true
		}
	}
	return false
}

// SetAddedReadThrough is setAddedReadThrough.
func (r *Registry) SetAddedReadThrough(id string, rt *ReadThrough) bool {
	return r.ModifyAdded(id, func(d *Def) { d.ReadThrough = rt })
}

// UpdateBuild is updateBuild: a built library's state; nil if none.
func (r *Registry) UpdateBuild(id string, patch func(*LocalBuild)) *Def {
	var out *Def
	r.ModifyAdded(id, func(d *Def) {
		if d.Build == nil {
			return
		}
		b := *d.Build
		patch(&b)
		d.Build = &b
		c := *d
		out = &c
	})
	return out
}

// OnRemoved registers what drops a module's own state for a removed library.
func (r *Registry) OnRemoved(fn func(id string)) { r.removedHooks = append(r.removedHooks, fn) }

// SetBuildProgressSource is setBuildProgressSource.
func (r *Registry) SetBuildProgressSource(fn func(id string) *BuildProgress) { r.progressOf = fn }

// SetCopyRunningSource sets what says whether a copy library's look for
// changes is running now, and its transfer once it has one (nil for none).
func (r *Registry) SetCopyRunningSource(fn func(id string) (bool, *string)) { r.copyRunning = fn }

// SetCopyEvery sets how often Studio looks for changes to a copy library's
// location, in minutes (one of CopyEvery).
func (r *Registry) SetCopyEvery(id string, every int) bool {
	return r.ModifyAdded(id, func(d *Def) {
		if d.CopyOf != nil {
			c := *d.CopyOf
			c.Every = every
			d.CopyOf = &c
		}
	})
}

// SetBucketEvery sets how often Studio lists a bucket library again, in
// minutes (one of BucketEvery).
func (r *Registry) SetBucketEvery(id string, every int) bool {
	return r.ModifyAdded(id, func(d *Def) {
		if d.Bucket != nil {
			b := *d.Bucket
			b.Every = every
			d.Bucket = &b
		}
	})
}

// SetBucketEndpoint changes the address an ACTIVATE bucket is asked at.
func (r *Registry) SetBucketEndpoint(id, endpoint string) bool {
	return r.ModifyAdded(id, func(d *Def) {
		if d.Bucket != nil {
			b := *d.Bucket
			b.Endpoint = endpoint
			d.Bucket = &b
		}
	})
}

// SetBucketText turns reading a bucket library's text on or off.
func (r *Registry) SetBucketText(id string, on bool) bool {
	return r.ModifyAdded(id, func(d *Def) {
		if d.Bucket != nil {
			b := *d.Bucket
			b.Text = on
			d.Bucket = &b
		}
	})
}

// SetBucketReadingSource is how Settings learns whether a bucket
// library's text is being read now.
func (r *Registry) SetBucketReadingSource(fn func(id string) bool) { r.bucketReading = fn }

// SetBucketWritesSource is how a bucket library learns whether the Library
// may write in it, and why not: an ACTIVATE bucket is written as the
// person whose library it is, until the store refuses (internal/libapi).
func (r *Registry) SetBucketWritesSource(fn func(d Def) (bool, string)) { r.bucketWrites = fn }

// SetBucketListingSource is how Settings learns whether a bucket library
// is being listed now.
func (r *Registry) SetBucketListingSource(fn func(id string) bool) { r.bucketListing = fn }

func (r *Registry) bucketStateFile(id string) string {
	return filepath.Join(r.BuiltLibraryDir(id), "bucket.json")
}

// BucketState is what the last listing of a bucket library found; the
// zero value before the first.
func (r *Registry) BucketState(id string) BucketState {
	var st BucketState
	if raw, err := os.ReadFile(r.bucketStateFile(id)); err == nil {
		json.Unmarshal(raw, &st)
	}
	return st
}

// WriteBucketState records what a listing of a bucket library found.
func (r *Registry) WriteBucketState(id string, st BucketState) error {
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(r.BuiltLibraryDir(id), 0o755); err != nil {
		return err
	}
	tmp := r.bucketStateFile(id) + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, r.bucketStateFile(id))
}

func (r *Registry) copyStateFile(id string) string {
	return filepath.Join(r.BuiltLibraryDir(id), "copy.json")
}

// CopyState is what the last look at a copy library's location found; the
// zero value before the first.
func (r *Registry) CopyState(id string) CopyState {
	var st CopyState
	if raw, err := os.ReadFile(r.copyStateFile(id)); err == nil {
		json.Unmarshal(raw, &st)
	}
	return st
}

// WriteCopyState records what a look at a copy library's location found.
func (r *Registry) WriteCopyState(id string, st CopyState) error {
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(r.BuiltLibraryDir(id), 0o755); err != nil {
		return err
	}
	tmp := r.copyStateFile(id) + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, r.copyStateFile(id))
}

// Remove is removeLibrary.
func (r *Registry) Remove(ctx context.Context, id string) error {
	lib, err := r.Get(ctx, id, "", Deployment)
	if err != nil {
		return err
	}
	if lib.Primary || lib.Pinned {
		return apierr.New(403, "%s is set by the deployment and cannot be removed here", lib.Label)
	}
	def := r.AddedDef(id)
	if def != nil && def.Build != nil && (def.Build.State == "building" || def.Build.State == "updating") {
		return apierr.New(409, "%s is being indexed; remove it once the build has finished", lib.Label)
	}
	r.mu.Lock()
	err = r.saveAddedLocked(slices.DeleteFunc(append([]Def{}, r.loadAddedLocked()...), func(d Def) bool { return d.ID == id }))
	r.mu.Unlock()
	if err != nil {
		return err
	}
	dir := r.BuiltLibraryDir(id)
	if def != nil && def.Build != nil {
		index.RmTree(dir)
	}
	os.Remove(filepath.Join(dir, "labels.json"))
	os.Remove(filepath.Join(dir, "labels.json.bak"))
	// The copies previews were made from: whole files of a place elsewhere.
	os.RemoveAll(filepath.Join(r.o.IndexBase, "remote-previews", id))
	kb.ForgetRenderings(r.o.IndexBase, id)
	r.forgetName(r.deploymentNamesFile(), id, false)
	for _, fn := range r.removedHooks {
		fn(id)
	}
	r.o.Settings.Forget(id)
	return nil
}

// SettingsView is settingsLibrary.
func (r *Registry) SettingsView(l Library) SettingsLibrary {
	v := SettingsLibrary{PublicLibrary: Public(l), IndexRoot: l.IndexRoot, SourceRoot: strOrNil(l.SourceRoot), ReadThrough: PublicReadThrough(l.ReadThrough)}
	if l.Site == "" {
		v.Unreadable = r.DeniedText(l.ID)
	}
	if b := l.Build; b != nil {
		// A folder put back since the last pass said it was not there: that
		// line is not shown until the next pass, as it is not so any more.
		bErr := b.Error
		if bErr != nil && b.State != "failed" && l.SourceRoot != "" && *bErr == NotAFolderAnyMore(l.SourceRoot) && !Gone(l.SourceRoot) {
			bErr = nil
		}
		v.Build = &PublicBuild{IndexDir: b.IndexDir, Managed: b.Managed, State: b.State, Error: bErr, BuiltAt: b.BuiltAt, Files: b.Files, Dirs: b.Dirs, Progress: r.progressOf(l.ID), BuildNotes: b.BuildNotes, Cloud: l.SourceRoot != "" && dataless.CloudFolder(l.SourceRoot)}
	}
	if c := l.CopyOf; c != nil {
		looking, running := r.copyRunning(l.ID)
		v.CopyOf = &PublicCopyOf{CopyOf: *c, CopyState: r.CopyState(l.ID), Looking: looking, Running: running}
	}
	if b := l.Bucket; b != nil {
		listing := false
		if r.bucketListing != nil {
			listing = r.bucketListing(l.ID)
		}
		reading := false
		if r.bucketReading != nil {
			reading = r.bucketReading(l.ID)
		}
		v.Bucket = &PublicBucket{BucketOf: *b, BucketState: r.BucketState(l.ID), Listing: listing, Reading: reading}
	}
	return v
}

// ResetForTests is resetLibrariesForTests.
func (r *Registry) ResetForTests(keepKnown bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.added, r.known, r.owned, r.ownedHash = nil, nil, nil, nil
	r.probeCache = map[string]probeEntry{}
	if !keepKnown {
		os.Remove(r.capsFile())
	}
}
