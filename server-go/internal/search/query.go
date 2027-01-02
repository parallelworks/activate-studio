package search

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// QueryFailure is a library a query across several could not ask.
type QueryFailure struct {
	Library string `json:"library"`
	Error   string `json:"error"`
}

// QueryResult is query.ts's QueryResult, in its key order. TopRows are the
// rows whose folder is a library's own top, which has no path within the
// library: they are named by topName, and open the library.
type QueryResult struct {
	Columns       []string             `json:"columns"`
	Rows          [][]string           `json:"rows"`
	RowLibraries  []string             `json:"rowLibraries,omitempty"`
	TopRows       []int                `json:"topRows,omitempty"`
	ElapsedMS     int64                `json:"elapsedMs"`
	Truncated     bool                 `json:"truncated"`
	Failed        *[]QueryFailure      `json:"failed,omitempty"`
	Engine        string               `json:"engine,omitempty"`
	MergeReason   string               `json:"mergeReason,omitempty"`
	Omitted       []libraries.Omission `json:"omitted,omitempty"`
	hasRowLibrary bool

	// Nested says, of totals added up across libraries, which of them are
	// inside another's folder, whose files are counted in both.
	Nested string `json:"nested,omitempty"`
}

// MarshalJSON keeps rowLibraries: [] across several libraries.
func (q QueryResult) MarshalJSON() ([]byte, error) {
	type plain QueryResult
	b, err := marshalJS(plain(q))
	if err != nil || !q.hasRowLibrary || len(q.RowLibraries) > 0 {
		return b, err
	}
	s := string(b)
	i := strings.Index(s, `,"elapsedMs"`)
	return []byte(s[:i] + `,"rowLibraries":[]` + s[i:]), nil
}

// QuerySQL is querySql's answer.
type QuerySQL struct {
	Stages   []gufi.Stage   `json:"stages"`
	Commands []QueryCommand `json:"commands"`
}

// QueryCommand is a GufiCommand of querySql.
type QueryCommand struct {
	Engine  string `json:"engine"`
	Site    string `json:"site,omitempty"`
	Shell   string `json:"shell,omitempty"`
	Command string `json:"command"`
}

// topName is what a query's rows and exports call a library's own top
// folder. The name alone would read as a folder of that name inside the
// library, which it may well hold.
func topName(label string) string { return label + " (top folder)" }

