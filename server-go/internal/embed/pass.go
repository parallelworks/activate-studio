package embed

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	_ "modernc.org/sqlite"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/ocrmark"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pytext"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// The meaning phase: indexer/embed.py in Go. Each directory's words (the
// fts5 table the text phase writes) are cut into passages in a gchunks
// table, the passages the cache does not hold are embedded, and each
// directory's gvec vec0 table is written from the cache by gufi_sqlite3
// (which carries sqlite-vec) with the same statements embed.py sends it,
// beside a gvecmodel table naming the model.

const (
	chunkChars    = 1000
	chunkOverlap  = 120
	MaxChunks     = 12
	embedCap      = 800
	embedCapShort = 400
	lembedBatch   = 64
	onnxTask      = 256
	// A minilm384 row of the embed cache with its key's index entry, and
	// what looking a hash up costs against reading one in a scan.
	cacheRowBytes    = 1700
	cacheLookupCost  = 8
	cacheLookupBatch = 500
	// LembedModel is the GGUF model's id, through sqlite-lembed in
	// gufi_sqlite3: the fallback where the ONNX backend cannot run.
	LembedModel = "minilm384"
)

var noEmbedSuffixes = []string{".svg", ".xml", ".html", ".css", ".json", ".csv", ".tsv"}

var documentSuffixes = []string{
	".pdf", ".doc", ".docx", ".odt", ".rtf", ".ppt", ".pptx", ".odp",
	".md", ".markdown", ".txt", ".rst", ".tex", ".org", ".adoc",
	".png", ".jpg", ".jpeg", ".gif", ".webp", ".tif", ".tiff",
	".emlx", ".eml",
}

const provenancePrefix = "<!-- extracted by downmark "

// PassOptions are embed.py's arguments.
type PassOptions struct {
	Index string
	// Model is the GGUF model, for the lembed backend.
	Model string
	// ONNX is the folder with model.onnx and tokenizer.json; minilm-l6
	// beside Model when empty.
	ONNX string
	// Backend is auto, onnx or lembed.
	Backend     string
	MaxTokens   int
	GufiSqlite3 string
	Subdir      string
	NoRecurse   bool
	Jobs        int
	Cache       string
	Prune       bool
	MaxChunks   int
	// DocumentsOnly embeds documents and images only.
	DocumentsOnly bool
	// Scratch is where the pass keeps its scratch files (STUDIO_TMP).
	Scratch string
	// Out gets the lines embed.py prints on stdout; Err those on stderr.
	Out, Err io.Writer
	// Progress gets embed.py's @progress counts.
	Progress func(step string, done, total int)
	// Library is the ONNX Runtime library (FindLibrary() when empty).
	Library string
	// Wait, when set, is called once the backend has started loading and
	// before the index is read: a pass started ahead of its turn waits
	// there. false ends the pass, having read and written nothing
	// (ErrCalledOff).
	Wait func() bool
	// PreviousVectors: a sync's folders may hold the previous index's
	// gchunks, gvec and gvecmodel (WordsOptions.KeepVectors). A file whose
	// kept passages all have their hash, which the text phase clears where
	// it replaces the words they were cut from (ForgetPassages), takes
	// them rather than be read and cut again. Where the kept tables are
	// what a pass wrote, and a pass for the passages there are now would
	// define and fill gvec alike (passages.update), the changed passages
	// and vectors are updated in place; elsewhere they are written whole,
	// and a folder with no passages loses them, as a fresh write has none.
	PreviousVectors bool
	// EmbedModel is the endpoint embedding model the library selects
	// (index.Settings.EmbedModel), e.g. "BAAI/bge-small-en-v1.5". When set,
	// the pass embeds each passage with it as well as the offline model and
	// writes the vectors into each folder's studio_vectors table, named by
	// the model at its own dimensions; the offline pass is unchanged, so a
	// folder keeps its gvec and only gains the model's rank. Empty: the
	// offline model alone, and the tables are as before.
	EmbedModel string
	// Endpoint is the OpenAI-compatible API root the model is served at
	// (STUDIO_EMBED_ENDPOINT); EndpointKey is its bearer token, if any
	// (STUDIO_EMBED_API_KEY).
	Endpoint, EndpointKey string
	// EndpointModels is the deployment's endpoint models
	// (STUDIO_EMBED_MODELS). When non-nil, EmbedModel must be one of them:
	// the search embeds queries with these names alone, so a model not
	// listed would be embedded and never matched. Such a mismatch is
	// reported and the offline model's vectors alone are written.
	EndpointModels []string
	// EndpointBatch is how many passages go per endpoint request (default
	// 32).
	EndpointBatch int
	// EndpointChars is the input limit set in Settings for the endpoint
	// model, in characters: used when the server reports none. 0 is unset.
	EndpointChars int
	// WindowFile is where the window a pass resolves or learns for the
	// endpoint model is kept (embed.WindowFile), so the next pass starts at
	// it and the depth record can tell that it changed. Empty keeps none.
	WindowFile string
}

// ErrCalledOff is a pass that Wait ended before it began.
var ErrCalledOff = errors.New("the pass was called off before it began")

// PassResult is what the pass did (embed.py's --report, and more).
type PassResult struct {
	Model   string `json:"model"`
	Chunks  int    `json:"chunks"`
	Errors  int    `json:"errors"`
	First   string `json:"firstError"`
	Pending int    `json:"-"`
	Tables  int    `json:"-"`
	// Updated counts the folders updated in place.
	Updated int `json:"-"`
	// Embedded is how many of the Pending passages got a vector.
	Embedded int `json:"embedded"`
	// EndpointErrors counts the folders the library's endpoint model could
	// not be written for (or, on the offline model, whose old endpoint
	// vectors could not be dropped). The pass reports them and exits
	// non-zero, so the sync that asked for a model change is not recorded
	// as applied and the next one tries again; the folders' rows are
	// dropped first, so none are read meanwhile.
	EndpointErrors int `json:"endpointErrors,omitempty"`
	// EndpointChars is the window the endpoint model's passages were cut
	// at: the limit its server reports, the one set in Settings, the one a
	// pass learned, or the default.
	EndpointChars int `json:"endpointChars,omitempty"`
}

func prefixOK(name string, suffixes []string) bool {
	low := strings.ToLower(name)
	for _, s := range suffixes {
		if strings.HasSuffix(low, s) {
			return true
		}
	}
	return false
}

// EmbedsFile is embeds_file: never markup, and with documentsOnly only
// documents and images.
func EmbedsFile(name string, documentsOnly bool) bool {
	if prefixOK(name, noEmbedSuffixes) {
		return false
	}
	return !documentsOnly || prefixOK(name, documentSuffixes)
}

// indexText is a words row's text as it is cut into passages: without the
// provenance line, and without downmark's marks on the pages its OCR read,
// which a row written before the words left them out still holds.
func indexText(text string) string {
	if strings.HasPrefix(text, provenancePrefix) {
		nl := strings.IndexByte(text, '\n')
		if nl < 0 {
			return ""
		}
		text = strings.TrimLeft(text[nl+1:], "\n")
	}
	return ocrmark.Strip(text)
}

func isProse(ch rune) bool { return unicode.IsLetter(ch) || pytext.IsSpace(ch) }

var asciiProse = func() (t [utf8.RuneSelf]bool) {
	for c := range t {
		t[c] = isProse(rune(c))
	}
	return t
}()

// Window is how a model reads a passage: Cap is the characters from the
// passage's start it embeds, and Step is how far passage starts advance so
// those heads run into the next passage's with an overlap shared between
// neighbours. A model asked for the whole passage has Cap 0.
type Window struct{ Cap, Step int }

