package search

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
	"github.com/parallelworks/activate-studio/server-go/internal/staging"
)

func marshalJS(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

func q(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// ONNXModelID is the id the Studio's ONNX model marks its vectors with.
const ONNXModelID = "minilm-l6-mean-int8"

// IsONNXModel is isOnnxModel.
func IsONNXModel(id string) bool { return id == ONNXModelID || strings.HasPrefix(id, ONNXModelID+"-t") }

const legacyModel = "minilm384"

// QueryModel is one OpenAI-compatible embedding model a library may have
// embedded with: its name as vector_model_name holds it, the endpoint
// client, and the K its vector rank keeps per directory. The query is
// embedded with it as well as the offline model, and the walk fuses the
// two by rank, never by distance.
type QueryModel struct {
	Name   string
	Client *embed.OpenAI
	K      int
}

// QueryVectors is queryVectors: the query's embedding for the walk, for
// the Studio's model and the external databases that name it.
func (e *Engine) QueryVectors(ctx context.Context, text string) []gufi.QueryVector {
	var out []gufi.QueryVector
	// The offline model's vector, for the Studio's gvec and the external
	// databases that name it, when the model is here.
	if e.Embed != nil && e.Embed.Present() {
		vecs, err := e.Embed.Embed(ctx, []string{jsSlice(text, 500)})
		if err != nil {
			e.Log.Warn("search by meaning: " + err.Error())
		} else if len(vecs) > 0 && len(vecs[0]) == 384*4 {
			h := hex.EncodeToString(vecs[0])
			out = append(out, gufi.QueryVector{Pattern: ONNXModelID, Hex: h}, gufi.QueryVector{Pattern: ONNXModelID + "-t%", Hex: h}, gufi.QueryVector{Pattern: "%all-MiniLM-L6-v2", Hex: h})
		}
	}
	// The endpoint models, each its own rank with its own K. The query is
	// short, so one vector per model serves every passage of it, and a
	// library that holds no such vectors simply matches nothing. These do
	// not need the offline model, so they are added whether it is here or
	// not. They are embedded together, so a slow endpoint costs a search
	// one timeout, not one per model.
	type embedded struct {
		qv gufi.QueryVector
		ok bool
	}
	models := e.QueryModels
	if e.QueryModelsFor != nil {
		models = e.QueryModelsFor()
	}
	got := make([]embedded, len(models))
	var wg sync.WaitGroup
	for i, m := range models {
		if m.Client == nil || m.Name == "" {
			continue
		}
		wg.Add(1)
		go func(i int, m QueryModel) {
			defer wg.Done()
			c := *m.Client
			c.Model = m.Name
			c.Dims = 0
			res, err := c.EmbedTexts(ctx, []string{jsSlice(text, 2000)})
			if err != nil {
				e.Log.Warn("search by meaning with " + m.Name + ": " + err.Error())
				return
			}
			if len(res.Vectors) != 1 {
				return
			}
			k := m.K
			if k <= 0 {
				k = embed.DefaultK(m.Name)
			}
			got[i] = embedded{gufi.QueryVector{Pattern: m.Name, Hex: hex.EncodeToString(res.Vectors[0]), K: k}, true}
		}(i, m)
	}
	wg.Wait()
	for _, g := range got {
		if g.ok {
			out = append(out, g.qv)
		}
	}
	return out
}

// jsSlice is s.slice(0, n) in UTF-16 units.
func jsSlice(s string, n int) string {
	u := utf16Units(s)
	if len(u) <= n {
		return s
	}
	return utf16String(u[:n])
}

// WalkSearch is walkSearch: one walk over one or more index roots on one
// machine, local roots in one gufi_query, a remote host's in one command.
// A walk here too long for this computer to start (errLineTooLong) runs
// again without marking the files whose meaning is not known
// (gufi.WalkLimits.KnownOnly), then without its search by meaning, which
// the context's meaningSink is told of.
func (e *Engine) WalkSearch(ctx context.Context, text string, lim gufi.WalkLimits, roots []string, vectors []gufi.QueryVector, refine *gufi.RefineSpec) ([]gufi.WalkRow, error) {
	rows, err := e.walkSearch(ctx, text, lim, roots, vectors, refine)
	var long *errLineTooLong
	if errors.As(err, &long) && len(vectors) > 0 && !lim.KnownOnly {
		known := lim
		known.KnownOnly = true
		if rows, err = e.walkSearch(ctx, text, known, roots, vectors, refine); !errors.As(err, &long) {
			return rows, err
		}
	}
	if errors.As(err, &long) && len(vectors) > 0 {
		noteMeaningLeftOut(ctx, long.why)
		return e.walkSearch(ctx, text, lim, roots, nil, refine)
	}
	return rows, err
}

func (e *Engine) walkSearch(ctx context.Context, text string, lim gufi.WalkLimits, roots []string, vectors []gufi.QueryVector, refine *gufi.RefineSpec) ([]gufi.WalkRow, error) {
	if len(roots) == 0 {
		return nil, nil
	}
	isRemote := strings.HasPrefix(roots[0], libraries.RemotePrefix)
	printed := make([]string, len(roots))
	for i, r := range roots {
		if isRemote {
			p, err := e.RemoteIndexRoot(r)
			if err != nil {
				return nil, err
			}
			printed[i] = p
		} else {
			printed[i], _ = filepath.Abs(r)
		}
	}
	// from is where a walk here starts: its roots, or for a search limited
	// to labels the folders that hold the labeled files.
	from := printed
	if lim.Labels != nil && !isRemote {
		if from = labelStarts(lim.Labels); len(from) == 0 {
			return nil, nil
		}
		l, done, err := e.labelsInFile(lim)
		if err != nil {
			return nil, fmt.Errorf("the file its labeled paths are read from could not be written: %v", err)
		}
		defer done()
		lim = l
	}
	rows, err := e.walkFrom(ctx, text, lim, roots, printed, from, vectors, refine)
	var long *errLineTooLong
	if errors.As(err, &long) && !slices.Equal(from, printed) {
		// The folders it starts from are part of the line; the whole tree
		// gives the same files.
		return e.walkFrom(ctx, text, lim, roots, printed, printed, vectors, refine)
	}
	return rows, err
}

// walkFrom is walkSearch's walk of printed, the roots as it prints them,
// from the folders from.
func (e *Engine) walkFrom(ctx context.Context, text string, lim gufi.WalkLimits, roots, printed, from []string, vectors []gufi.QueryVector, refine *gufi.RefineSpec) ([]gufi.WalkRow, error) {
	shows := e.showsText()
	isRemote := strings.HasPrefix(roots[0], libraries.RemotePrefix)
	stages := gufi.OnePassStages(text, lim, printed, vectors, refine)
	if stages == nil {
		return nil, nil
	}
	whole := slices.Equal(from, printed)
	var dirs []string
	listed := false
	if !isRemote && len(printed) == 1 && whole {
		dirs, listed = e.walkList(printed[0], stages)
	}
	// A GUFI before 0.8.1 has no --internal-copy: a guarded walk reads the
	// Studio's tables in -E there, where a folder without them fails that
	// statement alone (gufitrace counts it as expected).
	if lim.Guard {
		out, err := e.walkOnce(ctx, stages, roots, from, isRemote, true, dirs, listed)
		var uo *errUnknownOption
		if !errors.As(err, &uo) {
			if err != nil {
				return nil, err
			}
			return e.shownRows(gufi.WalkRows(out, printed, roots), shows), nil
		}
		lim.Guard = false
		stages = gufi.OnePassStages(text, lim, printed, vectors, refine)
		dirs, listed = nil, false
		if !isRemote && len(printed) == 1 && whole {
			dirs, listed = e.walkList(printed[0], stages)
		}
	}
	out, err := e.walkOnce(ctx, stages, roots, from, isRemote, true, dirs, listed)
	var uo *errUnknownOption
	if errors.As(err, &uo) {
		out, err = e.walkOnce(ctx, stages, roots, from, isRemote, false, dirs, listed)
	}
	if err != nil {
		return nil, err
	}
	return e.shownRows(gufi.WalkRows(out, printed, roots), shows), nil
}

// walkOnce runs a walk's stages over printed, the folders it starts from
// here (roots on another computer); current false is for a GUFI before
// --external-copy and --no-print-sql-on-err. A listed walk visits only the
// folders in dirs, read from stdin (walkList).
func (e *Engine) walkOnce(ctx context.Context, stages, roots, printed []string, isRemote, current bool, dirs []string, list bool) (string, error) {
	threads := localThreads()
	if !isRemote && !list {
		threads = walkThreads(printed)
	}
	exec := func(current, list bool) (string, error) {
		s := stages
		if !current {
			if i := slices.Index(s, "--external-copy"); i >= 0 {
				s = append(append([]string{}, s[:i]...), s[i+3:]...)
			}
		}
		t := threads
		var stdin []byte
		args := []string{"-d", Delim}
		if list {
			s = gufi.Ungated(s)
			t = listThreads(len(dirs))
			var la []string
			la, stdin = listArgs(dirs)
			args = append(args, la...)
		}
		args = append([]string{"-n", strconv.Itoa(t)}, args...)
		if current {
			args = append(args, "--no-print-sql-on-err")
		}
		args = append(args, s...)
		if isRemote {
			return e.RemoteQueryMany(ctx, roots, args)
		}
		argv, done, err := e.fitLine(append(args, printed...))
		if err != nil {
			return "", err
		}
		defer done()
		return e.runLocalIn(ctx, argv, stdin, 60*time.Second)
	}
	out, err := exec(current, list)
	var uo *errUnknownOption
	if list && errors.As(err, &uo) {
		out, err = exec(current, false)
	}
	return out, err
}

// SearchWordsAndNames is searchWordsAndNames: full-text and name matches of
// one library in one walk (the gufi_vt search setting's path).
func (e *Engine) SearchWordsAndNames(ctx context.Context, text string, ftsLimit, nameLimit int, indexRoot string) (fts, names []gufi.SearchHit, err error) {
	shows := e.showsText()
	parsed := gufi.ParseSearchQuery(text)
	expr := ""
	if ftsLimit > 0 {
		expr = gufi.FtsExprFor(parsed)
	}
	where := "0"
	if nameLimit > 0 {
		where = gufi.NameWhere(parsed)
	}
	words, nm := expr != "", where != "0"
	if !words && !nm {
		return nil, nil, nil
	}
	ftsTotal, nameTotal := ftsLimit*3, nameLimit
	ftsCols, nameCols := "r REAL, p TEXT, n TEXT, s INT64, m INT64, x TEXT", "r REAL, p TEXT, n TEXT, s INT64, m INT64"
	trim := func(t string, keep int) string {
		return fmt.Sprintf("DELETE FROM %s WHERE rowid IN (SELECT rowid FROM %s ORDER BY r, p LIMIT -1 OFFSET %d);", t, t, keep)
	}
	var I, K, E, J, G []string
	if nm {
		I = append(I, "CREATE TABLE tn ("+nameCols+");")
		K = append(K, "CREATE TABLE an ("+nameCols+");")
		E = append(E, fmt.Sprintf("INSERT INTO tn SELECT %s, rpath(sname, sroll)||'/'||name, name, size, mtime FROM vrpentries WHERE %s ORDER BY 1, 2 LIMIT %d;", gufi.NameRank(parsed), where, nameLimit), trim("tn", nameTotal))
		J = append(J, "INSERT INTO an SELECT * FROM tn;")
		G = append(G, fmt.Sprintf("SELECT 'n', r, p, n, s, m, '' FROM (SELECT * FROM an ORDER BY r, p LIMIT %d)", nameTotal))
	}
	if words {
		I = append(I, "CREATE TABLE tf ("+ftsCols+");", gufi.WordsInit)
		K = append(K, "CREATE TABLE af ("+ftsCols+");")
		E = append(E, gufi.WordsBest("INSERT INTO tf ", "k.b, ", expr, ftsLimit), trim("tf", ftsTotal))
		J = append(J, "INSERT INTO af SELECT * FROM tf;")
		G = append(G, fmt.Sprintf("SELECT 'f', r, p, n, s, m, x FROM (SELECT * FROM af ORDER BY r, p LIMIT %d)", ftsTotal))
	}
	rows, err := e.QueryAggregate(ctx, []string{"-I", strings.Join(I, " "), "-K", strings.Join(K, " "), "-E", strings.Join(E, " "), "-J", strings.Join(J, " "), "-G", strings.Join(G, " UNION ALL ") + ";"}, indexRoot, "")
	if err != nil {
		return nil, nil, err
	}
	num := func(s string) float64 { f, _ := strconv.ParseFloat(strings.TrimSpace(s), 64); return f }
	for _, r := range rows {
		if len(r) < 7 {
			continue
		}
		rank := num(r[1])
		row := r[2:]
		h := gufi.SearchHit{Path: e.toKbRel(row[0], indexRoot), Name: row[1], Size: num(row[2]), Mtime: num(row[3]), Rank: &rank}
		if staging.In(h.Path) {
			continue
		}
		if r[0] == "f" && !shows(indexRoot, h.Path) {
			continue
		}
		if r[0] == "f" {
			h.Snippet, h.Score, h.Mode = gufi.WithoutProvenance(row[4]), 1, gufi.KindFTS
			fts = append(fts, h)
		} else if r[0] == "n" {
			h.Score, h.Mode = 0.5, gufi.KindName
			names = append(names, h)
		}
	}
	byRank := func(a []gufi.SearchHit) {
		sort.SliceStable(a, func(i, j int) bool {
			if *a[i].Rank != *a[j].Rank {
				return *a[i].Rank < *a[j].Rank
			}
			return jsLess(a[i].Path, a[j].Path)
		})
	}
	byRank(fts)
	byRank(names)
	if len(fts) > ftsTotal {
		fts = fts[:ftsTotal]
	}
	if len(names) > nameTotal {
		names = names[:nameTotal]
	}
	return fts, names, nil
}

// ---- search by meaning without the walk ----

type vecDB struct{ db, model string }

type dbCache struct {
	mu   sync.Mutex
	dbs  map[string]cachedList
	vecs map[string]cachedVecs
}

type cachedList struct {
	at  time.Time
	dbs []string
}
type cachedVecs struct {
	at  time.Time
	dbs []vecDB
}

var caches = &dbCache{dbs: map[string]cachedList{}, vecs: map[string]cachedVecs{}}

// InvalidateDbList is invalidateDbList.
func InvalidateDbList() {
	caches.mu.Lock()
	caches.dbs, caches.vecs = map[string]cachedList{}, map[string]cachedVecs{}
	caches.mu.Unlock()
}

func listIndexDbs(root string) []string {
	caches.mu.Lock()
	if h, ok := caches.dbs[root]; ok && time.Since(h.at) < time.Minute {
		caches.mu.Unlock()
		return h.dbs
	}
	caches.mu.Unlock()
	var dbs []string
	var walk func(dir string)
	walk = func(dir string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, x := range entries {
			if x.Name() == "db.db" {
				dbs = append(dbs, filepath.Join(dir, "db.db"))
				break
			}
		}
		for _, x := range entries {
			if x.IsDir() {
				walk(filepath.Join(dir, x.Name()))
			}
		}
	}
	walk(root)
	caches.mu.Lock()
	caches.dbs[root] = cachedList{time.Now(), dbs}
	caches.mu.Unlock()
	return dbs
}

func (e *Engine) sqliteScript(ctx context.Context, lines []string) (string, error) {
	script := strings.Join(lines, "\n")
	t0 := time.Now()
	res, err := e.Local.Run(ctx, gufi.Command{Tool: gufi.ToolSQLite3, Stdin: []byte(script), Timeout: 60 * time.Second})
	o := gufitrace.Run{Start: t0, Elapsed: res.Elapsed, Engine: "gufi_sqlite3", Script: &script, Hide: true}
	c := res.ExitCode
	o.Code = &c
	se := res.Stderr
	o.Stderr = &se
	gufitrace.Note(ctx, []string{filepath.Join(e.GufiBin, "gufi_sqlite3")}, o)
	if err != nil && len(res.Stdout) == 0 {
		return "", err
	}
	if res.ExitCode != 0 && len(res.Stdout) == 0 {
		return "", fmt.Errorf("gufi_sqlite3: exit %d: %s", res.ExitCode, lastLine(res.Stderr))
	}
	return string(res.Stdout), nil
}

func (e *Engine) listVectorDbs(ctx context.Context, root string) []vecDB {
	caches.mu.Lock()
	if h, ok := caches.vecs[root]; ok && time.Since(h.at) < time.Minute {
		caches.mu.Unlock()
		return h.dbs
	}
	caches.mu.Unlock()
	all := listIndexDbs(root)
	if len(all) == 0 {
		return nil
	}
	var lines []string
	for _, db := range all {
		lines = append(lines, "ATTACH "+q(sqliteuri.Reader(db))+" AS c;",
			"SELECT 'HASVEC' || "+q(Delim)+" || "+q(db)+" || "+q(Delim)+" || name FROM c.sqlite_master WHERE type IN ('table','view') AND name IN ('gvec', 'gvecmodel');",
			"DETACH c;")
	}
	names, _ := e.sqliteScript(ctx, lines)
	found := map[string]map[string]bool{}
	var order []string
	for _, l := range strings.Split(names, "\n") {
		p := strings.Split(l, Delim)
		if len(p) < 3 || p[0] != "HASVEC" || p[1] == "" || p[2] == "" {
			continue
		}
		if found[p[1]] == nil {
			found[p[1]] = map[string]bool{}
			order = append(order, p[1])
		}
		found[p[1]][p[2]] = true
	}
	models := map[string]string{}
	var withModel []string
	for _, db := range order {
		if found[db]["gvec"] && found[db]["gvecmodel"] {
			withModel = append(withModel, db)
		}
	}
	if len(withModel) > 0 {
		var ml []string
		for _, db := range withModel {
			ml = append(ml, "ATTACH "+q(sqliteuri.Reader(db))+" AS c;", "SELECT 'VMODEL' || "+q(Delim)+" || "+q(db)+" || "+q(Delim)+" || model FROM c.gvecmodel LIMIT 1;", "DETACH c;")
		}
		out, _ := e.sqliteScript(ctx, ml)
		for _, l := range strings.Split(out, "\n") {
			p := strings.Split(l, Delim)
			if len(p) >= 3 && p[0] == "VMODEL" && p[1] != "" && p[2] != "" {
				models[p[1]] = strings.TrimSpace(p[2])
			}
		}
	}
	var dbs []vecDB
	for _, db := range order {
		if !found[db]["gvec"] {
			continue
		}
		m := models[db]
		if m == "" {
			m = legacyModel
		}
		dbs = append(dbs, vecDB{db, m})
	}
	caches.mu.Lock()
	caches.vecs[root] = cachedVecs{time.Now(), dbs}
	caches.mu.Unlock()
	return dbs
}

func (e *Engine) embedModelFile() string {
	return filepath.Join(e.IndexBase, "models", "minilm384.gguf")
}

// vectorsAvailable is vectorsAvailable.
func (e *Engine) vectorsAvailable() bool {
	_, err := os.Stat(e.embedModelFile())
	model := err == nil || (e.Embed != nil && e.Embed.Present())
	_, err = os.Stat(e.GufiIndex)
	return model && e.gufiInstalled() && err == nil
}

// SearchVector is searchVector: nearest passages per directory database,
// for an index the walk could not carry meaning for.
func (e *Engine) SearchVector(ctx context.Context, text string, limit int, indexRoot string) ([]gufi.SearchHit, error) {
	return e.searchVectorIn(ctx, text, limit, indexRoot, nil)
}

// searchVectorIn is SearchVector; with cover, among the files that carry a
// label alone.
func (e *Engine) searchVectorIn(ctx context.Context, text string, limit int, indexRoot string, cover labelCover) ([]gufi.SearchHit, error) {
	if indexRoot == "" {
		indexRoot = e.GufiIndex
	}
	shows := e.showsText()
	if !e.vectorsAvailable() {
		return nil, nil
	}
	idx, _ := filepath.Abs(indexRoot)
	vecDbs := e.listVectorDbs(ctx, indexRoot)
	if len(vecDbs) == 0 {
		return nil, nil
	}
	var script []string
	tableFor := map[string]string{}
	if slices.ContainsFunc(vecDbs, func(v vecDB) bool { return v.model == legacyModel }) {
		if _, err := os.Stat(e.embedModelFile()); err == nil {
			script = append(script,
				"INSERT INTO temp.lembed_models(name, model) SELECT 'minilm384', lembed_model_from_file("+q(e.embedModelFile())+");",
				"CREATE TABLE temp.qv AS SELECT lembed('minilm384', "+q(jsSlice(text, 500))+") AS qe;")
			tableFor[legacyModel] = "temp.qv"
		}
	}
	var onnx []string
	for _, v := range vecDbs {
		if IsONNXModel(v.model) && !slices.Contains(onnx, v.model) {
			onnx = append(onnx, v.model)
		}
	}
	if len(onnx) > 0 && e.Embed != nil {
		vecs, err := e.Embed.Embed(ctx, []string{jsSlice(text, 500)})
		if err != nil {
			e.Log.Warn("search by meaning: " + err.Error())
		} else if len(vecs) > 0 && len(vecs[0]) == 384*4 {
			script = append(script, "CREATE TABLE temp.qo AS SELECT X'"+hex.EncodeToString(vecs[0])+"' AS qe;")
			for _, m := range onnx {
				tableFor[m] = "temp.qo"
			}
		}
	}
	any := false
	for _, v := range vecDbs {
		t, ok := tableFor[v.model]
		if !ok {
			continue
		}
		rel, _ := filepath.Rel(idx, filepath.Dir(v.db))
		rel = filepath.ToSlash(rel)
		if rel == "." {
			rel = ""
		}
		among := ""
		if cover != nil {
			all, names := cover.namesIn(rel)
			if !all {
				if len(names) == 0 {
					continue
				}
				for i, n := range names {
					names[i] = q(n)
				}
				among = "AND cid IN (SELECT cid FROM d.gchunks WHERE fname IN (" + strings.Join(names, ", ") + ")) "
			}
		}
		any = true
		script = append(script, "ATTACH "+q(sqliteuri.Reader(v.db))+" AS d;",
			"SELECT 'VROW' || "+q(Delim)+" || "+q(rel)+" || "+q(Delim)+" || g.fname || "+q(Delim)+" || k.distance || "+q(Delim)+" || "+
				gufi.ChunkSnippet()+" "+
				"FROM (SELECT cid, distance FROM d.gvec WHERE fp384 MATCH (SELECT qe FROM "+t+") "+among+"ORDER BY distance ASC LIMIT 3) k "+
				"JOIN d.gchunks g ON g.cid = k.cid;",
			"DETACH d;")
	}
	if !any {
		return nil, nil
	}
	out, err := e.sqliteScript(ctx, script)
	if err != nil {
		return nil, fmt.Errorf("gufi_sqlite3: %s", err.Error())
	}
	var hits []gufi.SearchHit
	for _, line := range strings.Split(out, "\n") {
		p := strings.Split(line, Delim)
		if p[0] != "VROW" || len(p) < 5 {
			continue
		}
		dist, err := strconv.ParseFloat(strings.TrimSpace(p[3]), 64)
		if err != nil {
			dist = 999
		}
		pth := p[2]
		if p[1] != "." && p[1] != "" {
			pth = p[1] + "/" + p[2]
		}
		if staging.In(pth) || !shows(indexRoot, pth) {
			continue
		}
		hits = append(hits, gufi.SearchHit{Path: pth, Name: p[2], Snippet: gufi.WithoutProvenance(gufi.PassageSnippet(strings.Join(p[4:], " "))), Score: dist, Mode: gufi.KindVector})
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score < hits[j].Score })
	seen := map[string]bool{}
	var outHits []gufi.SearchHit
	for _, h := range hits {
		if seen[h.Path] {
			continue
		}
		seen[h.Path] = true
		outHits = append(outHits, h)
		if len(outHits) == limit {
			break
		}
	}
	return outHits, nil
}
