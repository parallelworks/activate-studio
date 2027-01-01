package gufi

import (
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/ocrmark"
	"github.com/parallelworks/activate-studio/server-go/internal/staging"
)

// The parsing of gufi_query's output: gufi.ts's parseRows and walk rows,
// fuseRows, and query.ts's result shaping.

// ParseRows is parseRows: lines of Delim-separated cells, keeping rows
// with at least fields cells.
func ParseRows(stdout string, fields int) [][]string {
	var rows [][]string
	for _, l := range strings.Split(stdout, "\n") {
		if l == "" {
			continue
		}
		if r := strings.Split(l, Delim); len(r) >= fields {
			rows = append(rows, r)
		}
	}
	return rows
}

var headerRe = regexp.MustCompile(`(?:<!--[` + jsSpace + `]*)?(?:extracted[` + jsSpace + `]+)?(?:by[` + jsSpace + `]+)?downmark[` + jsSpace + `]+\d+(?:\.\d+)*(?:[` + jsSpace + `]*\(no OCR\))?[` + jsSpace + `]*(?:-->|[\x{2013}\x{2014}]>)[` + jsSpace + `]*`)

// WithoutProvenance is textCleanup.ts's withoutProvenance: the converter's
// provenance line off a snippet, whole or cut short, and downmark's marks
// on the pages its OCR read, which an index built before the words left
// them out still holds.
func WithoutProvenance(text string) string {
	if strings.Contains(text, "downmark") {
		text = headerRe.ReplaceAllString(text, "")
	}
	return ocrmark.Clean(text)
}

// Hit kinds, most exact first.
const (
	KindFTS    = "fts"
	KindName   = "name"
	KindPath   = "path"
	KindVector = "vector"
	// KindPassage is a kept file's passage by meaning beyond the one that
	// ranks it (WalkLimits.Passages): it ranks nothing.
	KindPassage = "passage"
	// KindMeaningUnknown marks a file found by words whose meaning is not
	// known, where its words stand together (unknown.go): it ranks
	// nothing, and the fusion counts the file's words rank as its rank
	// by meaning where that is better.
	KindMeaningUnknown = "meaning-unknown"
)

var kindOrder = []string{KindFTS, KindName, KindPath, KindVector}
var codeKind = map[string]string{"n": KindName, "p": KindPath, "f": KindFTS, "v": KindVector, "q": KindPassage, "u": KindMeaningUnknown}

// modelKind is a per-model vector rank's kind (v1, v2, ...). The walk gives
// each embedding model its own rank, so vectors from different models are
// never compared by distance, only fused by rank. It is reported as
// KindVector.
func modelKind(kind string) bool {
	if len(kind) < 2 || kind[0] != 'v' {
		return false
	}
	for i := 1; i < len(kind); i++ {
		if kind[i] < '0' || kind[i] > '9' {
			return false
		}
	}
	return true
}

// IsVectorKind reports whether kind is a vector hit's: the shared vector
// kind, or one model's own rank (v1, v2, ...).
func IsVectorKind(kind string) bool { return kind == KindVector || modelKind(kind) }

func prio(kind string) int {
	for i, k := range kindOrder {
		if k == kind {
			return i
		}
	}
	return -1
}

// WalkRow is one row of a one-pass walk.
type WalkRow struct {
	Kind    string  `json:"kind"`
	R       float64 `json:"r"`
	Path    string  `json:"path"`
	Name    string  `json:"name"`
	Size    float64 `json:"size"`
	Mtime   float64 `json:"mtime"`
	Snippet string  `json:"snippet"`
	Root    string  `json:"root"`
}

// orZero is Number(v) || 0.
func orZero(s string) float64 {
	if n := jsNumber(s); !math.IsNaN(n) {
		return n
	}
	return 0
}