// offlineWindow is all-MiniLM-L6-v2's at the default 256 tokens: it reads
// about 800 characters. Its passages step by the window less the overlap,
// so no character is left between one passage's vector and the next's;
// stepping by the passage length instead would leave the last chunkOverlap
// characters of every head unread.
var offlineWindow = Window{Cap: embedCap, Step: embedCap - chunkOverlap}

// OfflineWindow is the offline model's window: what the Studio's own
// MiniLM reads, and the narrowest window any model is assumed to have.
func OfflineWindow() Window { return offlineWindow }

// PassageChars is the characters a stored passage holds: a full passage's
// length, its last may be shorter.
func PassageChars() int { return chunkChars }

// LegacyWindow is the cut passages had before their hash carried the
// window: passages stepping by their length less the overlap, the same
// 120 characters neighbours share. A hash without a cut version is one of
// those.
func LegacyWindow() Window { return Window{Cap: embedCap, Step: chunkChars - chunkOverlap} }

// CutFromHash is the window a stored passage was cut with, from the cut
// version its gchunks hash starts with (cutVersion). ok is false for a
// hash written before the cut version, which LegacyWindow names.
func CutFromHash(h string) (Window, bool) {
	c := strings.IndexByte(h, ':')
	if c < 0 || h[0] != 'w' {
		return Window{}, false
	}
	dot := strings.IndexByte(h[:c], '.')
	if dot < 0 {
		return Window{}, false
	}
	cap, err1 := strconv.Atoi(h[1:dot])
	step, err2 := strconv.Atoi(h[dot+1 : c])
	if err1 != nil || err2 != nil || cap <= 0 || step <= 0 || step > cap {
		return Window{}, false
	}
	return Window{Cap: cap, Step: step}, true
}

// Tiling reports whether passages tile the text (the embedding endpoint
// preview, docs/EMBEDDING-MODELS.md). Off, the offline model cuts as it
// always did, LegacyWindow with hashes of the model and the head alone, so
// an index made before is kept as it is. A pass learns it from
// STUDIO_EMBED_TILE=1, which the server sets while the preview is on; the
// server sets it from its settings.
var Tiling = func() bool { return os.Getenv("STUDIO_EMBED_TILE") == "1" }

// OfflineCut is the window the offline model's passages are cut with now:
// WindowForTokens while passages tile, else LegacyWindow.
func OfflineCut(maxTokens int) Window {
	if !Tiling() {
		return LegacyWindow()
	}
	return WindowForTokens(maxTokens)
}

// cutMatches reports whether stored hash h was made by window w.
func cutMatches(h string, w Window) bool {
	if w == LegacyWindow() {
		_, tiled := CutFromHash(h)
		return !tiled
	}
	return strings.HasPrefix(h, cutVersion(w)+":")
}

// WindowForTokens is the offline model's window at maxTokens, its cut:
// embedCap characters at the default MaxTokens, proportionally fewer at a
// smaller cut, so the step stays inside what the model actually reads.
func WindowForTokens(maxTokens int) Window {
	if maxTokens <= 0 || maxTokens >= MaxTokens {
		return offlineWindow
	}
	cap := maxTokens * embedCap / MaxTokens
	overlap := cap * chunkOverlap / embedCap
	if cap < 1 {
		cap = 1
	}
	return Window{Cap: cap, Step: max(1, cap-overlap)}
}

// DefaultEndpointChars is what an endpoint model reads when it reports no
// input limit: the offline model's window, so a model no wider than MiniLM
// still sees every character.
const DefaultEndpointChars = embedCap

// WindowForChars is a model's window from the most characters it reads
// (0 is the offline model's), stepped with the same share of overlap.
func WindowForChars(cap int) Window {
	if cap <= 0 {
		return offlineWindow
	}
	overlap := cap * chunkOverlap / embedCap
	return Window{Cap: cap, Step: max(1, cap-overlap)}
}

// EndpointWindow is an endpoint model's window from its input limit in
// characters (0 is DefaultEndpointChars).
func EndpointWindow(limitChars int) Window {
	if limitChars <= 0 {
		limitChars = DefaultEndpointChars
	}
	return WindowForChars(limitChars)
}

// Passages cuts text into passages of w: each is w.Cap characters from its
// start (the last may be shorter) and the next starts w.Step later, so
// every character is in at least one passage. A text no longer than w.Cap
// is one passage; w with Cap 0 is the whole text. It cuts on runes, so a
// model is never sent half a character.
func Passages(text string, w Window) []string {
	if w.Cap <= 0 {
		return []string{text}
	}
	if w.Step <= 0 {
		w.Step = w.Cap
	}
	r := []rune(text)
	var out []string
	for start := 0; start < len(r); start += w.Step {
		end := min(start+w.Cap, len(r))
		out = append(out, string(r[start:end]))
		if end == len(r) {
			break
		}
	}
	return out
}

// Chunk is chunk(): windows of chunkChars characters stepping by the
// offline model's window, those that read as prose, at most limit of them.
// Only the characters the windows reach are decoded: a text can run to
// 500,000 of them. Each passage is a copy, so it doesn't hold the text in
// memory.
func Chunk(text string, limit int) []string {
	return ChunkStep(text, offlineWindow.Step, limit)
}

// ChunkStep is Chunk with the step chosen: passages of chunkChars
// characters stepping step (which must be less than chunkChars), those that
// read as prose, at most limit. The evaluation harness uses it to measure
// other windows; the index cuts with the offline model's.
func ChunkStep(text string, step, limit int) []string {
	if step <= 0 {
		step = offlineWindow.Step
	}
	var out []string
	for start := 0; len(out) < limit && start < len(text); {
		end, next, n, prose, invalid := start, -1, 0, 0, false
		for ; n < chunkChars && end < len(text); n++ {
			if n == step {
				next = end
			}
			if c := text[end]; c < utf8.RuneSelf {
				if asciiProse[c] {
					prose++
				}
				end++
				continue
			}
			ch, w := utf8.DecodeRuneInString(text[end:])
			invalid = invalid || w == 1
			if isProse(ch) {
				prose++
			}
			end += w
		}
		if float64(prose)/float64(n) > 0.6 {
			if invalid {
				// Each byte that isn't UTF-8 is one character, U+FFFD.
				out = append(out, string([]rune(text[start:end])))
			} else {
				out = append(out, strings.Clone(text[start:end]))
			}
		}
		if next < 0 {
			break
		}
		start = next
	}
	return out
}

func headRunes(s string, n int) string {
	i := 0
	for j := range s {
		if i == n {
			return s[:j]
		}
		i++
	}
	return s
}

// cutVersion names a cut's shape: the window its passages were cut with.
// A passage's stored hash carries it, so a sync can tell a passage cut
// before the window tiled the text (or with another window) from one it
// would cut now, and cut that file again.
func cutVersion(w Window) string {
	return fmt.Sprintf("w%d.%d", w.Cap, w.Step)
}

// CutVersion is cutVersion for other packages: the w<cap>.<step> prefix a
// passage's stored hash carries, so a window change re-embeds what was cut
// at another one.
func CutVersion(w Window) string { return cutVersion(w) }

// ChunkHash is the cache key: the model, the cut's shape and the text that
// is embedded, the window from the passage's start.
func ChunkHash(model string, w Window, text string) string {
	if w == LegacyWindow() {
		// The hash an index made before the cut version holds.
		h := sha1.Sum([]byte(model + "\x00" + headRunes(text, embedCap)))
		return hex.EncodeToString(h[:])
	}
	text = headRunes(text, w.Cap)
	h := sha1.Sum([]byte(model + "\x00" + cutVersion(w) + "\x00" + text))
	return cutVersion(w) + ":" + hex.EncodeToString(h[:])
}