func (e *Engine) planner(ctx context.Context, l libraries.Library, labels bool) (*gufi.Planner, error) {
	p := &gufi.Planner{IndexRoot: l.IndexRoot, Top: topName(l.Label), Direct: libraries.ReadsEntries([]libraries.Library{l})}
	if ext := ExternalPattern(); ext != nil {
		switch {
		case l.ExtText:
			p.ExtText, p.External = true, *ext
		case l.Caps.ExtText && l.Caps.FullText:
			// Text in its shards and the Studio's words in some folders.
			p.ExtMixed, p.External = true, *ext
		case l.ExtCounting && !l.Caps.FullText:
			// Still being counted, with no text in its top levels: read as
			// mixed, the shards in every folder and the words where a
			// folder has them. (With words alone at the top, it is read as
			// the Studio's until the count says otherwise.)
			p.ExtMixed, p.External = true, *ext
		}
	}
	if l.Remote() {
		t, err := e.Target(l.IndexRoot)
		if err != nil {
			return nil, err
		}
		p.IndexRoot = t.IndexRoot
	}
	if labels {
		if err := e.plannerLabels(ctx, p, l); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// plannerLabels gives p what a label condition over l is compiled from.
// The shared library read as the person has the folder labels of their own
// reading of its index (PersonLabels; its files' own are in the index), in
// one list (OneList), since its literals are hidden: a folder they may not
// open lends nothing to the condition. Labels that cannot be read, or not
// all, are said in p.Labels (queryGap).
func (e *Engine) plannerLabels(ctx context.Context, p *gufi.Planner, l libraries.Library) error {
	person := e.personRoot(l.IndexRoot)
	p.OneList = person
	if e.Tags == nil {
		return nil
	}
	a, _ := filepath.Abs(l.IndexRoot)
	b, _ := filepath.Abs(e.GufiIndex)
	switch ents, ok := e.Tags.Library.EntriesForIndexRoot(l.IndexRoot); {
	case person:
		m, err := e.PersonLabels(ctx, l.IndexRoot)
		if err != nil {
			return e.labelsUnread(ctx, p, l, err)
		}
		p.Labels.Dirs = m.Dirs()
	case !l.Remote() && a == b:
		// Its files' labels are in the index, but those of a filesystem
		// that takes none, which the Studio keeps.
		var err error
		if p.Labels.Dirs, p.Labels.Files, p.Labels.Part, err = e.Tags.QueryLabels(ctx); err != nil {
			return e.labelsUnread(ctx, p, l, err)
		}
	case ok:
		p.Labels.Dirs, p.Labels.Files = ents, ents
	default:
		// None are kept for it, or the file they are in cannot be read.
		if err := e.Tags.Library.Unread(kb.StateKey(l.ID, l.IndexRoot)); err != nil {
			return e.labelsUnread(ctx, p, l, err)
		}
		p.Labels.Dirs = []gufi.LabelEntry{}
	}
	return nil
}

// labelsUnread puts err, why l's labels could not be read, in p, or is
// ctx's own error where the asking was stopped.
func (e *Engine) labelsUnread(ctx context.Context, p *gufi.Planner, l libraries.Library, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	p.Labels.Unread = e.labelWhy(ctx, l, err)
	return nil
}

// notQueried refuses a query of one library for gap, why it is left out.
func notQueried(gap *libraries.Omission) error {
	return apierr.New(409, "%s cannot be queried: %s", gap.Label, gap.Reason)
}

func labelFilter(body []byte) bool {
	var b struct {
		Builder *struct {
			Filters []struct {
				Field any `json:"field"`
			} `json:"filters"`
		} `json:"builder"`
	}
	if json.Unmarshal(body, &b) != nil || b.Builder == nil {
		return false
	}
	for _, f := range b.Builder.Filters {
		if f.Field == "label" {
			return true
		}
	}
	return false
}

func (e *Engine) planFor(ctx context.Context, l libraries.Library, body []byte) (*gufi.Planner, gufi.Plan, error) {
	p, err := e.planner(ctx, l, labelFilter(body))
	if err != nil {
		return nil, gufi.Plan{}, err
	}
	plan, err := p.PlanFor(body)
	return p, plan, err
}

func capThreads(args []string) []string {
	out := append([]string(nil), args...)
	for i := 1; i < len(out); i++ {
		if out[i-1] == "-n" {
			n, err := strconv.Atoi(out[i])
			if err != nil || n == 0 {
				n = 4
			}
			out[i] = strconv.Itoa(min(n, 4))
		}
	}
	return out
}

// planCommand is planCommand.
func (e *Engine) planCommand(p *gufi.Planner, l libraries.Library, plan gufi.Plan) (QueryCommand, error) {
	if l.Remote() {
		t, err := e.Target(l.IndexRoot)
		if err != nil {
			return QueryCommand{}, err
		}
		sub, err := gufi.CleanSubtree(plan.Subtree)
		if err != nil {
			return QueryCommand{}, err
		}
		target := t.IndexRoot
		if sub != "" {
			target = path.Join(t.IndexRoot, sub)
		}
		argv := append(append([]string{libraries.GufiTool(t.GufiBin, "")}, capThreads(plan.Args())...), target)
		for i, a := range argv {
			argv[i] = gufi.ShellQuote(a)
		}
		return QueryCommand{Engine: "gufi_query", Site: remote.SiteName(t.Site), Shell: strings.Join(remote.ShellFor(t.Site), " "), Command: strings.Join(argv, " ")}, nil
	}
	c, err := p.Command(e.GufiBin, plan)
	return QueryCommand{Engine: "gufi_query", Command: c}, err
}

// QuerySQL is querySql: the SQL and commands of a query, without running it.
func (e *Engine) QuerySQL(ctx context.Context, body []byte, viewer libraries.Viewer, label string) (*QuerySQL, error) {
	libs, _, err := e.Reg.Scope(ctx, libraryParam(body), viewer, label)
	if err == nil {
		err = libraries.Reachable(ctx, e.foldersOn(), libs...)
	}
	if err != nil {
		return nil, err
	}
	out := &QuerySQL{Stages: []gufi.Stage{}, Commands: []QueryCommand{}}
	var unread *libraries.Omission
	for _, l := range libs {
		p, plan, err := e.planFor(ctx, l, body)
		if err != nil {
			return nil, err
		}
		if gap := labelGap(l, p); gap != nil && !gap.Partial {
			unread = gap // it would not be asked
			continue
		}
		c, err := e.planCommand(p, l, plan)
		if err != nil {
			return nil, err
		}
		if len(out.Commands) == 0 {
			out.Stages = plan.List()
			if out.Stages == nil {
				out.Stages = []gufi.Stage{}
			}
		}
		out.Commands = append(out.Commands, c)
	}
	if len(libs) == 0 {
		return nil, apierr.New(404, "no library to query")
	}
	if len(out.Commands) == 0 {
		return nil, notQueried(unread)
	}
	return out, nil
}

// libraryParam is the body's library: a string, or a list of them.
func libraryParam(body []byte) []string {
	var b struct {
		Library any `json:"library"`
	}
	json.Unmarshal(body, &b)
	switch v := b.Library.(type) {
	case string:
		return []string{v}
	case []any:
		var out []string
		for _, x := range v {
			out = append(out, jsStr(x))
		}
		return out
	}
	return nil
}

func jsStr(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(x)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// run is query.ts's run: the plan's gufi_query on the library's index.
func (e *Engine) run(ctx context.Context, l libraries.Library, args []string, subtree string) (stdout, stderr string, err error) {
	if l.Remote() {
		sub, err := gufi.CleanSubtree(subtree)
		if err != nil {
			return "", "", err
		}
		out, err := e.RemoteQuery(ctx, l.IndexRoot, capThreads(args), sub)
		return out, "", err
	}
	scope, err := gufi.ScopePath(l.IndexRoot, subtree)
	if err != nil {
		return "", "", err
	}
	args, done, err := e.longArgs(args)
	if err != nil {
		return "", "", err
	}
	defer done()
	return e.runHere(ctx, args, scope)
}

// runHere is run on this computer, from the index folders from.
func (e *Engine) runHere(ctx context.Context, args []string, from ...string) (stdout, stderr string, err error) {
	res, rerr := e.runTraced(ctx, append(append([]string{}, args...), from...), 60*time.Second)
	se := res.Stderr
	if errors.Is(rerr, gufi.ErrStopping) {
		return "", se, rerr
	}
	so := string(res.Stdout)
	failed := rerr != nil || res.ExitCode != 0 || res.Signal != ""
	if failed && so == "" {
		msg := se
		if len(msg) > 500 {
			msg = utf16String(utf16Units(msg)[:min(500, len(utf16Units(msg)))])
		}
		if msg == "" {
			if rerr != nil {
				msg = rerr.Error()
			} else {
				msg = "Command failed: gufi_query"
			}
		}
		return "", se, errors.New(msg)
	}
	noteUnread(ctx, se, res.StderrCut)
	noteMissing(ctx, se)
	return so, se, nil
}

// runTraced runs gufi_query here with argv, noted in the request's trace.
func (e *Engine) runTraced(ctx context.Context, argv []string, timeout time.Duration) (gufi.Result, error) {
	t0 := time.Now()
	res, err := e.Local.Run(ctx, gufi.Command{Tool: gufi.ToolQuery, Args: argv, Timeout: timeout})
	o := gufitrace.Run{Start: t0, Elapsed: res.Elapsed}
	if res.Signal != "" {
		o.Signal = res.Signal
	} else if err != nil && res.Elapsed == 0 {
		o.Error = err.Error()
	} else {
		c := res.ExitCode
		o.Code = &c
	}
	se := res.Stderr
	o.Stderr, o.Cut = &se, res.StderrCut
	gufitrace.Note(ctx, append([]string{filepath.Join(e.GufiBin, "gufi_query")}, argv...), o)
	return res, err
}

// RunPlan is runPlan.
func (e *Engine) RunPlan(ctx context.Context, p *gufi.Planner, l libraries.Library, plan gufi.Plan) (QueryResult, error) {
	t0 := time.Now()
	kept, stamp, ok := e.keptAnswer(ctx, l, plan)
	if ok {
		kept.ElapsedMS = time.Since(t0).Milliseconds()
		return kept, nil
	}
	if l.Remote() {
		t, err := e.Target(l.IndexRoot)
		if err != nil {
			return QueryResult{}, err
		}
		if err := tooLongThere(t.Site, plan); err != nil {
			return QueryResult{}, err
		}
	}
	so, se, err := e.run(ctx, l, plan.Args(), plan.Subtree)
	if len(plan.Stages.C) > 0 && ((err != nil && unknownOptionRe.MatchString(err.Error())) || unknownOptionRe.MatchString(se)) {
		// A GUFI without --internal-copy, which prints its usage on stdout
		// and the option on stderr: the shards' text alone.
		plan.Stages.C = nil
		so, se, err = e.run(ctx, l, plan.Args(), plan.Subtree)
	}
	if err != nil {
		return QueryResult{}, err
	}
	if plan.Raw {
		if err := gufi.RawError(so, se); err != nil {
			return QueryResult{}, err
		}
	}
	r := p.Rows(plan, so)
	res := QueryResult{Columns: r.Columns, Rows: r.Rows, ElapsedMS: time.Since(t0).Milliseconds(), Truncated: r.Truncated}
	if se == "" {
		e.keep(ctx, l, plan, stamp, res)
	}
	return res, nil
}

func readsWords(plan gufi.Plan) bool { return planNames(plan, wordsRe) }

// textRe is every table of an index that holds text of files, or numbers
// made from it: words, gchunks and gvec with the tables sqlite keeps for
// them, and GUFI's external databases.
var textRe = regexp.MustCompile(`(?i)word|chunk|gvec|ext_|extdb`)

type administersKey struct{}

// Administers marks ctx as the request of a person who administers the
// Studio.
func Administers(ctx context.Context) context.Context {
	return context.WithValue(ctx, administersKey{}, true)
}

// textWaits is the gap of a query that reads the main library's text while
// its index is not yet in step with the rule links are opened by
// (app.LinksInStep), and nil for an administrator's.
func (e *Engine) textWaits(ctx context.Context, l libraries.Library, plan gufi.Plan) *libraries.Omission {
	if l.IndexRoot != e.GufiIndex || ctx.Value(administersKey{}) != nil || !planNames(plan, textRe) || app.LinksInStep(e.IndexBase) {
		return nil
	}
	return &libraries.Omission{ID: l.ID, Label: l.Label, Reason: "its index is being updated, so its text cannot be queried until that is done"}
}

// planNames says whether a statement of plan matches re.
func planNames(plan gufi.Plan, re *regexp.Regexp) bool {
	stmts := append([]string{plan.Stages.I, plan.Stages.E, plan.Stages.K, plan.Stages.J, plan.Stages.G}, plan.Stages.X...)
	for _, c := range plan.Stages.C {
		stmts = append(stmts, c[1])
	}
	for _, s := range stmts {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}

// labelGap is why l is left out of a query with a label condition, or
// answered in part: its labels could not be read, or not all.
func labelGap(l libraries.Library, p *gufi.Planner) *libraries.Omission {
	why := p.Labels.Unread
	if why == "" {
		why = p.Labels.Part
	}
	if why == "" {
		return nil
	}
	return &libraries.Omission{ID: l.ID, Label: l.Label, Reason: why, Partial: p.Labels.Unread == ""}
}

func (e *Engine) queryGap(ctx context.Context, l libraries.Library, p *gufi.Planner, plan gufi.Plan) *libraries.Omission {
	gap, labels := e.planGap(ctx, l, plan), labelGap(l, p)
	switch {
	case gap == nil || labels != nil && gap.Partial && !labels.Partial:
		return labels
	case labels != nil && gap.Partial:
		both := *gap
		both.Reason += "; " + labels.Reason
		return &both
	}
	return gap
}

// labelsInPart is whether om says that l's labels were read in part, which
// is then all that is said of a folder of its index not read.
func labelsInPart(om *libraries.Omissions, l libraries.Library) bool {
	return slices.ContainsFunc(om.Items(), func(o libraries.Omission) bool {
		return o.ID == l.ID && strings.Contains(o.Reason, kb.LabelsInPart)
	})
}

// planGap is queryGap but for the labels.
func (e *Engine) planGap(ctx context.Context, l libraries.Library, plan gufi.Plan) *libraries.Omission {
	if wait := e.textWaits(ctx, l, plan); wait != nil {
		return wait
	}
	gap := e.Reg.Gap(l, false, false)
	if gap != nil && !gap.Partial {
		return gap
	}
	building := l.Build != nil && (l.Build.State == "building" || l.Build.State == "updating")
	if readsWords(plan) && !l.Primary && !l.Caps.FullText && (building || e.Reg.Lacks(l, "fullText")) {
		reason := "its index has no extracted text, so text conditions match nothing there"
		if building {
			reason = "its text is being read, so text conditions match nothing there yet"
		}
		if gap != nil {
			g := *gap
			g.Reason += "; " + reason
			return &g
		}
		return &libraries.Omission{ID: l.ID, Label: l.Label, Reason: reason, Partial: true}
	}
	return gap
}

type mergeOrd struct {
	col     int
	numeric bool
	desc    bool
	limit   int
	groupBy int // -1: none
	sum     []int
}

func clampNum(v any, d, lo, hi int) int {
	f := d
	switch x := v.(type) {
	case float64:
		if x != 0 {
			f = int(x)
		}
	case string:
		if n, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil && n != 0 {
			f = int(n)
		}
	case bool:
		if x {
			f = 1
		}
	}
	return min(max(f, lo), hi)
}

func mergeOrder(body []byte) *mergeOrd {
	var b struct {
		N       any `json:"n"`
		Canned  any `json:"canned"`
		Builder *struct {
			Limit   any `json:"limit"`
			Dir     any `json:"dir"`
			Source  any `json:"source"`
			Sort    any `json:"sort"`
			GroupBy any `json:"groupBy"`
		} `json:"builder"`
	}
	json.Unmarshal(body, &b)
	n := clampNum(b.N, 25, 1, gufi.MaxRows)
	switch b.Canned {
	case "largest":
		return &mergeOrd{1, true, true, n, -1, nil}
	case "newest", "recent":
		return &mergeOrd{2, false, true, n, -1, nil}
	case "oldest":
		return &mergeOrd{2, false, false, n, -1, nil}
	case "big_directories":
		return &mergeOrd{2, true, true, n, -1, nil}
	case "by_extension":
		return &mergeOrd{2, true, true, n, 0, []int{1, 2}}
	}
	bb := b.Builder
	if bb == nil {
		return nil
	}
	limit := clampNum(bb.Limit, 50, 1, gufi.MaxRows)
	desc := bb.Dir != "asc"
	byFiles := 2
	if bb.Sort == "files" {
		byFiles = 1
	}
	switch {
	case bb.Source == "directories":
		return &mergeOrd{byFiles, true, desc, limit, -1, nil}
	case bb.GroupBy == "extension" || bb.GroupBy == "owner":
		return &mergeOrd{byFiles, true, desc, limit, 0, []int{1, 2}}
	case bb.GroupBy == "directory":
		return &mergeOrd{byFiles, true, desc, limit, -1, nil}
	case bb.Sort == "name":
		return &mergeOrd{0, false, desc, limit, -1, nil}
	case bb.Sort == "modified":
		return &mergeOrd{2, false, desc, limit, -1, nil}
	}
	return &mergeOrd{1, true, desc, limit, -1, nil}
}

type tagged struct {
	id  string
	row []string
}

func numOr0(s string) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		if strings.TrimSpace(s) == "" {
			return 0
		}
		return 0
	}
	return f
}

func cell(r []string, i int) string {
	if i < len(r) {
		return r[i]
	}
	return "undefined"
}

func mergeRows(rows []tagged, o *mergeOrd) []tagged {
	out := rows
	if o != nil && o.groupBy >= 0 {
		var order []string
		sums := map[string]*tagged{}
		for _, t := range out {
			k := cell(t.row, o.groupBy)
			cur := sums[k]
			if cur == nil {
				sums[k] = &tagged{"all", append([]string(nil), t.row...)}
				order = append(order, k)
				continue
			}
			for _, c := range o.sum {
				for len(cur.row) <= c {
					cur.row = append(cur.row, "")
				}
				cur.row[c] = jsNum(numOr0(cur.row[c]) + numOr0(cell(t.row, c)))
			}
		}
		out = nil
		for _, k := range order {
			out = append(out, *sums[k])
		}
	}
	if o != nil {
		c := o.col
		s := append([]tagged(nil), out...)
		sort.SliceStable(s, func(i, j int) bool {
			var x float64
			if o.numeric {
				x = numOr0(cell(s[i].row, c)) - numOr0(cell(s[j].row, c))
			} else {
				x = float64(strings.Compare(cell(s[i].row, c), cell(s[j].row, c)))
			}
			if o.desc {
				return x > 0
			}
			return x < 0
		})
		if len(s) > o.limit {
			s = s[:o.limit]
		}
		out = s
	}
	return out
}

func jsNum(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// QueryScope is queryScope: a query on one library, or merged across
// several: across several, one gufi_vt statement where it can carry the
// query (engine "gufi_vt"), else each library's rows merged here.
func (e *Engine) QueryScope(ctx context.Context, body []byte, viewer libraries.Viewer, label string) (*QueryResult, error) {
	return e.queryScope(ctx, body, viewer, label, nil)
}

// queryScope is QueryScope, for a canned query held to the labels held
// where there are any (labeledQuery): then each library is asked alone.
func (e *Engine) queryScope(ctx context.Context, body []byte, viewer libraries.Viewer, label string, held []string) (*QueryResult, error) {
	libs, omittedList, err := e.Reg.Scope(ctx, libraryParam(body), viewer, label)
	if err == nil {
		err = libraries.Reachable(ctx, e.foldersOn(), libs...)
	}
	if err != nil {
		return nil, err
	}
	om := &libraries.Omissions{}
	om.Set(omittedList)
	if len(libs) == 1 {
		l := libs[0]
		if !l.Remote() && !e.GufiInstalled() {
			return nil, apierr.New(503, "GUFI is not installed here")
		}
		p, plan, err := e.planFor(ctx, l, body)
		if err != nil {
			return nil, err
		}
		if gap := e.queryGap(ctx, l, p, plan); gap != nil {
			if !gap.Partial {
				return nil, notQueried(gap)
			}
			om.Add(*gap)
		}
		var r QueryResult
		ctx, unread := e.heedUnread(ctx, l)
		if len(held) == 0 {
			r, err = e.RunPlan(ctx, p, l, plan)
		} else {
			var left *libraries.Omission
			if r, left, err = e.labeledQuery(ctx, l, p, body, held); left != nil {
				if !left.Partial {
					return nil, notQueried(left)
				}
				om.Add(*left)
			}
		}
		if err != nil {
			var kb *apierr.Error
			if errors.As(err, &kb) {
				if hint := libraries.FormatFailure(kb.Message, l.Format); hint != "" {
					return nil, apierr.New(kb.Status, "%s: %s", l.Label, hint)
				}
			}
			return nil, err
		}
		if gap := unread(); gap != nil {
			if !gap.Partial {
				return nil, notQueried(gap)
			}
			if !labelsInPart(om, l) {
				om.Add(*gap)
			}
		}
		if plan.NamesFolders() {
			rows := make([][]string, len(r.Rows)) // r's may be kept for the next ask
			for i, row := range r.Rows {
				rows[i] = row
				if p.IsTop(cell(row, 0)) {
					rows[i] = append([]string{p.Top}, row[1:]...)
					r.TopRows = append(r.TopRows, i)
				}
			}
			r.Rows = rows
		}
		r.Omitted = om.Items()
		return &r, nil
	}
	t0 := time.Now()
	order := mergeOrder(body)
	type planned struct {
		l    libraries.Library
		p    *gufi.Planner
		plan gufi.Plan
	}
	var all, plans []planned
	for _, l := range libs {
		p, plan, err := e.planFor(ctx, l, body)
		if err != nil {
			return nil, err
		}
		all = append(all, planned{l, p, plan})
	}
	for _, x := range all {
		gap := e.queryGap(ctx, x.l, x.p, x.plan)
		if gap != nil {
			om.Add(*gap)
		}
		if gap == nil || gap.Partial {
			plans = append(plans, x)
		}
	}
	if len(plans) == 0 {
		cols := []string{"library"}
		if len(all) > 0 {
			cols = append(cols, all[0].plan.Columns...)
		}
		failed := []QueryFailure{}
		for _, o := range om.Items() {
			if !o.Partial {
				failed = append(failed, QueryFailure{o.Label, o.Reason})
			}
		}
		return &QueryResult{Columns: cols, Rows: [][]string{}, hasRowLibrary: true, Failed: &failed, Engine: "merge", Omitted: om.Items()}, nil
	}
	// Libraries whose folders hold one another: a file both give is the
	// closer one's row, and a total added up from both is said to count
	// such files twice (nested.Nesting).
	var queried []libraries.Library
	for _, x := range plans {
		queried = append(queried, x.l)
	}
	nest := e.nestingFor(queried)
	var rows []tagged
	var failed []QueryFailure
	engine, mergeReason := "merge", ""
	eligible, locatable := true, true
	for _, x := range plans {
		eligible = eligible && VtEligible(x.plan)
	}
	if eligible {
		for _, x := range plans {
			locatable = locatable && e.VtLocatable(x.l)
		}
	}
	switch {
	case len(held) > 0:
		mergeReason = "each library's labeled files are its own"
	case slices.ContainsFunc(plans, func(x planned) bool { return x.plan.Tables }):
		mergeReason = "a label is on too many files for one statement"
	case !eligible:
		mergeReason = "the query has a double quote outside a string, which gufi_vt cannot take"
	case !locatable:
		mergeReason = "a library's path cannot be given to gufi_vt"
	case !e.GufiVtAvailable(ctx):
		mergeReason = "this computer's GUFI has no gufi_vt with remote locations"
	default:
		// The outer ORDER BY is exact for numbers and timestamps; names, and
		// grouped totals, are ordered here.
		var pushed *VtOrder
		if order != nil && order.groupBy < 0 && order.numeric {
			pushed = &VtOrder{Col: order.col, Desc: order.desc, Limit: order.limit * nest.Depth()}
		}
		items := make([]VtItem, len(plans))
		for i, x := range plans {
			items[i] = VtItem{Lib: x.l, Plan: x.plan}
		}
		r, err := e.RunAcross(ctx, items, pushed)
		if err == nil {
			engine = "gufi_vt"
			rows = []tagged{}
			for _, t := range r.Rows {
				rows = append(rows, tagged{t.ID, t.Row})
			}
			for _, o := range r.Unread {
				if !o.Partial || !labelsInPart(om, libraries.Library{ID: o.ID}) {
					om.Add(o)
				}
			}
			failed = []QueryFailure{}
			for _, f := range r.Failed {
				failed = append(failed, QueryFailure{f.Library, f.Error})
			}
		} else if ctx.Err() != nil {
			// Stopped, as where the page asks another: nothing to fall back for.
			return nil, ctx.Err()
		} else if errors.Is(err, gufi.ErrStopping) {
			return nil, err
		} else {
			vtFallbacks.Add(1)
			mergeReason = "gufi_vt failed: " + jsSlice(err.Error(), 200)
			if e.Log != nil {
				e.Log.Warn("gufi_vt query fell back to the per-library merge: " + err.Error())
			}
		}
	}
	if engine == "merge" {
		type part struct {
			rows []tagged
			err  string
			ok   bool
			left *libraries.Omission
		}
		parts := make([]part, len(plans))
		done := make(chan struct{}, len(plans))
		for i, x := range plans {
			go func(i int, x planned) {
				defer func() { done <- struct{}{} }()
				if !x.l.Remote() && !(e.GufiInstalled() && exists(x.l.IndexRoot)) {
					parts[i] = part{err: "index not built yet"}
					return
				}
				var r QueryResult
				var left *libraries.Omission
				var err error
				ctx, unread := e.heedUnread(ctx, x.l)
				if len(held) == 0 {
					r, err = e.RunPlan(ctx, x.p, x.l, x.plan)
				} else {
					r, left, err = e.labeledQuery(ctx, x.l, x.p, body, held)
				}
				if err != nil {
					parts[i] = part{err: jsSlice(err.Error(), 300)}
					return
				}
				var rows []tagged
				for _, row := range r.Rows {
					rows = append(rows, tagged{x.l.ID, row})
				}
				parts[i] = part{rows: rows, ok: true, left: left}
				if gap := unread(); gap != nil && !gap.Partial {
					parts[i] = part{ok: true, left: gap}
				} else if gap != nil && left == nil && !labelsInPart(om, x.l) {
					parts[i].left = gap
				}
			}(i, x)
		}
		for range plans {
			<-done
		}
		rows, failed = nil, []QueryFailure{}
		for i, p := range parts {
			if p.left != nil {
				om.Add(*p.left)
			}
			if p.ok {
				rows = append(rows, p.rows...)
			} else {
				failed = append(failed, QueryFailure{plans[i].l.Label, p.err})
			}
		}
	}
	labels := map[string]string{}
	byLabel := map[string]libraries.Library{}
	for _, l := range libs {
		labels[l.ID] = l.Label
		byLabel[l.Label] = l
	}
	width := 1
	for _, t := range rows {
		width = max(width, len(t.row))
	}
	cols := []string{"library"}
	if plans[0].plan.Raw {
		cols = append(cols, gufi.RawColumns(plans[0].plan.Stages.E, width, len(rows) > 0)...)
	} else {
		cols = append(cols, plans[0].plan.Columns...)
	}
	nested := ""
	if nest != nil && !plans[0].plan.Raw {
		if order != nil && order.groupBy >= 0 {
			// gufi_vt adds up a host's libraries in one statement, under one
			// of them: there, both having answered is all that is known.
			gave := map[string]bool{}
			if engine == "gufi_vt" {
				for _, x := range plans {
					gave[x.l.ID] = !slices.ContainsFunc(failed, func(f QueryFailure) bool { return f.Library == x.l.Label })
				}
			} else {
				for _, t := range rows {
					gave[t.id] = true
				}
			}
			nested = nestedTotals(nest, gave, labels)
		} else {
			col := slices.Index(plans[0].plan.Columns, "path")
			if col < 0 {
				col = slices.Index(plans[0].plan.Columns, "directory")
			}
			if col >= 0 {
				rows = dropRows(nest, rows, col)
			}
		}
	}
	merged := mergeRows(rows, order)
	for _, f := range failed {
		if l, ok := byLabel[f.Library]; ok {
			om.Add(libraries.Omission{ID: l.ID, Label: l.Label, Reason: e.failureReason(ctx, l, errors.New(f.Error)), Partial: false})
		}
	}
	for _, o := range om.Items() {
		if o.Partial {
			continue
		}
		seen := false
		for _, f := range failed {
			seen = seen || f.Library == o.Label
		}
		if !seen {
			failed = append(failed, QueryFailure{o.Label, o.Reason})
		}
	}
	res := &QueryResult{Columns: cols, Rows: [][]string{}, hasRowLibrary: true, ElapsedMS: time.Since(t0).Milliseconds(),
		Truncated: len(merged) > gufi.MaxRows, Failed: &failed, Engine: engine, Omitted: om.Items(), Nested: nested}
	planners := map[string]*gufi.Planner{}
	if plans[0].plan.NamesFolders() {
		for _, x := range plans {
			planners[x.l.ID] = x.p
		}
	}
	for i, t := range merged {
		if i >= gufi.MaxRows {
			break
		}
		name := labels[t.id]
		if t.id == "all" {
			name = "all"
		} else if name == "" {
			name = t.id
		}
		row := append([]string{name}, t.row...)
		if p := planners[t.id]; p != nil && p.IsTop(cell(t.row, 0)) {
			row[1] = p.Top
			res.TopRows = append(res.TopRows, i)
		}
		res.Rows = append(res.Rows, row)
		res.RowLibraries = append(res.RowLibraries, t.id)
	}
	if engine == "merge" && len(plans) > 1 {
		res.MergeReason = mergeReason
	}
	return res, nil
}

// vtFallbacks counts gufi_vt statements that failed and were answered by
// the merge instead (vtFallbackCount).
var vtFallbacks atomic.Int64

// VtFallbackCount is vtFallbackCount.
func VtFallbackCount() int64 { return vtFallbacks.Load() }

func exists(p string) bool { _, err := os.Stat(p); return err == nil }