// WalkRows is walkSearch's parsing: the walk's rows under printed (the
// roots as gufi_query printed them), each tagged with roots[i], the root
// it is under; a root inside another claims its own paths.
func WalkRows(stdout string, printed, roots []string) []WalkRow {
	type at struct{ p, root string }
	order := make([]at, len(printed))
	for i, p := range printed {
		order[i] = at{p, roots[i]}
	}
	sort.SliceStable(order, func(a, b int) bool { return jsLen(order[a].p) > jsLen(order[b].p) })
	var rows []WalkRow
	for _, r := range ParseRows(stdout, 7) {
		kind, ok := codeKind[r[0]]
		if !ok && modelKind(r[0]) {
			kind, ok = r[0], true
		}
		if !ok {
			continue
		}
		var hit *at
		for i := range order {
			if r[2] == order[i].p || strings.HasPrefix(r[2], order[i].p+"/") {
				hit = &order[i]
				break
			}
		}
		if hit == nil {
			continue
		}
		snippet := r[6]
		// A passages row is read whole (quotes.go).
		if kind == KindVector || modelKind(kind) {
			snippet = PassageSnippet(snippet)
		}
		rel := ""
		if r[2] != hit.p {
			rel = r[2][len(hit.p)+1:]
		}
		if staging.In(rel) {
			continue
		}
		rows = append(rows, WalkRow{Kind: kind, R: jsNumber(r[1]), Path: rel, Name: r[3], Size: orZero(r[4]), Mtime: orZero(r[5]), Snippet: WithoutProvenance(snippet), Root: hit.root})
	}
	return rows
}

// SearchHit is a fused search hit.
type SearchHit struct {
	Path    string   `json:"path"`
	Name    string   `json:"name"`
	Size    float64  `json:"size"`
	Mtime   float64  `json:"mtime"`
	Snippet string   `json:"snippet"`
	Score   float64  `json:"score"`
	Mode    string   `json:"mode"`
	Kinds   []string `json:"kinds,omitempty"`
	Rank    *float64 `json:"rank,omitempty"`
	// Passages are the file's passages where several were asked for
	// (WalkLimits.Passages): quotes of its text (Quotes), set by
	// QuotePassages. Nil where they were not asked for.
	Passages []string `json:"passages,omitempty"`
	// PassagesAll: the whole text was looked at and every passage near
	// the search sent, so it has no distinct passage near the search
	// beyond them. False where the walk may not have brought them all.
	PassagesAll bool `json:"-"`
	// PassagesTextPart: the index holds only the first part of the
	// file's text. PassagesMeaningPart: it has the meaning of only its
	// first part; the rest was searched by its words.
	PassagesTextPart    bool `json:"-"`
	PassagesMeaningPart bool `json:"-"`
	// PassagesLooked: the walk sent what it knew of the file's text, and
	// the places in it with the words searched where there were words.
	PassagesLooked bool `json:"-"`
	// passageRows are the walk's passages rows of the file, and passagesSent
	// whether it marked all of its chunks as sent.
	passageRows  []WalkRow
	passagesSent bool
}

// QuotePassages sets the hit's passages: at most n quotes of its text
// round terms (QuoteTerms), from the walk's rows of it (Quotes). A hit
// the walk sent no rows of is left as it is.
func (h *SearchHit) QuotePassages(terms []string, n int) {
	if h.passageRows == nil {
		return
	}
	q := Quotes(h.passageRows, terms, n, h.passagesSent)
	h.Passages, h.PassagesAll, h.PassagesTextPart, h.PassagesMeaningPart, h.PassagesLooked = q.Passages, q.All, q.TextPart, q.MeaningPart, q.Looked
}

// jsLess is JavaScript's < on two strings: UTF-16 code unit order.
func jsLess(a, b string) bool {
	if !strings.ContainsFunc(a+b, func(r rune) bool { return r >= 0xe000 }) {
		return a < b
	}
	return compareUTF16(a, b) < 0
}

func compareUTF16(a, b string) int {
	ua, ub := utf16Units(a), utf16Units(b)
	for i := 0; i < len(ua) && i < len(ub); i++ {
		if ua[i] != ub[i] {
			return int(ua[i]) - int(ub[i])
		}
	}
	return len(ua) - len(ub)
}