func sqlStr(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

type passProgress struct {
	mu          sync.Mutex
	fn          func(step string, done, total int)
	step        string
	done, total int
	last        time.Time
}

func (p *passProgress) emit(force bool) {
	if p.fn == nil {
		return
	}
	if now := time.Now(); force || now.Sub(p.last) >= 250*time.Millisecond {
		p.last = now
		p.fn(p.step, p.done, p.total)
	}
}

func (p *passProgress) start(step string, total int) {
	p.mu.Lock()
	p.step, p.total, p.done = step, total, 0
	p.emit(true)
	p.mu.Unlock()
}

func (p *passProgress) add(n int) {
	p.mu.Lock()
	p.done += n
	p.emit(false)
	p.mu.Unlock()
}

func openDB(file string, readOnly bool) (*sql.DB, error) {
	dsn := sqliteuri.File(file, "_pragma=busy_timeout(60000)")
	if readOnly {
		dsn += "&mode=ro"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// OpenCache opens (making it) the embedding cache.
func OpenCache(file string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", sqliteuri.File(file, "_pragma=busy_timeout(120000)&_pragma=synchronous(OFF)"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	// A rowid table on 8 KB pages: a 1.6 KB row fits its page five times,
	// where WITHOUT ROWID spilled each vector to an overflow page of its own
	// (4.7 KB a vector). page_size takes effect on a new file or a VACUUM.
	// Best effort: a read-only cache keeps its pages, and is read as it is.
	db.Exec("PRAGMA page_size=8192")
	if _, err := db.Exec("CREATE TABLE IF NOT EXISTS emb (h TEXT PRIMARY KEY, v BLOB)"); err != nil {
		db.Close()
		return nil, err
	}
	if err := migrateCache(db); err != nil {
		db.Close()
		return nil, err
	}
	if posixaccess.FileLevel() {
		// Under a root build, root's alone, as the extract cache is.
		os.Chmod(file, 0o600)
	}
	return db, nil
}

// migrateCache moves a cache made as WITHOUT ROWID into the rowid table,
// once, and gives the space back.
func migrateCache(db *sql.DB) error {
	ctx := context.Background()
	c, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	isOld := func() bool {
		var ddl string
		c.QueryRowContext(ctx, "SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'emb'").Scan(&ddl)
		return strings.Contains(strings.ToUpper(ddl), "WITHOUT ROWID")
	}
	if !isOld() {
		// A move whose VACUUM was cut off (the process stopped, the disk
		// filled) left the old table's pages free on 4 KB pages: vacuum
		// again while they are most of the file.
		var free, pages, size int64
		c.QueryRowContext(ctx, "PRAGMA freelist_count").Scan(&free)
		c.QueryRowContext(ctx, "PRAGMA page_count").Scan(&pages)
		c.QueryRowContext(ctx, "PRAGMA page_size").Scan(&size)
		if size < 8192 && free*2 > pages {
			c.ExecContext(ctx, "VACUUM")
		}
		return nil
	}
	// A cache this process may not write is read as it is: the old layout
	// reads and looks up the same.
	readOnly := func(err error) bool { return strings.Contains(err.Error(), "readonly") }
	if _, err := c.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		if readOnly(err) {
			return nil
		}
		return err
	}
	if !isOld() { // another process moved it while this one waited
		_, err := c.ExecContext(ctx, "COMMIT")
		return err
	}
	for _, s := range []string{
		"CREATE TABLE emb_rowid (h TEXT PRIMARY KEY, v BLOB)",
		"INSERT INTO emb_rowid (h, v) SELECT h, v FROM emb",
		"DROP TABLE emb",
		"ALTER TABLE emb_rowid RENAME TO emb",
	} {
		if _, err := c.ExecContext(ctx, s); err != nil {
			c.ExecContext(ctx, "ROLLBACK")
			if readOnly(err) {
				return nil
			}
			return err
		}
	}
	if _, err := c.ExecContext(ctx, "COMMIT"); err != nil {
		return err
	}
	// Best effort: a file another process is reading keeps its size, its
	// free pages taken by the vectors to come.
	c.ExecContext(ctx, "VACUUM")
	return nil
}

// TreeModels is how many directories under an index hold vectors of each
// model (a directory with gvec and no gvecmodel holds minilm384).
func TreeModels(root string) map[string]int {
	counts := map[string]int{}
	for _, f := range dbFiles(root, false) {
		db, err := openDB(f, true)
		if err != nil {
			continue
		}
		func() {
			defer db.Close()
			names := map[string]bool{}
			rows, err := db.Query("SELECT name FROM sqlite_master WHERE name IN ('gvec', 'gvecmodel')")
			if err != nil {
				return
			}
			for rows.Next() {
				var n string
				rows.Scan(&n)
				names[n] = true
			}
			rows.Close()
			if !names["gvec"] {
				return
			}
			model := LembedModel
			if names["gvecmodel"] {
				var m sql.NullString
				if db.QueryRow("SELECT model FROM gvecmodel LIMIT 1").Scan(&m) == nil && m.String != "" {
					model = m.String
				}
			}
			counts[model]++
		}()
	}
	return counts
}

// dbFiles are the db.db files under root, top down with folders sorted
// (os.walk's order); with noRecurse, root's own.
func dbFiles(root string, noRecurse bool) []string {
	var out []string
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() && p != root {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if noRecurse && p != root {
				return fs.SkipDir
			}
			if st, err := os.Stat(filepath.Join(p, "db.db")); err == nil && !st.IsDir() {
				out = append(out, filepath.Join(p, "db.db"))
			}
		}
		return nil
	})
	return out
}

type backendChoice struct {
	backend, model, onnxDir, why string
}

func chooseBackend(o *PassOptions) (backendChoice, error) {
	onnxDir := o.ONNX
	if onnxDir == "" && o.Model != "" {
		onnxDir = filepath.Join(filepath.Dir(o.Model), "minilm-l6")
	}
	if o.Backend != "lembed" {
		why := Unavailable(onnxDir)
		if why == "" {
			return backendChoice{"onnx", ModelIDFor(o.MaxTokens), onnxDir, ""}, nil
		}
		if o.Backend == "onnx" {
			return backendChoice{}, fmt.Errorf("the ONNX backend cannot run: %s", why)
		}
		return backendChoice{"lembed", LembedModel, "", why}, nil
	}
	return backendChoice{"lembed", LembedModel, "", ""}, nil
}

// OnnxLayout is the sessions and threads each for a thread budget: a few
// of several threads, which embed as fast as one per thread and keep
// fewer copies of the model in memory (embed.py's onnx_layout).
func OnnxLayout(jobs int) (sessions, threads int) {
	sessions = max(1, min(8, jobs/4))
	return sessions, max(1, jobs/sessions)
}

type chunkRow struct {
	tinode, fname string
	seq           int
	text, h       string
}

// pend is a passage to embed: its hash and where chunkDB wrote it. A pass
// holds only these, and reads texts back a task at a time, since every
// passage's text at once grows with the library. alt holds other locations
// of the same passage, tried when reading back fails at db/cid: the first
// location's text changed or is gone, while an unchanged duplicate still
// carries the passage.
type pend struct {
	h   string
	db  int // index into the pass's dbs
	cid int64
	alt []alt
}

type alt struct {
	db  int
	cid int64
}

