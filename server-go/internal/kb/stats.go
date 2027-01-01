package kb

import (
	"context"
	"errors"
	"math"
	"net/http"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/nested"
	"github.com/parallelworks/activate-studio/server-go/internal/settings"
)

// jsNumberOr is Number(s), or def where that is NaN.
func jsNumberOr(s string, def float64) float64 {
	n := settings.JSNumber(s)
	if math.IsNaN(n) {
		return def
	}
	return math.Floor(n)
}

type extCount struct {
	Ext   string `json:"ext"`
	Count int64  `json:"count"`
	Bytes int64  `json:"bytes"`
}

// corpus is gufi.ts's CorpusStats for an index here.
type corpus struct {
	Available bool
	Files     int64
	Dirs      int64
	Total     int64
	ByExt     []extCount
}

func (c corpus) obj() *Obj {
	if !c.Available {
		return O("available", false)
	}
	return O("available", true, "files", c.Files, "dirs", c.Dirs, "totalBytes", c.Total, "byExt", c.ByExt)
}

// statsCache keeps counts ten minutes, as gufi.ts's countCache does for an
// index here; a change made through this server drops them.
type statsCache struct {
	mu sync.Mutex
	m  map[string]struct {
		at time.Time
		c  corpus
	}
	// gens is, for each key, its index root's drop (countsDrops) when it
	// was counted.
	gens map[string]int64
}

func (s *statsCache) forget() { s.mu.Lock(); s.m, s.gens = nil, nil; s.mu.Unlock() }

// countsDrops numbers the ForgetCounts calls, and keeps the last for each
// index root.
var countsDrops struct {
	mu sync.Mutex
	n  int64
	at map[string]int64
}

// ForgetCounts drops the counts Stats keeps for the index at indexRoot,
// and only those: a change to it made outside this module, such as a sync
// of a library built here, or a write in one followed by its index
// (libapi).
func ForgetCounts(indexRoot string) {
	countsDrops.mu.Lock()
	defer countsDrops.mu.Unlock()
	if countsDrops.at == nil {
		countsDrops.at = map[string]int64{}
	}
	countsDrops.n++
	countsDrops.at[rootKey(indexRoot)] = countsDrops.n
}

// rootKey is indexRoot as the drops are kept: absolute, as the registry
// gives a library's index root.
func rootKey(indexRoot string) string {
	if a, err := filepath.Abs(indexRoot); err == nil {
		return a
	}
	return filepath.Clean(indexRoot)
}

// dropOf is the last ForgetCounts of indexRoot, 0 for none.
func dropOf(indexRoot string) int64 {
	countsDrops.mu.Lock()
	defer countsDrops.mu.Unlock()
	return countsDrops.at[rootKey(indexRoot)]
}

// get is what is kept for key, of the index at root, and when; counts
// kept before root's last ForgetCounts are dropped first.
func (s *statsCache) get(key, root string) (time.Time, corpus, bool) {
	drop := dropOf(root)
	s.mu.Lock()
	defer s.mu.Unlock()
	hit, ok := s.m[key]
	if ok && s.gens[key] != drop {
		delete(s.m, key)
		delete(s.gens, key)
		return time.Time{}, corpus{}, false
	}
	return hit.at, hit.c, ok
}

// put keeps c for key, of the index at root, unless root was dropped
// since drop, read before c was counted.
func (s *statsCache) put(key, root string, drop int64, c corpus) {
	if dropOf(root) != drop {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]struct {
			at time.Time
			c  corpus
		}{}
	}
	if s.gens == nil {
		s.gens = map[string]int64{}
	}
	s.m[key] = struct {
		at time.Time
		c  corpus
	}{time.Now(), c}
	s.gens[key] = drop
}

var localThreads = strconv.Itoa(min(max(runtime.NumCPU(), 1), 16))

// corpusStages is countCorpus's aggregate: totals and the file types in
// one walk, summary rows keyed with a leading \x01.
func corpusStages() []string {
	return []string{
		"-I", "CREATE TABLE t (k TEXT, n INT64, b INT64);",
		"-K", "CREATE TABLE agg (k TEXT, n INT64, b INT64);",
		"-E", "INSERT INTO t SELECT " + ExtSQL + ", count(*), sum(size) FROM vrpentries GROUP BY 1; " +
			"INSERT INTO t SELECT char(1)||'summary', sum(totfiles), sum(totsize) FROM vrsummary; " +
			"INSERT INTO t SELECT char(1)||'dirs', count(*), 0 FROM vrsummary;",
		"-J", "INSERT INTO agg SELECT * FROM t;",
		"-G", "SELECT k, sum(n), sum(b) FROM agg GROUP BY k;",
	}
}

// parseCorpus reads the aggregate's rows.
func parseCorpus(stdout string) corpus {
	var rows [][]string
	for _, l := range strings.Split(stdout, "\n") {
		if l != "" {
			rows = append(rows, strings.Split(l, tagDelim))
		}
	}
	return corpusOf(rows)
}

