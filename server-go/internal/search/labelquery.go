package search

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// A canned query held to labels (a chat's Scope) counts the files that
// carry one of them alone. As for a search (labelwalk.go), which paths
// those are is read first, and the query reads each folder's files through
// a view of them (gufi's Planner.Only). A library whose labels cannot be
// read is left out and named, never counted without the limit.

// QueryLabeled is QueryScope of a canned query of the files that carry one
// of labels; with no labels it is QueryScope.
func (e *Engine) QueryLabeled(ctx context.Context, body []byte, viewer libraries.Viewer, label string, labels []string) (*QueryResult, error) {
	return e.queryScope(ctx, body, viewer, label, labels)
}

// labeledQuery is the answer of body, a canned query, for the files of l
// that carry one of labels. left is why l is left out or, Partial, what of
// its labels was not read. p is l's planner.
func (e *Engine) labeledQuery(ctx context.Context, l libraries.Library, p *gufi.Planner, body []byte, labels []string) (res QueryResult, left *libraries.Omission, err error) {
	t0 := time.Now()
	plan, err := p.PlanFor(body)
	if err != nil {
		return res, nil, err
	}
	if plan.Kept == nil {
		return res, nil, apierr.New(400, "only a canned query can be limited to labels")
	}
	sub, err := gufi.CleanSubtree(plan.Subtree)
	if err != nil {
		return res, nil, err
	}
	res = QueryResult{Columns: plan.Columns, Rows: [][]string{}}
	paths, part, err := e.labelPathsInTime(ctx, l, kb.WantedLabels(labels))
	if err != nil {
		return res, &libraries.Omission{ID: l.ID, Label: l.Label, Reason: err.Error()}, nil
	}
	if part != "" {
		left = &libraries.Omission{ID: l.ID, Label: l.Label, Reason: part, Partial: true}
	}
	if paths = labeledUnder(paths, sub); len(paths) == 0 {
		return res, left, nil
	}
	root, err := e.printedRoot(l.IndexRoot)
	if err != nil {
		return res, left, err
	}
	set := []gufi.LabeledRoot{{Root: root, Paths: paths}}
	var rows [][]string
	if l.Remote() {
		rows, err = e.labeledQueryThere(ctx, l, p, body, set, sub)
	} else {
		rows, err = e.labeledQueryHere(ctx, p, body, set)
	}
	if err != nil {
		return res, left, err
	}
	if len(rows) > gufi.MaxRows {
		rows, res.Truncated = rows[:gufi.MaxRows], true
	}
	res.Rows = append(res.Rows, rows...)
	res.ElapsedMS = time.Since(t0).Milliseconds()
	return res, left, nil
}

// labeledUnder is which of paths, none inside another, are in the folder
// sub, or sub itself where one of them holds it.
func labeledUnder(paths []string, sub string) []string {
	if sub == "" {
		return paths
	}
	if coverOf(paths).has(sub) {
		return []string{sub}
	}
	return slices.DeleteFunc(slices.Clone(paths), func(p string) bool { return !strings.HasPrefix(p, sub+"/") })
}

// planOnly is body's plan for the files of set; all leaves its rows
// without a limit.
func planOnly(p *gufi.Planner, body []byte, set *gufi.LabelSet, all bool) (*gufi.Planner, gufi.Plan, error) {
	q := *p
	q.Only, q.Export = set, all
	plan, err := q.PlanFor(body)
	return &q, plan, err
}

// labeledQueryHere walks an index here, from the folders of its labeled
// files.
func (e *Engine) labeledQueryHere(ctx context.Context, p *gufi.Planner, body []byte, roots []gufi.LabeledRoot) ([][]string, error) {
	set := &gufi.LabelSet{Roots: roots}
	from := labelStarts(set)
	if len(from) == 0 {
		return nil, nil
	}
	set, done, err := e.labelsInFile(set)
	if err != nil {
		return nil, err
	}
	defer done()
	q, plan, err := planOnly(p, body, set, false)
	if err != nil {
		return nil, err
	}
	out, _, err := e.runHere(ctx, plan.Args(), from...)
	return planRows(q, plan, out), err
}

// labeledQueryThere walks an index on another computer, in as many walks
// as its list of labeled files takes (labelParts), and puts their rows
// together: a total may be of files in several of them.
func (e *Engine) labeledQueryThere(ctx context.Context, l libraries.Library, p *gufi.Planner, body []byte, roots []gufi.LabeledRoot, sub string) ([][]string, error) {
	parts := [][]gufi.LabeledRoot{roots}
	if !e.personRoot(l.IndexRoot) {
		_, plan, err := planOnly(p, body, &gufi.LabelSet{}, false)
		if err != nil {
			return nil, err
		}
		rest := len(roots[0].Root) + len(sub)
		for _, a := range plan.Args() {
			rest += len(remote.ShellWord(a)) + 1
		}
		parts = labelParts(roots, max(labelPartMin, remoteLine*3/4-rest))
	}
	order := mergeOrder(body)
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	got := make([][][]string, len(parts))
	slots := make(chan struct{}, remoteWalksAtOnce)
	var wg sync.WaitGroup
	var once sync.Once
	var failed error
	for i, part := range parts {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			err := ctx.Err()
			if err == nil {
				var q *gufi.Planner
				var plan gufi.Plan
				if q, plan, err = planOnly(p, body, &gufi.LabelSet{Roots: part}, len(parts) > 1 && addsUp(order)); err == nil {
					var out string
					out, _, err = e.run(ctx, l, plan.Args(), sub)
					got[i] = planRows(q, plan, out)
				}
			}
			if err != nil {
				// The first to fail says why; the others stop for it.
				once.Do(func() { failed = err })
				stop()
			}
		})
	}
	wg.Wait()
	if failed != nil {
		return nil, failed
	}
	if len(parts) == 1 {
		return got[0], nil
	}
	if addsUp(order) {
		o := *order
		o.groupBy, o.sum = 0, []int{1, 2}
		order = &o
	}
	var all []tagged
	for _, row := range slices.Concat(got...) {
		all = append(all, tagged{l.ID, row})
	}
	var rows [][]string
	for _, t := range mergeRows(all, order) {
		rows = append(rows, t.row)
	}
	return rows, nil
}

// addsUp is whether a canned query's rows are totals, of a file type or a
// folder, rather than files.
func addsUp(o *mergeOrd) bool { return o != nil && o.numeric && o.col == 2 }

// planRows is the rows plan printed, all of them, its paths in the library.
func planRows(p *gufi.Planner, plan gufi.Plan, out string) [][]string {
	var rows [][]string
	for line := range strings.SplitSeq(out, "\n") {
		r := strings.Split(line, gufi.Delim)
		if line == "" || len(r) < len(plan.Columns) {
			continue
		}
		for i := range r {
			r[i] = p.StripIndexPrefix(r[i])
		}
		rows = append(rows, r)
	}
	return rows
}