// pendingTexts reads part's passages back from their gchunks, as embedded
// (win's cut from each passage's start), with the entries they belong to.
// A passage that can't be read, or whose hash isn't the one it was queued
// under (the folder was indexed again meanwhile), is left out of this part
// and reported; the rest of its folder's passages are kept. A folder that
// can't be opened leaves out all of its passages, as a folder whose vectors
// can't be written does.
func pendingTexts(dbs []string, model string, win Window, part []pend) (texts []string, got []pend, errs []string) {
	for lo := 0; lo < len(part); {
		hi := lo + 1
		for hi < len(part) && part[hi].db == part[lo].db {
			hi++
		}
		file := dbs[part[lo].db]
		if err := func() error {
			db, err := openDB(file, true)
			if err != nil {
				return err
			}
			defer db.Close()
			st, err := db.Prepare("SELECT ctext FROM gchunks WHERE cid = ?")
			if err != nil {
				return err
			}
			defer st.Close()
			for _, x := range part[lo:hi] {
				t, err := readPend(st, dbs, x, model, win)
				if err != nil {
					errs = append(errs, fmt.Sprintf("%s: passage %d: %v", file, x.cid, err))
					continue
				}
				texts = append(texts, headRunes(t, win.Cap))
				got = append(got, x)
			}
			return nil
		}(); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", file, err))
		}
		lo = hi
	}
	return texts, got, errs
}

// readPend is the passage x's text as it was chunked, from its own or an
// alternate location: a passage that changed at the first is read at
// another that holds it unchanged.
func readPend(st *sql.Stmt, dbs []string, x pend, model string, win Window) (string, error) {
	var t string
	err := st.QueryRow(x.cid).Scan(&t)
	if err == nil && ChunkHash(model, win, t) == x.h {
		return t, nil
	}
	for _, a := range x.alt {
		if a.db == x.db && a.cid == x.cid {
			continue
		}
		adb, err := openDB(dbs[a.db], true)
		if err != nil {
			continue
		}
		var at string
		qerr := adb.QueryRow("SELECT ctext FROM gchunks WHERE cid = ?", a.cid).Scan(&at)
		adb.Close()
		if qerr == nil && ChunkHash(model, win, at) == x.h {
			return at, nil
		}
	}
	if err != nil {
		return "", err
	}
	return "", errors.New("changed during the pass")
}

// Pass is embed.py's main(): it returns an error where embed.py exits
// non-zero; errors embedding single passages are counted, not returned.
func Pass(ctx context.Context, o PassOptions) (PassResult, error) {
	if o.Out == nil {
		o.Out = io.Discard
	}
	if o.Err == nil {
		o.Err = io.Discard
	}
	if o.Jobs <= 0 {
		o.Jobs = max(1, runtime.NumCPU())
	}
	if o.MaxTokens == 0 {
		o.MaxTokens = MaxTokens
	}
	if o.MaxChunks == 0 {
		o.MaxChunks = MaxChunks
	}
	o.MaxChunks = max(1, o.MaxChunks)
	if o.Backend == "" {
		o.Backend = "auto"
	}
	// A library set to an endpoint model that the deployment's search does
	// not embed queries with, or with no endpoint configured, would write
	// nothing a search could match; say so and write the offline model's
	// vectors alone, as a pass without the setting does.
	if o.EmbedModel != "" {
		switch {
		case o.EndpointModels != nil && !slices.Contains(o.EndpointModels, o.EmbedModel):
			fmt.Fprintf(o.Err, "embed error: %s is the library's embedding model, but it is not one of the deployment's embedding models (STUDIO_EMBED_MODELS); the offline model's vectors alone are written\n", o.EmbedModel)
			o.EmbedModel = ""
		case o.Endpoint == "":
			fmt.Fprintf(o.Err, "embed error: %s is the library's embedding model, but no embeddings endpoint is configured (STUDIO_EMBED_ENDPOINT); the offline model's vectors alone are written\n", o.EmbedModel)
			o.EmbedModel = ""
		}
	}
	// Choosing the backend loads the ONNX Runtime library (tens of ms), so
	// it runs while the folders' texts are read and cut into passages;
	// nothing is written, or printed, before it is chosen.
	backend := chooseLater(o)
	if o.Wait != nil && !o.Wait() {
		return PassResult{}, ErrCalledOff
	}
	if o.Subdir != "" || o.NoRecurse {
		if models := TreeModels(o.Index); len(models) > 0 {
			bc, err := backend()
			if err != nil {
				return PassResult{}, err
			}
			var others []string
			for m := range models {
				if m != bc.model {
					others = append(others, m)
				}
			}
			if len(others) > 0 {
				sort.Strings(others)
				fmt.Fprintf(o.Out, "the index holds vectors of %s: embedding all of it with %s\n", strings.Join(others, ", "), bc.model)
				o.Subdir, o.NoRecurse = "", false
			}
		}
	}
	walkRoot := o.Index
	if o.Subdir != "" {
		walkRoot = filepath.Join(o.Index, o.Subdir)
	}
	dbs := dbFiles(walkRoot, o.NoRecurse)
	scratch, err := os.MkdirTemp(o.Scratch, "embed-")
	if err != nil {
		if _, berr := backend(); berr != nil {
			return PassResult{}, berr
		}
		return PassResult{}, err
	}
	defer os.RemoveAll(scratch)
	return run(ctx, o, backend, dbs, scratch)
}

// chooseLater starts choosing the backend; the function it returns waits
// for the choice and, the first time, reports it as embed.py does.
func chooseLater(o PassOptions) func() (backendChoice, error) {
	var bc backendChoice
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		bc, err = chooseBackend(&o)
		if err == nil && bc.backend == "lembed" && o.Model == "" {
			err = fmt.Errorf("no embedding model: --model names none, and the ONNX backend cannot run (%s)", bc.why)
		}
	}()
	var once sync.Once
	return func() (backendChoice, error) {
		<-done
		once.Do(func() {
			if err != nil {
				return
			}
			note := ""
			if bc.why != "" && bc.backend == "lembed" {
				note = ", " + bc.why
			}
			fmt.Fprintf(o.Out, "model: %s (%s%s)\n", bc.model, bc.backend, note)
		})
		return bc, err
	}
}

