package search

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// keptMax bounds the answers kept; past it they start over.
const keptMax = 64

// unlistableFor is how long a subtree folderStamps could not list is not
// listed again for keeping answers.
const unlistableFor = 10 * time.Minute

// keptAnswer is a canned plan's answer on a library, kept under the stamp
// of a listing of its subtree made before the walk that answered it.
type keptAnswer struct {
	stamp string
	since *float64
	full  bool
	res   QueryResult
}

// keptState is the answers kept and each subtree's last listing. A listing
// finished before a walk starts is a stamp that walk's answer may be kept
// under, however old: a change after it only makes the next check miss.
type keptState struct {
	mu         sync.Mutex
	answers    map[string]keptAnswer
	listed     map[string]string
	listing    map[string]bool
	unlistable map[string]time.Time
	bg         sync.WaitGroup
}

type keepAnswers struct{}

// WithKeptAnswers lets a query answer a canned plan from an answer kept
// while the index is unchanged. The chat leaves it off: it shows the
// commands each of its queries ran.
func WithKeptAnswers(ctx context.Context) context.Context {
	return context.WithValue(ctx, keepAnswers{}, true)
}

func keptKey(l libraries.Library, plan gufi.Plan) string {
	return l.IndexRoot + "\x00" + plan.Kept.Key
}

// keptScope is the subtree plan's answer would be kept for, as root and sub
// for kb.SubtreeStamp and a key, or false when it is not kept (not asked
// for, a remote library, a plan that is not canned).
func keptScope(ctx context.Context, l libraries.Library, plan gufi.Plan) (root, sub string, ok bool) {
	if plan.Kept == nil || l.Remote() || ctx.Value(keepAnswers{}) == nil {
		return "", "", false
	}
	sub, err := gufi.CleanSubtree(plan.Subtree)
	return l.IndexRoot, sub, err == nil
}

// keptAnswer is plan's answer kept from an earlier walk while no folder of
// its subtree changed, checked against a listing made now. stamp is what
// this walk's answer may be kept under: that listing, else the subtree's
// last one; "" for none.
func (e *Engine) keptAnswer(ctx context.Context, l libraries.Library, plan gufi.Plan) (res QueryResult, stamp string, ok bool) {
	root, sub, ok := keptScope(ctx, l, plan)
	if !ok {
		return QueryResult{}, "", false
	}
	st := &e.keptState
	lk := root + "\x00" + sub
	st.mu.Lock()
	k, hit := st.answers[keptKey(l, plan)]
	last := st.listed[lk]
	st.mu.Unlock()
	if !hit {
		// Nothing to check: the walk is not held up by a listing.
		return QueryResult{}, last, false
	}
	stamp, ok = kb.SubtreeStamp(root, sub)
	e.listed(lk, stamp, ok)
	if !ok || k.stamp != stamp {
		return QueryResult{}, stamp, false
	}
	res = k.res
	res.Rows = slices.Clone(k.res.Rows)
	if s := plan.Kept.Since; s != nil {
		if k.since == nil || *s < *k.since {
			return QueryResult{}, stamp, false
		}
		rows, ok := modifiedAfter(res.Rows, *s)
		if !ok || (k.full && len(rows) < len(res.Rows)) {
			return QueryResult{}, stamp, false
		}
		res.Rows = rows
	}
	return res, stamp, true
}

func (e *Engine) listed(lk, stamp string, ok bool) {
	st := &e.keptState
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.listed == nil || len(st.listed) >= keptMax {
		st.listed, st.unlistable = map[string]string{}, map[string]time.Time{}
	}
	if ok {
		st.listed[lk] = stamp
		delete(st.unlistable, lk)
	} else {
		delete(st.listed, lk)
		st.unlistable[lk] = time.Now()
	}
}

// keep keeps a walk's answer under stamp; with no stamp, the subtree is
// listed after the answer, for the next walk's.
func (e *Engine) keep(ctx context.Context, l libraries.Library, plan gufi.Plan, stamp string, res QueryResult) {
	root, sub, ok := keptScope(ctx, l, plan)
	if !ok {
		return
	}
	st := &e.keptState
	st.mu.Lock()
	defer st.mu.Unlock()
	if stamp == "" {
		lk := root + "\x00" + sub
		if st.listing[lk] || time.Since(st.unlistable[lk]) < unlistableFor {
			return
		}
		if st.listing == nil {
			st.listing = map[string]bool{}
		}
		st.listing[lk] = true
		st.bg.Go(func() {
			s, ok := kb.SubtreeStamp(root, sub)
			e.listed(lk, s, ok)
			st.mu.Lock()
			delete(st.listing, lk)
			st.mu.Unlock()
		})
		return
	}
	k := keptAnswer{stamp: stamp, since: plan.Kept.Since, full: len(res.Rows) >= plan.Kept.Limit, res: res}
	k.res.Rows = slices.Clone(res.Rows)
	if st.answers == nil || len(st.answers) >= keptMax {
		st.answers = map[string]keptAnswer{}
	}
	st.answers[keptKey(l, plan)] = k
}

// modifiedAfter is the rows of a recent answer whose time (the last
// column, SQLite's datetime of an integer mtime) is after since. An empty
// time is an mtime past datetime's year 9999 (recent's WHERE leaves out a
// NULL one), so after any cutoff; ok is false for a time in no known form.
func modifiedAfter(rows [][]string, since float64) ([][]string, bool) {
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		if len(r) == 0 {
			return nil, false
		}
		v := r[len(r)-1]
		if v != "" {
			t, err := time.Parse(time.DateTime, v)
			if err != nil {
				return nil, false
			}
			if float64(t.Unix()) <= since {
				continue
			}
		}
		out = append(out, r)
	}
	return out, true
}