// FuseRows is fuseRows: reciprocal rank fusion over walk rows. caps keeps
// each kind to its count; a kind absent from caps keeps all its rows.
func FuseRows(rows []WalkRow, caps map[string]int, limit int) []SearchHit {
	type key struct{ kind, path string }
	best := map[key]int{}
	var keys []key
	var kept []WalkRow
	passages := map[string][]WalkRow{}
	unknown := map[string]bool{}
	for _, row := range rows {
		if row.Kind == KindPassage {
			passages[row.Path] = append(passages[row.Path], row)
			continue
		}
		if row.Kind == KindMeaningUnknown {
			unknown[row.Path] = true
			continue
		}
		k := key{row.Kind, row.Path}
		if i, ok := best[k]; !ok {
			best[k] = len(kept)
			keys = append(keys, k)
			kept = append(kept, row)
		} else if row.R < kept[i].R {
			kept[i] = row
		}
	}
	byKind := map[string][]WalkRow{}
	for _, row := range kept {
		byKind[row.Kind] = append(byKind[row.Kind], row)
	}
	type file struct {
		score float64
		kinds []string
		rows  map[string]WalkRow
		// of is what each kind added to score.
		of map[string]float64
	}
	files := map[string]*file{}
	var paths []string
	// Per-model vector kinds (v1, v2, ...) rank beside the standard kinds,
	// so one hit can gather a rank from each model. Their names sort by
	// suffix; they are reported as KindVector.
	var models []string
	for kind := range byKind {
		if modelKind(kind) {
			models = append(models, kind)
		}
	}
	sort.Slice(models, func(a, b int) bool {
		n, _ := strconv.Atoi(models[a][1:])
		m, _ := strconv.Atoi(models[b][1:])
		return n < m
	})
	order := append(append([]string{}, kindOrder...), models...)
	ranked := map[string]bool{}
	for _, kind := range order {
		list := byKind[kind]
		sort.SliceStable(list, func(a, b int) bool {
			if list[a].R != list[b].R {
				return list[a].R < list[b].R
			}
			return jsLess(list[a].Path, list[b].Path)
		})
		n := len(list)
		c, ok := caps[kind]
		if !ok && modelKind(kind) {
			c, ok = caps[KindVector]
		}
		if ok && c < n {
			n = max(c, 0)
		}
		if n > 0 {
			ranked[kind] = true
		}
		for i, row := range list[:n] {
			f := files[row.Path]
			if f == nil {
				f = &file{rows: map[string]WalkRow{}, of: map[string]float64{}}
				files[row.Path] = f
				paths = append(paths, row.Path)
			}
			f.score += 1 / float64(RRFK+i+1)
			f.of[kind] = 1 / float64(RRFK+i+1)
			f.kinds = append(f.kinds, kind)
			f.rows[kind] = row
		}
	}
	// A file found by words whose meaning is not known counts its words
	// rank as its rank by each kind of meaning searched where that is
	// better (unknown.go): a kind of meaning that ranked some file.
	var meaning []string
	for _, kind := range order {
		if IsVectorKind(kind) && ranked[kind] {
			meaning = append(meaning, kind)
		}
	}
	for p := range unknown {
		f := files[p]
		if f == nil {
			continue
		}
		w, ok := f.of[KindFTS]
		if !ok {
			continue
		}
		for _, kind := range meaning {
			if w > f.of[kind] {
				f.score += w - f.of[kind]
			}
		}
	}
	hits := make([]SearchHit, 0, len(paths))
	for _, p := range paths {
		f := files[p]
		mode := f.kinds[0]
		main := f.rows[mode]
		sized := main
		for _, k := range kindOrder {
			if r, ok := f.rows[k]; ok && (r.Size != 0 || r.Mtime != 0) {
				sized = r
				break
			}
		}
		snippet := f.rows[KindFTS].Snippet
		if snippet == "" {
			snippet = f.rows[KindVector].Snippet
		}
		for _, k := range models {
			if snippet != "" {
				break
			}
			snippet = f.rows[k].Snippet
		}
		shown := mode
		kinds := make([]string, 0, len(f.kinds))
		for _, k := range f.kinds {
			if modelKind(k) {
				k = KindVector
			}
			if len(kinds) == 0 || kinds[len(kinds)-1] != k {
				kinds = append(kinds, k)
			}
		}
		if modelKind(shown) {
			shown = KindVector
		}
		rank := main.R
		hit := SearchHit{Path: p, Name: main.Name, Size: sized.Size, Mtime: sized.Mtime, Snippet: snippet, Score: f.score, Mode: shown, Kinds: kinds, Rank: &rank}
		if q, ok := passages[p]; ok {
			hit.passageRows = q
			// The walk marks a file all of whose chunks it sent ('all').
			hit.passagesSent = slices.ContainsFunc(q, func(r WalkRow) bool { return r.Name == "all" })
		}
		hits = append(hits, hit)
	}
	sort.SliceStable(hits, func(a, b int) bool {
		x, y := hits[a], hits[b]
		if x.Score != y.Score {
			return x.Score > y.Score
		}
		if prio(x.Mode) != prio(y.Mode) {
			return prio(x.Mode) < prio(y.Mode)
		}
		return jsLess(x.Path, y.Path)
	})
	if limit < len(hits) {
		hits = hits[:max(limit, 0)]
	}
	return hits
}