func run(ctx context.Context, o PassOptions, backend func() (backendChoice, error), dbs []string, scratch string) (PassResult, error) {
	prog := &passProgress{fn: o.Progress}
	cachePath := o.Cache
	if cachePath == "" {
		cachePath = filepath.Join(scratch, "cache.db")
	}

	// Each directory's words are read and cut into passages, several at a
	// time, while the backend is chosen; then their gchunks are written.
	type chunked struct {
		written
		err error
	}
	results := make([]chunked, len(dbs))
	// model is set, or stop, before ready is closed.
	var model string
	stop := false
	ready := make(chan struct{})
	var wg sync.WaitGroup
	launched := make(chan struct{})
	go func() {
		defer close(launched)
		sem := make(chan struct{}, min(o.Jobs, 8))
		for i, f := range dbs {
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer wg.Done()
				defer func() { <-sem }()
				p, err := readPassages(f, o)
				<-ready
				if err == nil && !stop {
					results[i].written, err = p.write(model, o.PreviousVectors)
				}
				p.close()
				results[i].err = err
			}()
		}
	}()
	abandon := func(err error) (PassResult, error) {
		stop = true
		close(ready)
		<-launched
		wg.Wait()
		return PassResult{}, err
	}
	bc, err := backend()
	if err != nil {
		return abandon(err)
	}
	cache, err := OpenCache(cachePath)
	if err != nil {
		return abandon(err)
	}
	defer cache.Close()

	prog.start("chunk", 0)
	model = bc.model
	close(ready)
	<-launched
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return PassResult{}, err
	}
	used := map[string]bool{}
	for i, r := range results {
		if r.err != nil {
			return PassResult{}, fmt.Errorf("%s: %w", dbs[i], r.err)
		}
		for _, h := range r.hs {
			used[h] = true
		}
	}
	var cacheBytes int64
	if st, err := os.Stat(cachePath); err == nil {
		cacheBytes = st.Size()
	}
	known, err := cachedHashes(cache, used, cacheBytes)
	cache.Close()
	if err != nil {
		return PassResult{}, err
	}
	nChunks, updated, updatedVectors := 0, 0, 0
	var withChunks []string
	vectors := map[string]int{}
	// updates holds the vector lines of each folder updated in place whose
	// vectors changed; one whose vectors did not is not written at all.
	updates := map[string][]string{}
	var pending []pend
	queued := map[string]int{}
	for i, r := range results {
		nChunks += len(r.hs)
		switch {
		case r.inPlace:
			updated++
			// A passage embedded in this pass gets the vector a fresh
			// write would read from the cache, the same text or not.
			redo := slices.Clone(r.redo)
			for j, h := range r.hs {
				if !known[h] && !slices.Contains(r.redo, int64(j+1)) {
					redo = append(redo, int64(j+1))
				}
			}
			slices.Sort(redo)
			if len(redo) > 0 || r.old > len(r.hs) {
				withChunks = append(withChunks, dbs[i])
				vectors[dbs[i]] = len(r.hs)
				updates[dbs[i]] = vectorUpdates(redo, r.hs, r.old)
				updatedVectors += len(redo) + max(0, r.old-len(r.hs))
			}
		case len(r.hs) > 0 || r.hasVec:
			withChunks = append(withChunks, dbs[i])
			vectors[dbs[i]] = len(r.hs)
		}
		for j, h := range r.hs {
			if known[h] {
				continue
			}
			cid := int64(j + 1)
			if k, ok := queued[h]; ok {
				pending[k].alt = append(pending[k].alt, alt{i, cid})
				continue
			}
			queued[h] = len(pending)
			pending = append(pending, pend{h: h, db: i, cid: cid})
		}
	}
	nPending := len(pending)
	fmt.Fprintf(o.Out, "chunked: %d chunks across %d dbs, %d to embed, %d from the cache\n", nChunks, len(dbs), nPending, nChunks-nPending)

	var errs []string
	var errMu sync.Mutex
	addErr := func(s string) { errMu.Lock(); errs = append(errs, s); errMu.Unlock() }
	env := append(os.Environ(), "OMP_THREAD_LIMIT=1")
	sqlite3 := func(script string) (bool, string) {
		cctx, cancel := context.WithTimeout(ctx, time.Hour)
		defer cancel()
		cmd := exec.CommandContext(cctx, o.GufiSqlite3)
		cmd.Stdin = strings.NewReader(script)
		cmd.Env = env
		var stderr strings.Builder
		cmd.Stderr = &stderr
		cmd.Stdout = io.Discard
		err := cmd.Run()
		msg := strings.TrimSpace(stderr.String())
		ok := err == nil && !strings.Contains(stderr.String(), "Error")
		if cctx.Err() == context.DeadlineExceeded {
			return false, "timed out"
		}
		if len(msg) > 300 {
			msg = msg[len(msg)-300:]
		}
		if msg == "" {
			code := -1
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				code = ee.ExitCode()
			} else if err == nil {
				code = 0
			}
			msg = fmt.Sprintf("exit %d", code)
		}
		return ok, msg
	}

	embedded := 0
	switch {
	case nPending > 0 && bc.backend == "onnx":
		prog.start("embed", nPending)
		sessions, threads := OnnxLayout(o.Jobs)
		// A session past the number of tasks would only be loaded. Each
		// task runs on one session with the layout's threads, so its
		// vectors do not depend on how many sessions there are.
		sessions = min(sessions, (nPending+onnxTask-1)/onnxTask)
		embedders := make([]*Embedder, sessions)
		loadErrs := make([]error, sessions)
		var lw sync.WaitGroup
		for i := range sessions {
			lw.Add(1)
			go func() {
				defer lw.Done()
				embedders[i], loadErrs[i] = New(bc.onnxDir, Options{Threads: threads, MaxTokens: o.MaxTokens, Library: o.Library, SideBySide: sessions > 1})
			}()
		}
		lw.Wait()
		for _, err := range loadErrs {
			if err == nil {
				continue
			}
			for _, x := range embedders {
				if x != nil {
					x.Close()
				}
			}
			return PassResult{}, fmt.Errorf("the ONNX embedding processes stopped: %w", err)
		}
		cache, err := OpenCache(cachePath)
		if err != nil {
			return PassResult{}, err
		}
		type done struct {
			n    int
			rows [][2]any
			err  error
		}
		tasks := make(chan [2]int)
		out := make(chan done)
		var ewg sync.WaitGroup
		for _, e := range embedders {
			ewg.Add(1)
			go func() {
				defer ewg.Done()
				for t := range tasks {
					texts, got, rerrs := pendingTexts(dbs, bc.model, OfflineCut(o.MaxTokens), pending[t[0]:t[1]])
					for _, m := range rerrs {
						addErr(m)
					}
					d := done{n: t[1] - t[0]}
					if len(texts) > 0 {
						var blobs [][]byte
						blobs, d.err = e.Embed(texts)
						if d.err == nil {
							for i, p := range got {
								d.rows = append(d.rows, [2]any{p.h, blobs[i]})
							}
						}
					}
					out <- d
				}
			}()
		}
		go func() {
		feed:
			for lo := 0; lo < nPending; lo += onnxTask {
				select {
				case tasks <- [2]int{lo, min(lo+onnxTask, nPending)}:
				case <-ctx.Done():
					break feed
				}
			}
			close(tasks)
			ewg.Wait()
			close(out)
		}()
		var firstErr error
		for d := range out {
			if d.err != nil {
				if firstErr == nil {
					firstErr = d.err
				}
				continue
			}
			if err := insertRows(cache, d.rows); err != nil {
				if firstErr == nil {
					firstErr = err
				}
			} else {
				embedded += len(d.rows)
			}
			prog.add(d.n)
		}
		cache.Close()
		for _, e := range embedders {
			e.Close()
		}
		if firstErr != nil {
			return PassResult{}, fmt.Errorf("the ONNX embedding processes stopped: %w", firstErr)
		}
		if err := ctx.Err(); err != nil {
			return PassResult{}, err
		}
	case nPending > 0:
		prog.start("embed", nPending)
		if why := lembedUnusable(o.Model, sqlite3); why != "" {
			if bc.why != "" {
				why = "the ONNX backend cannot run (" + bc.why + "), and neither can its fallback: " + why
			}
			addErr(why)
			break
		}
		// The pending passages in a table gufi_sqlite3 reads, rowid from 1.
		pdb := filepath.Join(scratch, "pending.db")
		p, err := sql.Open("sqlite", sqliteuri.File(pdb, "_pragma=synchronous(OFF)&_pragma=journal_mode(OFF)"))
		if err != nil {
			return PassResult{}, err
		}
		p.SetMaxOpenConns(1)
		if _, err := p.Exec("CREATE TABLE pending (h TEXT PRIMARY KEY, t TEXT)"); err != nil {
			p.Close()
			return PassResult{}, err
		}
		tx, _ := p.Begin()
		st, _ := tx.Prepare("INSERT OR IGNORE INTO pending (h, t) VALUES (?, ?)")
		for lo := 0; lo < nPending; lo += onnxTask {
			texts, got, rerrs := pendingTexts(dbs, bc.model, OfflineCut(o.MaxTokens), pending[lo:min(lo+onnxTask, nPending)])
			for _, m := range rerrs {
				addErr(m)
			}
			for i, x := range got {
				st.Exec(x.h, texts[i])
			}
		}
		st.Close()
		tx.Commit()
		p.Close()
		var embedRange func(lo, hi, cap int, out string) bool
		embedRange = func(lo, hi, cap int, out string) bool {
			script := strings.Join([]string{
				lembedLoad(o.Model),
				fmt.Sprintf("ATTACH %s AS p;", sqlStr(pdb)),
				fmt.Sprintf("ATTACH %s AS o;", sqlStr(out)),
				"PRAGMA o.synchronous=OFF;",
				"CREATE TABLE IF NOT EXISTS o.e (h TEXT PRIMARY KEY, v BLOB);",
				fmt.Sprintf("INSERT OR REPLACE INTO o.e SELECT h, lembed('%s', substr(t, 1, %d)) FROM p.pending WHERE rowid BETWEEN %d AND %d;", LembedModel, cap, lo, hi),
			}, "\n")
			ok, msg := sqlite3(script)
			if ok {
				return true
			}
			if ctx.Err() != nil {
				return false
			}
			if lo < hi {
				mid := (lo + hi) / 2
				a := embedRange(lo, mid, cap, out)
				b := embedRange(mid+1, hi, cap, out)
				return a && b
			}
			if cap != embedCapShort {
				return embedRange(lo, hi, embedCapShort, out)
			}
			addErr(fmt.Sprintf("chunk %d: %s", lo, msg))
			return false
		}
		slots := make(chan int, o.Jobs)
		for i := range o.Jobs {
			slots <- i
		}
		var lw sync.WaitGroup
		for lo := 1; lo <= nPending; lo += lembedBatch {
			if ctx.Err() != nil {
				break
			}
			slot := <-slots
			lw.Add(1)
			go func() {
				defer lw.Done()
				defer func() { slots <- slot }()
				hi := min(lo+lembedBatch-1, nPending)
				embedRange(lo, hi, offlineWindow.Cap, filepath.Join(scratch, fmt.Sprintf("out-%d.db", slot)))
				prog.add(hi - lo + 1)
			}()
		}
		lw.Wait()
		if err := ctx.Err(); err != nil {
			return PassResult{}, err
		}
		cache, err := OpenCache(cachePath)
		if err != nil {
			return PassResult{}, err
		}
		outs, _ := filepath.Glob(filepath.Join(scratch, "out-*.db"))
		sort.Strings(outs)
		for _, out := range outs {
			if _, err := cache.Exec("ATTACH " + sqlStr(out) + " AS o"); err != nil {
				addErr(fmt.Sprintf("%s: %v", filepath.Base(out), err))
				continue
			}
			if r, err := cache.Exec("INSERT OR IGNORE INTO emb (h, v) SELECT h, v FROM o.e"); err != nil {
				addErr(fmt.Sprintf("%s: %v", filepath.Base(out), err))
			} else if n, err := r.RowsAffected(); err == nil {
				embedded += int(n)
			}
			cache.Exec("DETACH o")
		}
		cache.Close()
	}

	// Each directory's vector table from the cache, 25 directories per
	// gufi_sqlite3 process. Its step counts folders, the one before it
	// passages: one total of both named more files than the library has.
	prog.start("write", len(withChunks))
	cacheDB := sqlStr(cachePath)
	wrap := func(dbfile string, body ...string) []string {
		return append(append([]string{fmt.Sprintf("ATTACH %s AS d;", sqlStr(dbfile)), "PRAGMA d.synchronous=OFF;", "BEGIN;"}, body...), "COMMIT;", "DETACH d;")
	}
	wholeLines := func(dbfile string) []string {
		lines := wrap(dbfile,
			"DROP TABLE IF EXISTS d.gvec;",
			"CREATE VIRTUAL TABLE d.gvec USING "+gvecUsing(vectors[dbfile])+";",
			"INSERT INTO d.gvec(cid, fp384) SELECT g.cid, e.v FROM d.gchunks g JOIN c.emb e ON e.h = g.h;",
			"DROP TABLE IF EXISTS d.gvecmodel;",
			"CREATE TABLE d.gvecmodel (model TEXT);",
			fmt.Sprintf("INSERT INTO d.gvecmodel VALUES (%s);", sqlStr(bc.model)),
		)
		if !o.PreviousVectors {
			return lines
		}
		// A sync's own tree drops the vectors it kept in a transaction of
		// their own: SQLite journals a page freed and reused within one
		// transaction, and the new vectors take the old ones' pages.
		return slices.Insert(lines, 2, "DROP TABLE IF EXISTS d.gvec;", "DROP TABLE IF EXISTS d.gvecmodel;")
	}
	dirLines := func(dbfile string) []string {
		if u := updates[dbfile]; u != nil {
			return wrap(dbfile, u...)
		}
		return wholeLines(dbfile)
	}
	var groups [][]string
	for i := 0; i < len(withChunks); i += 25 {
		groups = append(groups, withChunks[i:min(i+25, len(withChunks))])
	}
	gsem := make(chan struct{}, max(1, min(o.Jobs, 8)))
	var gw sync.WaitGroup
	for _, g := range groups {
		if ctx.Err() != nil {
			break
		}
		gw.Add(1)
		gsem <- struct{}{}
		go func() {
			defer gw.Done()
			defer func() { <-gsem }()
			lines := []string{fmt.Sprintf("ATTACH %s AS c;", cacheDB)}
			for _, f := range g {
				lines = append(lines, dirLines(f)...)
			}
			if ok, _ := sqlite3(strings.Join(lines, "\n")); !ok && ctx.Err() == nil {
				for _, f := range g {
					one := append([]string{lines[0]}, dirLines(f)...)
					ok1, err1 := sqlite3(strings.Join(one, "\n"))
					if !ok1 && updates[f] != nil && ctx.Err() == nil {
						ok1, err1 = sqlite3(strings.Join(append([]string{lines[0]}, wholeLines(f)...), "\n"))
					}
					if !ok1 {
						addErr(fmt.Sprintf("%s: %s", f, err1))
						// Its passages were written, and its old vectors
						// may still be there: kept by a sync, or the live
						// index's, where a change of the meaning depth
						// writes. None of them may stay.
						if err := dropVectorsOf(f); err != nil {
							addErr(fmt.Sprintf("%s: %v", f, err))
						}
					}
				}
			}
			prog.add(len(g))
		}()
	}
	gw.Wait()
	if err := ctx.Err(); err != nil {
		return PassResult{}, err
	}

	// The library's endpoint model, beside the offline model: its vectors
	// go into each folder's studio_vectors, which the walk reads per
	// configured model. A folder it cannot embed loses the vectors it had,
	// so nothing stale is read, and the pass fails so the next sync tries
	// again. On the offline model, a folder that still has endpoint vectors
	// (the setting was cleared) loses them.
	endpointErrors := 0
	endpointChars := 0
	if o.EmbedModel != "" {
		ws := newEndpointWindow(ctx, o)
		// On the error stream so the Studio's index log carries it: a
		// build logs the child's stdout, a library's index logs its stderr.
		fmt.Fprintf(o.Err, "endpoint: %s reads at most %d characters (%s)\n", o.EmbedModel, ws.cap(), ws.why)
		prog.start("endpoint", len(dbs))
		keys := map[string]bool{}
		n, perrs, perr := endpointPass(ctx, o, dbs, cachePath, keys, ws)
		// A refusal the pass could not answer narrows the window; the
		// library is cut again at the size that fits, and again if that
		// pass learns a smaller one, so no folder keeps vectors of a wider
		// cut and none is left without them.
		for i, last := 0, ws.start; i < 3; i++ {
			now := ws.cap()
			if now >= last {
				break
			}
			fmt.Fprintf(o.Err, "endpoint: %s refused passages longer than it reads; cutting the whole library again at %d characters\n", o.EmbedModel, now)
			last = now
			keys = map[string]bool{}
			n, perrs, perr = endpointPass(ctx, o, dbs, cachePath, keys, ws)
		}
		for k := range keys {
			used[k] = true
		}
		for _, e := range perrs {
			addErr(e)
		}
		if perr != nil {
			addErr(perr.Error())
		}
		endpointErrors = len(perrs)
		if perr != nil {
			endpointErrors++
		}
		if err := ctx.Err(); err != nil {
			return PassResult{}, err
		}
		endpointChars = ws.cap()
		// On the error stream, like the window lines: a library's index run
		// logs its child's stderr, so its log says how many passages got the
		// model's vectors and at which cut.
		fmt.Fprintf(o.Err, "endpoint: %d passages with %s, cut at %d characters\n", n, o.EmbedModel, endpointChars)
		prog.add(len(dbs))
	} else {
		dropped, cerrs := clearStudioVectors(ctx, dbs)
		for _, e := range cerrs {
			addErr(e)
		}
		endpointErrors = len(cerrs)
		if err := ctx.Err(); err != nil {
			return PassResult{}, err
		}
		if dropped > 0 {
			fmt.Fprintf(o.Out, "endpoint: cleared %d folders\n", dropped)
		}
	}

	if o.Prune && o.Cache != "" && o.Subdir == "" && !o.NoRecurse {
		cache, err := OpenCache(cachePath)
		if err == nil {
			gone, err := pruneCache(cache, used)
			cache.Close()
			if err == nil && gone > 0 {
				fmt.Fprintf(o.Out, "pruned %d unused cache entries\n", gone)
			}
		}
	}
	prog.mu.Lock()
	if nPending > 0 {
		// The phase is remembered by the passages it embedded.
		prog.step, prog.done, prog.total = "embed", nPending, nPending
	}
	prog.emit(true)
	prog.mu.Unlock()
	for i, e := range errs {
		if i == 10 {
			break
		}
		fmt.Fprintln(o.Err, "embed error:", e)
	}
	fmt.Fprintf(o.Out, "embedded: %d new chunks with %s, %d directory tables written, %d errors\n", embedded, bc.model, len(withChunks), len(errs))
	if o.PreviousVectors {
		fmt.Fprintf(o.Out, "updated in place: %d directory tables, %d vectors\n", updated, updatedVectors)
	}
	res := PassResult{Model: bc.model, Chunks: nChunks, Errors: len(errs), Pending: nPending, Embedded: embedded, Tables: len(withChunks), Updated: updated, EndpointErrors: endpointErrors, EndpointChars: endpointChars}
	if len(errs) > 0 {
		res.First = headRunes(errs[0], 300)
	}
	if embedded < nPending {
		why := res.First
		if why == "" {
			why = "no vector came back for them"
		}
		fmt.Fprintf(o.Out, "not embedded: %d chunks: %s\n", nPending-embedded, why)
	}
	return res, nil
}