// corpusOf is the counts from the aggregate's rows.
func corpusOf(rows [][]string) corpus {
	c := corpus{Available: true, ByExt: []extCount{}}
	num := func(s string) int64 {
		f := settings.JSNumber(s)
		if math.IsNaN(f) {
			return 0
		}
		return int64(f)
	}
	for _, r := range rows {
		for len(r) < 3 {
			r = append(r, "")
		}
		switch r[0] {
		case "\x01summary":
			c.Files, c.Total = num(r[1]), num(r[2])
		case "\x01dirs":
			c.Dirs = num(r[1])
		default:
			e := r[0]
			if e == "" {
				e = "(none)"
			}
			c.ByExt = append(c.ByExt, extCount{e, num(r[1]), num(r[2])})
		}
	}
	sort.SliceStable(c.ByExt, func(i, j int) bool { return c.ByExt[i].Count > c.ByExt[j].Count })
	c.ByExt = c.ByExt[:min(len(c.ByExt), 25)]
	return c
}

// corpusStats counts a library's index in one aggregate walk: here, or
// on the system a viewer's own library is on.
func (m *Module) corpusStats(ctx context.Context, indexRoot string) (corpus, error) {
	if strings.HasPrefix(indexRoot, remotePrefix) {
		return m.remoteCorpus(ctx, indexRoot, corpusStages())
	}
	if !config.HasTool(m.Roots.GufiBin, "gufi_query") || !exists(indexRoot) {
		return corpus{}, nil
	}
	drop := dropOf(indexRoot)
	if at, c, ok := m.stats.get(indexRoot, indexRoot); ok && time.Since(at) < 10*time.Minute {
		return c, nil
	}
	var c corpus
	if rows, _, ok := m.Tags.CountRows(ctx, indexRoot, "", false); ok {
		c = corpusOf(slices.DeleteFunc(rows, func(r []string) bool { return r[0] == "\x01mtime" }))
	} else {
		var err error
		if c, err = m.corpusWalk(ctx, indexRoot); err != nil {
			return corpus{}, err
		}
	}
	m.stats.put(indexRoot, indexRoot, drop, c)
	return c, nil
}

// corpusWalk counts an index here in one gufi_query walk.
func (m *Module) corpusWalk(ctx context.Context, indexRoot string) (corpus, error) {
	args := append(append([]string{"-n", localThreads, "-d", tagDelim, "-a", "1"}, corpusStages()...), indexRoot)
	res, err := m.Tags.Runner.Run(ctx, gufi.Command{Tool: gufi.ToolQuery, Timeout: 60 * time.Second, Args: args})
	if err != nil {
		return corpus{}, err
	}
	if res.ExitCode != 0 && len(res.Stdout) == 0 {
		return corpus{}, errors.New("gufi_query failed: " + firstNonEmpty(res.Stderr, "exit "+strconv.Itoa(res.ExitCode)))
	}
	return parseCorpus(string(res.Stdout)), nil
}

// statsRoute is GET /api/kb/stats: one library's counts, or with
// library=all the total over every library with each one's line.
func (m *Module) statsRoute(w http.ResponseWriter, r *http.Request) error {
	if strings.ToLower(qs(r, "library")) != All {
		lib, err := m.lib(r, body{})
		if err != nil {
			return m.handled(w, r, err)
		}
		c, err := m.corpusStats(r.Context(), lib.IndexRoot)
		if err != nil {
			return asPersonErr(r, lib, err)
		}
		writeJSON(w, 200, c.obj())
		return nil
	}
	libs, err := m.allLibs(r)
	if err != nil {
		return m.handled(w, r, err)
	}
	type each struct {
		c   corpus
		err error
	}
	got := make([]each, len(libs))
	var wg sync.WaitGroup
	for i, l := range libs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := m.corpusStats(r.Context(), l.IndexRoot)
			got[i] = each{c, asPersonErr(r, l, err)}
		}()
	}
	wg.Wait()
	byExt := &orderedCounts{}
	bytes := map[string]int64{}
	var files, dirs, total int64
	available := false
	lines := []*Obj{}
	for i, l := range libs {
		e := got[i]
		line := O("id", l.ID, "label", l.Label, "site", nil, "writable", l.Writable)
		if e.err != nil {
			line.Set("available", false).Set("error", SliceUTF16(errMessage(e.err), 200))
			lines = append(lines, line)
			continue
		}
		if e.c.Available {
			available = true
			files += e.c.Files
			dirs += e.c.Dirs
			total += e.c.Total
			for _, x := range e.c.ByExt {
				byExt.add(x.Ext, int(x.Count))
				bytes[x.Ext] += x.Bytes
			}
		}
		line.Set("files", e.c.Files).Set("dirs", e.c.Dirs).Set("totalBytes", e.c.Total).Set("available", e.c.Available)
		lines = append(lines, line)
	}
	// A library inside another's folder: the files both hold are counted
	// once in the total, each library's line keeping its own count.
	counted := make([]corpus, len(libs))
	for i, e := range got {
		if e.err == nil && e.c.Available {
			counted[i] = e.c
		}
	}
	twice, said := m.nestedCounts(r, libs, counted)
	files -= twice.Files
	dirs -= twice.Dirs
	total -= twice.Total
	for _, x := range twice.ByExt {
		if _, ok := byExt.n[x.Ext]; ok {
			byExt.n[x.Ext] -= int(x.Count)
			bytes[x.Ext] -= x.Bytes
		}
	}
	exts := []extCount{}
	for _, k := range byExt.keys {
		if byExt.n[k] > 0 {
			exts = append(exts, extCount{k, int64(byExt.n[k]), bytes[k]})
		}
	}
	sort.SliceStable(exts, func(i, j int) bool { return exts[i].Count > exts[j].Count })
	exts = exts[:min(len(exts), 25)]
	out := O("available", available, "files", files, "dirs", dirs, "totalBytes", total, "byExt", exts, "libraries", lines)
	if said != "" {
		out.Set("nested", said)
	}
	writeJSON(w, 200, out)
	return nil
}