// QueryResult is a query's answer.
type QueryResult struct {
	Columns   []string   `json:"columns"`
	Rows      [][]string `json:"rows"`
	ElapsedMS int64      `json:"elapsedMs"`
	Truncated bool       `json:"truncated"`
}

// StripIndexPrefix is stripIndexPrefix: a cell relative to the index.
func (p *Planner) StripIndexPrefix(cell string) string {
	return strings.TrimPrefix(cell, p.rootPrefix())
}

// NamesFolders is whether plan's rows are folders, named in their first
// column. SQL of your own names what it likes, so its rows are left alone.
func (plan Plan) NamesFolders() bool {
	return !plan.Raw && len(plan.Columns) > 0 && plan.Columns[0] == "directory"
}

// IsTop is whether cell, a folder relative to the index, is the index's own
// top, which has no path within it and so is still whole.
func (p *Planner) IsTop(cell string) bool { return cell == "" || cell == p.RootPath() }

// Rows is query.ts's parse and its raw counterpart: the rows of a plan's
// output, cells relative to the index, at most MaxRows. A raw plan's
// columns are named as RawColumns says.
func (p *Planner) Rows(plan Plan, stdout string) QueryResult {
	fields := len(plan.Columns)
	var rows [][]string
	for _, l := range strings.Split(stdout, "\n") {
		if l == "" {
			continue
		}
		r := strings.Split(l, Delim)
		for i := range r {
			r[i] = p.StripIndexPrefix(r[i])
		}
		if plan.Raw || len(r) >= fields {
			rows = append(rows, r)
		}
	}
	cols := plan.Columns
	if plan.Raw {
		width := 1
		if len(rows) > 0 {
			width = 0
			for _, r := range rows {
				width = max(width, len(r))
			}
		}
		cols = RawColumns(plan.Stages.E, width, len(rows) > 0)
	}
	res := QueryResult{Columns: cols, Rows: rows, Truncated: len(rows) > MaxRows}
	if res.Rows == nil {
		res.Rows = [][]string{}
	}
	if res.Truncated {
		res.Rows = res.Rows[:MaxRows]
	}
	return res
}

var dbPathRe = regexp.MustCompile(`: /[^` + jsSpace + `"]+db\.db`)
var errorWord = regexp.MustCompile(`(?i)Error`)

// RawError is rawRun's error for raw SQL that printed nothing and failed:
// its first error line without the database's path, or nil.
func RawError(stdout, stderr string) error {
	if strings.Trim(stdout, "\n") != "" || !errorWord.MatchString(stderr) {
		return nil
	}
	first := "query failed"
	for _, l := range strings.Split(stderr, "\n") {
		if errorWord.MatchString(l) {
			first = l
			break
		}
	}
	first = dbPathRe.ReplaceAllString(first, "")
	if u := utf16Units(first); len(u) > 300 {
		first = utf16String(u[:300])
	}
	return newBadRequest(first)
}