// lembedLoad is the statement that loads the GGUF model into sqlite-lembed.
func lembedLoad(model string) string {
	return fmt.Sprintf("INSERT INTO temp.lembed_models(name, model) SELECT '%s', lembed_model_from_file(%s);", LembedModel, sqlStr(model))
}

// lembedUnusable is why the lembed backend cannot embed here, or "": no
// GGUF model, or a gufi_sqlite3 without sqlite-lembed (GUFI's lean build).
// Either fails every passage alike, so it is asked once, before them.
func lembedUnusable(model string, sqlite3 func(script string) (bool, string)) string {
	if st, err := os.Stat(model); err != nil || st.IsDir() {
		return "there is no GGUF model for sqlite-lembed at " + model
	}
	ok, msg := sqlite3(lembedLoad(model))
	switch {
	case ok:
		return ""
	case strings.Contains(msg, "no such table: temp.lembed_models"):
		return "this gufi_sqlite3 has no sqlite-lembed"
	}
	return "sqlite-lembed cannot load " + model + ": " + msg
}

// vec0ChunkSize fits a folder's vector table to its vectors: vec0 writes a
// whole chunk, 1,024 vectors (1.5 MB) by default, for the first one.
// extdb.vecChunkSize applies the same rule to ext_vectors in the shards.
func vec0ChunkSize(n int) int { return min(1024, max(8, (n+7)/8*8)) }