// nestedCounts is what the total over libs counts twice, of libraries
// whose folders hold one another on one computer (nested.Nesting), with
// what the total then says of them ("" where nothing is): for each library
// inside another's folder, the smaller of its own counts and the outer
// library's below its folder, kind by kind. That is exact where one holds
// every file the other does there, which is the usual case: an inner
// library that leaves files out (its skip list) or is behind by a sync,
// or an outer one that does, holds fewer. The outer library's count below
// the folder is read from its cached counts here; where it can't be (a
// library on another system), the inner library's own count is taken.
// counted are libs' counts, unavailable where a library did not answer.
func (m *Module) nestedCounts(r *http.Request, libs []Library, counted []corpus) (corpus, string) {
	var twice corpus
	if len(libs) < 2 {
		return twice, ""
	}
	// The folders as the Library page names them for this request: a
	// library here by its folder, the viewer's own on their systems by
	// theirs. The shared library read as the person is left out: their
	// reading of it counts only what they may read, so no count of
	// another library can be taken off it.
	at := map[string]int{}
	for i, l := range libs {
		at[l.ID] = i
	}
	var fs []nested.Folder
	for _, root := range m.libraryRootsOf(r, libs) {
		i := at[root.Lib.ID]
		if !counted[i].Available || root.Lib.AsPerson || root.Root == "" {
			continue
		}
		f := nested.Folder{ID: root.Lib.ID, IndexRoot: root.Lib.IndexRoot, Order: i}
		if root.Site == "" {
			f.Root = nested.RealFolder(root.Root)
		} else {
			f.Host, f.Root = "site\x00"+root.Site, strings.TrimRight(root.Root, "/")
		}
		fs = append(fs, f)
	}
	n := nested.Of(fs)
	if n == nil {
		return twice, ""
	}
	byID := map[string]nested.Folder{}
	for _, f := range fs {
		byID[f.ID] = f
	}
	var said []string
	for _, p := range n.Pairs() {
		inner, outer := byID[p[0]], byID[p[1]]
		own := counted[at[inner.ID]]
		below := own
		if outer.Host == "" {
			rel := strings.TrimPrefix(strings.TrimPrefix(inner.Root, outer.Root), "/")
			if rows, _, ok := m.Tags.CountRows(r.Context(), outer.IndexRoot, rel, false); ok {
				below = corpusOf(slices.DeleteFunc(rows, func(r []string) bool { return r[0] == "\x01mtime" }))
			}
		}
		both := corpus{Files: min(own.Files, below.Files), Dirs: min(own.Dirs, below.Dirs), Total: min(own.Total, below.Total)}
		for _, x := range own.ByExt {
			for _, y := range below.ByExt {
				if x.Ext == y.Ext {
					both.ByExt = append(both.ByExt, extCount{x.Ext, min(x.Count, y.Count), min(x.Bytes, y.Bytes)})
				}
			}
		}
		if both.Files == 0 {
			continue
		}
		twice.Files += both.Files
		twice.Dirs += both.Dirs
		twice.Total += both.Total
		twice.ByExt = append(twice.ByExt, both.ByExt...)
		said = append(said, libs[at[inner.ID]].Label+" is inside "+libs[at[outer.ID]].Label)
	}
	if len(said) == 0 {
		return twice, ""
	}
	if len(said) == 1 {
		return twice, said[0] + ": its files are counted once in these totals."
	}
	return twice, strings.Join(said, ", ") + ": their files are counted once in these totals."
}

// CorpusStats is gufi.ts's corpusStats for the main folder's index, for
// the chat's system prompt: whether it answered, and its counts.
func (m *Module) CorpusStats(ctx context.Context) (available bool, files, dirs, totalBytes int64) {
	c, err := m.corpusStats(ctx, m.Roots.GufiIndex)
	if err != nil || !c.Available {
		return false, 0, 0, 0
	}
	return true, c.Files, c.Dirs, c.Total
}