// cachedHashes is which of need the cache holds. A sync of one folder looks
// up its few hashes in a cache that can hold millions; a pass that needs a
// good share of the cache reads it through once, which is cheaper than
// looking each one up.
func cachedHashes(cache *sql.DB, need map[string]bool, cacheBytes int64) (map[string]bool, error) {
	known := map[string]bool{}
	if len(need) == 0 {
		return known, nil
	}
	if int64(len(need))*cacheLookupCost >= cacheBytes/cacheRowBytes {
		rows, err := cache.Query("SELECT h FROM emb")
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var h string
			rows.Scan(&h)
			if need[h] {
				known[h] = true
			}
		}
		return known, nil
	}
	hs := make([]string, 0, len(need))
	for h := range need {
		hs = append(hs, h)
	}
	sort.Strings(hs)
	for lo := 0; lo < len(hs); lo += cacheLookupBatch {
		part := hs[lo:min(lo+cacheLookupBatch, len(hs))]
		args := make([]any, len(part))
		for i, h := range part {
			args[i] = h
		}
		rows, err := cache.Query("SELECT h FROM emb WHERE h IN (?"+strings.Repeat(",?", len(part)-1)+")", args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var h string
			rows.Scan(&h)
			known[h] = true
		}
		rows.Close()
	}
	return known, nil
}

func insertRows(cache *sql.DB, rows [][2]any) error {
	tx, err := cache.Begin()
	if err != nil {
		return err
	}
	st, err := tx.Prepare("INSERT OR REPLACE INTO emb (h, v) VALUES (?, ?)")
	if err != nil {
		tx.Rollback()
		return err
	}
	for _, r := range rows {
		if _, err := st.Exec(r[0], r[1]); err != nil {
			st.Close()
			tx.Rollback()
			return err
		}
	}
	st.Close()
	return tx.Commit()
}

func pruneCache(cache *sql.DB, used map[string]bool) (int64, error) {
	conn, err := cache.Conn(context.Background())
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	ctx := context.Background()
	if _, err := conn.ExecContext(ctx, "CREATE TEMP TABLE used (h TEXT PRIMARY KEY)"); err != nil {
		return 0, err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	st, _ := tx.Prepare("INSERT OR IGNORE INTO temp.used VALUES (?)")
	for h := range used {
		st.Exec(h)
	}
	st.Close()
	r, err := tx.Exec("DELETE FROM emb WHERE h NOT IN (SELECT h FROM temp.used)")
	if err != nil {
		tx.Rollback()
		return 0, err
	}
	n, _ := r.RowsAffected()
	return n, tx.Commit()
}

// chunkDB writes one directory's gchunks table.
func chunkDB(file, model string, o PassOptions) (hasVec bool, hs []string, err error) {
	p, err := readPassages(file, o)
	defer p.close()
	if err != nil {
		return false, nil, err
	}
	w, err := p.write(model, false)
	return w.hasVec, w.hs, err
}

// passages is one directory's passages, read from its words before the
// model that keys them is known.
type passages struct {
	db     *sql.DB
	hasVec bool
	rows   []chunkRow // h unset
	// win is the offline model's window at this pass's token cut: passages
	// advance by its step so its heads tile the text.
	win Window
	// prev is the gchunks rows a sync's folder kept.
	prev []prevRow
}

func (p passages) close() {
	if p.db != nil {
		p.db.Close()
	}
}

// readPassages reads one directory's words and cuts them into passages,
// writing nothing.
func readPassages(file string, o PassOptions) (passages, error) {
	db, err := openDB(file, false)
	if err != nil {
		return passages{}, err
	}
	p := passages{db: db, win: OfflineCut(o.MaxTokens)}
	if _, err := db.Exec("PRAGMA synchronous=OFF"); err != nil {
		return p, err
	}
	var one int
	p.hasVec = db.QueryRow("SELECT 1 FROM sqlite_master WHERE name = 'gvec'").Scan(&one) == nil
	if o.PreviousVectors {
		p.prev = readPrevious(db)
	}
	if !p.cutKept(o) {
		rows, qerr := db.Query("SELECT tinode, fname, wordf FROM words")
		if qerr == nil {
			for rows.Next() {
				var tinode, fname, wordf sql.NullString
				if err := rows.Scan(&tinode, &fname, &wordf); err != nil {
					continue
				}
				if !EmbedsFile(fname.String, o.DocumentsOnly) {
					continue
				}
				p.cut(tinode.String, fname.String, wordf.String, o.MaxChunks)
			}
			rows.Close()
		}
	}
	// Passages are numbered in file-name order, the order a full write
	// inserts words rows in, so a sync that kept some rows (and so put the
	// rest at other rowids) numbers them as a full build does.
	sort.SliceStable(p.rows, func(i, j int) bool { return p.rows[i].fname < p.rows[j].fname })
	return p, nil
}

func (p *passages) cut(tinode, fname, text string, limit int) {
	for seq, c := range ChunkStep(indexText(text), p.win.Step, limit) {
		if pytext.Strip(c) != "" {
			p.rows = append(p.rows, chunkRow{tinode: tinode, fname: fname, seq: seq, text: c})
		}
	}
}

// cutKept reads the words of a folder that kept passages (p.prev) as
// readPassages does, but a file takes its kept passages, those past
// MaxChunks left out, where they all have their hash and its words row's
// inode, and reach MaxChunks: Chunk cut them from its text then, and the
// first MaxChunks of a longer cut are a cut of MaxChunks. Only the other
// files are read and cut; their text is most of the folder's bytes.
// false: p is unchanged, and its words are to be read whole.
func (p *passages) cutKept(o PassOptions) bool {
	type kept struct {
		tinode  string
		rows    []chunkRow
		ok      bool
		reached bool
	}
	byName := map[string]*kept{}
	for _, r := range p.prev {
		k := byName[r.fname.String]
		if k == nil {
			k = &kept{tinode: r.tinode.String, ok: true}
			byName[r.fname.String] = k
		}
		// A hash names the cut it was made by: one cut before this pass's
		// window tiled the text, or with another window, is cut again.
		if !r.tinode.Valid || !r.fname.Valid || !r.seq.Valid || !r.ctext.Valid || !r.h.Valid ||
			!cutMatches(r.h.String, p.win) || r.tinode.String != k.tinode {
			k.ok = false
		}
		seq := int(r.seq.Int64)
		if seq < o.MaxChunks {
			k.rows = append(k.rows, chunkRow{tinode: r.tinode.String, fname: r.fname.String, seq: seq, text: r.ctext.String})
		}
		k.reached = k.reached || seq >= o.MaxChunks-1
	}
	if len(byName) == 0 {
		return false
	}
	// words_content is the words fts5 table's own: a scan of words reads
	// every column.
	q, err := p.db.Query("SELECT id, c0, c1 FROM words_content")
	if err != nil {
		return false
	}
	type row struct {
		id            int64
		tinode, fname string
	}
	var rows []row
	for q.Next() {
		var r row
		var tinode, fname sql.NullString
		if q.Scan(&r.id, &tinode, &fname) != nil {
			q.Close()
			return false
		}
		if EmbedsFile(fname.String, o.DocumentsOnly) {
			r.tinode, r.fname = tinode.String, fname.String
			rows = append(rows, r)
		}
	}
	q.Close()
	if q.Err() != nil {
		return false
	}
	for _, r := range rows {
		if k := byName[r.fname]; k != nil && k.ok && k.reached && k.tinode == r.tinode {
			p.rows = append(p.rows, k.rows...)
			continue
		}
		var text sql.NullString
		if p.db.QueryRow("SELECT c2 FROM words_content WHERE id = ?", r.id).Scan(&text) != nil {
			p.rows = nil
			return false
		}
		p.cut(r.tinode, r.fname, text.String, o.MaxChunks)
	}
	return true
}

// written is what write did to a folder: hs is each gchunks row's hash
// (cid is its index + 1); inPlace, its rows were updated where they stand,
// redo the cids whose hash changed or that are new, old how many it had.
type written struct {
	hasVec  bool
	hs      []string
	inPlace bool
	redo    []int64
	old     int
}

// write keys the passages by model and writes them as gchunks; with
// previous, in place where update can (PassOptions.PreviousVectors).
func (p passages) write(model string, previous bool) (written, error) {
	db := p.db
	if previous && len(p.rows) == 0 {
		return written{}, dropAll(db)
	}
	if previous && p.hasVec {
		hs, redo, old, ok, err := p.update(model)
		if err != nil || ok {
			return written{hasVec: true, hs: hs, inPlace: ok, redo: redo, old: old}, err
		}
	}
	var hs []string
	if _, err := db.Exec("DROP TABLE IF EXISTS gchunks"); err != nil {
		return written{}, err
	}
	// The vector table is rebuilt from gchunks, so a folder that has one
	// keeps the table even with no passages left.
	if len(p.rows) == 0 && !p.hasVec {
		return written{}, nil
	}
	if _, err := db.Exec(gchunksTable); err != nil {
		return written{}, err
	}
	if len(p.rows) > 0 {
		tx, err := db.Begin()
		if err != nil {
			return written{}, err
		}
		st, err := tx.Prepare("INSERT INTO gchunks (cid, tinode, fname, seq, ctext, h) VALUES (?, ?, ?, ?, ?, ?)")
		if err != nil {
			tx.Rollback()
			return written{}, err
		}
		for j, c := range p.rows {
			h := ChunkHash(model, p.win, c.text)
			hs = append(hs, h)
			if _, err := st.Exec(j+1, c.tinode, c.fname, c.seq, c.text, h); err != nil {
				st.Close()
				tx.Rollback()
				return written{}, err
			}
		}
		st.Close()
		if err := tx.Commit(); err != nil {
			return written{}, err
		}
	}
	return written{hasVec: p.hasVec, hs: hs}, nil
}

// dropVectorsOf removes file's vector tables.
func dropVectorsOf(file string) error {
	db, err := openDB(file, false)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx := context.Background()
	c, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	return DropVectors(ctx, c)
}

// MarshalReport is the --report file's contents.
func (r PassResult) MarshalReport() []byte {
	b, _ := json.Marshal(r)
	return b
}
