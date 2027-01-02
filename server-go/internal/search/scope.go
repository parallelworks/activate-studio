package search

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/nested"
)

// ScopedHit is a hit with its library (libraryScope.ts ScopedHit).
type ScopedHit struct {
	gufi.SearchHit
	Library HitLibrary `json:"library"`
	// Tags are set by Annotate (nil before: searchScope gives none).
	Tags *[]string `json:"tags,omitempty"`
}

// HitLibrary names a hit's library.
type HitLibrary struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// key is what the Studio keeps the library's labels under
	// (kb.StateKey); "" for the id.
	key string
	// root is the index the hit was read from: for the shared library
	// read as the person, their reading of it, whose labels are theirs
	// (PersonLabels) and never the Studio's.
	root string
}

// StateKey is the hit's library's kb.StateKey.
func (h HitLibrary) StateKey() string {
	if h.key != "" {
		return h.key
	}
	return h.ID
}

// ScopeOpts is searchScope's options.
type ScopeOpts struct {
	Semantic   bool
	NameLimit  int // 0: the default
	DeadlineMs int // 0: the search time limit (TimeLimitMs); below 0, none
	Slow       *[]string
	Omitted    *libraries.Omissions
	Refine     *gufi.RefineSpec
	// JoinLater leaves a file two nested libraries found as each one's
	// hit, as many more as they take, for the caller to join with
	// JoinNested after it filters by labels: labels are each library's
	// own, so a file labelled in the outer library alone keeps its hit.
	JoinLater bool
	// Passages: above 1, each hit carries up to that many of its file's
	// passages (SearchHit.Passages), from the same walk; a search asking
	// for them is a walk of each library, not the gufi_vt statement. 0 or
	// 1: as before.
	Passages int
	// Shown is how many hits the caller shows, where it asks for more to
	// filter some out (search_kb asks for 5 more); 0 is the limit. The
	// files that bring passages are counted from it.
	Shown int
	// NoWords, when set, is given the libraries whose words were searched,
	// in full, and found no file (noWords): a caller that lists their
	// files by meaning says those are the nearest, not matches.
	NoWords *[]string
	// Labels limits the search to the files that carry one of these
	// labels, their own or a folder's, in every library: each is searched
	// among them alone, and one whose labels cannot be read in the
	// search's time is left out, in Omitted. Empty is no limit.
	Labels []string
	// heard is what the libraries of this search answered (noteLast).
	heard *heard
}

// noWords adds to o.NoWords each library of libs that has a words index
// and found no file by its words (found), where the search had words to
// look for and the library was searched whole: one left out, stopped, or
// searched in part is not said to hold none.
func (e *Engine) noWords(libs []libraries.Library, q string, refine *gufi.RefineSpec, o ScopeOpts, found func(id string) bool) {
	if o.NoWords == nil {
		return
	}
	if refine != nil && refine.Text == "" || refine == nil && gufi.FtsExprFor(gufi.ParseSearchQuery(q)) == "" {
		return
	}
	left := map[string]bool{}
	for _, w := range o.Omitted.Items() {
		left[w.ID] = true
	}
	for _, l := range libs {
		if e.Reg.WordsSearched(l) && !left[l.ID] && !found(l.ID) {
			*o.NoWords = append(*o.NoWords, l.ID)
		}
	}
}

// unansweredWhy is why l, a library on another computer stopped at the
// search time limit, is left out where that computer did not answer at
// all since since (remote.Pool.Unanswered): "" where it answered, is on
// this computer, or it cannot be told.
func (e *Engine) unansweredWhy(l libraries.Library, since time.Time) string {
	if !l.Remote() || e.Pool == nil {
		return ""
	}
	t, err := e.Target(l.IndexRoot)
	if err != nil || t == nil || !e.Pool.Unanswered(t.Site, since) {
		return ""
	}
	return libraries.UnansweredReason(l, time.Since(since))
}

// TimeLimitMs is how long each library's search runs before it is
// stopped and left out, 0 for no limit: o.DeadlineMs when set, else
// Settings, Indexing, Sync and search, "Search time limit", else
// STUDIO_SEARCH_DEADLINE_MS or 20 s.
func (e *Engine) TimeLimitMs(o ScopeOpts) int {
	switch {
	case o.DeadlineMs < 0:
		return 0
	case o.DeadlineMs > 0:
		return o.DeadlineMs
	case e.TimeLimitSec != nil:
		s := e.TimeLimitSec()
		if s <= 0 || math.IsNaN(s) {
			return 0
		}
		return int(math.Round(min(s, 86400) * 1000))
	}
	return DeadlineMs()
}

// DeadlineMs is SEARCH_DEADLINE_MS.
func DeadlineMs() int {
	if n, err := strconv.ParseFloat(os.Getenv("STUDIO_SEARCH_DEADLINE_MS"), 64); err == nil && n != 0 && !math.IsNaN(n) {
		return int(n)
	}
	return 20_000
}

// StackLocal is STACK_LOCAL.
func StackLocal() bool { return os.Getenv("STUDIO_STACK_LOCAL") == "1" }

// ExternalPattern is EXTERNAL_DB_PATTERN || null (gufi.ExternalPattern).
func ExternalPattern() *string { return gufi.ExternalPattern() }

var (
	reNear   = regexp.MustCompile(`\bNEAR\s*\(`)
	reDist   = regexp.MustCompile(`,\s*\d+\s*\)`)
	reOps    = regexp.MustCompile(`\b(AND|OR|NOT)\b`)
	reCol    = regexp.MustCompile(`[\p{L}_][\p{L}\p{N}_]*\s*:`)
	rePunct  = regexp.MustCompile(`["()*^+{}]`)
	reSpaces = regexp.MustCompile(`\s+`)
)

// MeaningPhrase is refine.ts meaningPhrase.
func MeaningPhrase(text string) string {
	s := reNear.ReplaceAllString(text, "(")
	s = reDist.ReplaceAllString(s, ")")
	s = reOps.ReplaceAllString(s, " ")
	// JS \b before a letter: only at a word start.
	s = colStart(s)
	s = rePunct.ReplaceAllString(s, " ")
	return strings.TrimSpace(reSpaces.ReplaceAllString(s, " "))
}

// colStart takes out column filters (`name:`), each at a word boundary.
func colStart(s string) string {
	locs := reCol.FindAllStringIndex(s, -1)
	if locs == nil {
		return s
	}
	var b strings.Builder
	last := 0
	for _, l := range locs {
		if l[0] > 0 && isWordByte(s[l[0]-1]) {
			continue
		}
		b.WriteString(s[last:l[0]])
		b.WriteString(" ")
		last = l[1]
	}
	b.WriteString(s[last:])
	return b.String()
}

func isWordByte(c byte) bool {
	return c == '_' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// RefineOf is refine.ts refineOf.
func RefineOf(name, text, match string) *gufi.RefineSpec {
	n := jsSlice(gufi.JSTrim(name), 500)
	t := jsSlice(gufi.JSTrim(text), 500)
	if n == "" && t == "" {
		return nil
	}
	m := "any"
	if strings.ToLower(match) == "all" {
		m = "all"
	}
	return &gufi.RefineSpec{Name: n, Text: t, Match: m}
}

// NamePathMatches is refine.ts namePathMatches.
func NamePathMatches(name, rel string) bool {
	groups := gufi.ParseNameFilter(name)
	if len(groups) == 0 {
		return true
	}
	parts := strings.Split(rel, "/")
	file := parts[len(parts)-1]
	folders := strings.ToLower(strings.Join(parts[:len(parts)-1], "/"))
	like := func(s, t string) bool { return strings.Contains(strings.ToLower(s), strings.ToLower(t)) }
	glob := func(s, g string) bool {
		re := "(?is)^" + strings.NewReplacer(`\*`, ".*", `\?`, ".").Replace(regexp.QuoteMeta(g)) + "$"
		ok, _ := regexp.MatchString(re, s)
		return ok
	}
	one := func(kind, text string) bool {
		if kind == "glob" {
			target := file
			if strings.Contains(text, "/") {
				target = rel
			}
			return glob(target, text)
		}
		return like(file, text) || like(folders, text)
	}
	for _, g := range groups {
		all := true
		for _, t := range g {
			m := one(t.Kind, t.Text)
			if t.Neg {
				m = !m
			}
			if !m {
				all = false
				break
			}
		}
		if all {
			return true
		}
	}
	return false
}

// withoutGaps is withoutGaps.
func (e *Engine) withoutGaps(libs []libraries.Library, o ScopeOpts) []libraries.Library {
	gone := map[string]bool{}
	for _, l := range libs {
		gap := e.Reg.Gap(l, o.Refine == nil || o.Refine.Text != "", o.Semantic)
		if gap == nil {
			continue
		}
		o.Omitted.Add(*gap)
		if !gap.Partial {
			gone[l.ID] = true
		}
	}
	if len(gone) == 0 {
		return libs
	}
	var out []libraries.Library
	for _, l := range libs {
		if !gone[l.ID] {
			out = append(out, l)
		}
	}
	return out
}

const sep = "\x01"

func deadlineText(ms int) string {
	if ms >= 1000 {
		return fmt.Sprintf("%d s", int(math.Round(float64(ms)/1000)))
	}
	return fmt.Sprintf("%d ms", ms)
}

// SearchScope is searchScope; with Settings, General, "Search across
// libraries" set to gufi_vt, the earlier form runs (searchScopeVt).
func (e *Engine) SearchScope(ctx context.Context, libs []libraries.Library, q string, limit int, o ScopeOpts) []ScopedHit {
	if o.Omitted == nil {
		o.Omitted = &libraries.Omissions{}
	}
	refine := o.Refine
	limited := len(o.Labels) > 0
	want := kb.WantedLabels(o.Labels)
	libs = e.withoutGaps(libs, o)
	o.heard = &heard{}
	started, asked, h := time.Now(), libs, o.heard
	defer func() { e.noteLast(asked, h, started) }()
	// The shared library read as the person, while it follows its folders'
	// permissions, is never in GUFI's common format (the writer refuses
	// it): its text and vectors are in its folders' own tables, and no
	// external database is read there, a leftover one included.
	person := false
	for i, l := range libs {
		if e.personRoot(l.IndexRoot) {
			person = true
			// The person's labels, which their hits take (Annotate), are
			// read beside the search, not after it; a walk made or under
			// way is not made again.
			go e.PersonLabels(ctx, l.IndexRoot)
			l.ExtText, l.ExtVectorsOnly, l.ExtCounting = false, false, false
			l.Caps.ExtText, l.Caps.ExtVectors, l.Caps.ExtLegacy = false, false, false
			libs[i] = l
		}
	}
	// The gufi_vt setting reads the Studio's own tables alone: a library
	// with text or vectors in GUFI's external databases is searched by the
	// walk, which reads them. It reads every library in one statement as
	// the Studio, so a person's reading goes through the walk too.
	extOnly := slices.ContainsFunc(libs, func(l libraries.Library) bool {
		return l.ExtText || l.Caps.ExtText || l.Caps.ExtVectors || l.ExtCounting
	})
	// Nor does it take the condition of a search limited to labels.
	if !limited && refine == nil && len(libs) > 1 && !extOnly && !person && o.Passages <= 1 && e.SearchEngine != nil && e.SearchEngine() == "gufi_vt" && e.GufiVtAvailable(ctx) {
		return e.searchScopeVt(ctx, libs, q, limit, o)
	}
	nameLimit := o.NameLimit
	if nameLimit == 0 {
		nameLimit = min(max(10, limit/5), 50)
	}
	vecLimit := min(limit, 10)
	caps := map[string]int{"name": nameLimit, "path": nameLimit, "fts": limit * 3, "vector": vecLimit}
	total := limit
	if refine != nil {
		caps["fts"] = limit
		total = nameLimit*2 + limit + vecLimit
	}
	keep := func(rel string) bool {
		return refine == nil || refine.Match != "all" || refine.Text == "" || refine.Name == "" || NamePathMatches(refine.Name, rel)
	}
	// phrase is what is embedded for the search by meaning: the words
	// searched, not those excluded, which would pull it towards them.
	phrase := gufi.WithoutExcluded(q)
	// excludes: the walk leaves out the files holding an excluded word
	// (gufi's exclude.go); the meaning a walk could not carry, read
	// apart, cannot.
	excludes := refine == nil && gufi.Excludes(q)
	if refine != nil {
		phrase = MeaningPhrase(refine.Text)
	}
	failed := func(l libraries.Library, err error, partial bool, what string) {
		o.leaveOut(libraries.Omission{ID: l.ID, Label: l.Label, Reason: what + e.failureReason(ctx, l, err), Partial: partial})
	}
	wantVec := func(l libraries.Library) bool { return o.Semantic && e.Reg.MeaningSearched(l) }
	// ownVec: the walk reads the Studio's own vectors (gvec) too, except
	// where a library's vectors are only in its external databases
	// (ext_vectors), whose folders have no gvec to read.
	ownVec := func(l libraries.Library) bool {
		return !l.ExtVectorsOnly && !(l.Caps.ExtVectors && !l.Primary && e.Reg.LacksOwnVectors(l))
	}
	// ownWords: likewise the Studio's own words table, except where a
	// library's text is only in its external databases (ext_bm25).
	ownWords := func(l libraries.Library) bool { return !l.ExtText }
	// guard: a tree with external databases that is not known to have its
	// text (or vectors) there alone may mix both formats from folder to
	// folder: the walk reads the Studio's tables only in the folders that
	// have them (WalkLimits.Guard). So may a tree on another system still
	// being counted (ExtCounting), whatever its top levels showed.
	guard := func(l libraries.Library) bool {
		return (l.Caps.ExtText && !l.ExtText) || (l.Caps.ExtVectors && !l.ExtVectorsOnly) || l.ExtCounting
	}
	external := ExternalPattern()
	var vectors []gufi.QueryVector
	if o.Semantic && phrase != "" {
		any := external != nil
		for _, l := range libs {
			any = any || wantVec(l)
		}
		if any {
			vectors = e.QueryVectors(ctx, phrase)
		}
	}
	// commonOnly: its external databases are in GUFI's common schema
	// alone, so the walk sends nothing for the Studio's earlier one; not
	// known of a tree still being counted.
	commonOnly := func(l libraries.Library) bool {
		return (l.ExtText || l.Caps.ExtText) && !l.Caps.ExtLegacy && !l.ExtCounting
	}
	// mult is the nesting's depth (nested.Nesting): each walk asks for that
	// many times the rows, so the hits are as many once a file found in
	// two libraries is given once.
	mult := 1
	limitsFor := func(words, vec, guarded, common bool, members []libraries.Library) gufi.WalkLimits {
		v := 0
		if len(vectors) > 0 {
			v = vecLimit * mult
		}
		ext := external
		if e.personRoot(members[0].IndexRoot) {
			ext = nil
		}
		lim := gufi.WalkLimits{Names: nameLimit * mult, Paths: nameLimit * mult, Words: limit * 3 * mult, WordsPerDir: limit,
			Vectors: v, VectorsPerDir: 10, StudioText: words, StudioVectors: vec, External: ext, Guard: guarded && (words || vec), CommonOnly: common, DirectEntries: libraries.ReadsEntries(members)}
		if o.Passages > 1 {
			// Twice the hits asked for bring passages: the hits fuse
			// again across walks, so a walk's own order is near the
			// answer's but not the same; a hit past them gives its snippet.
			shown := limit
			if o.Shown > 0 {
				shown = min(o.Shown, limit)
			}
			lim.Passages, lim.PassageFiles = o.Passages, passageFilesFor(shown*mult)
		}
		return lim
	}
	// The host each remote library reaches, so libraries of one host share a walk.
	hostKeys := map[string]*string{}
	{
		var mu sync.Mutex
		var wg sync.WaitGroup
		for _, l := range libs {
			if !l.Remote() {
				continue
			}
			wg.Add(1)
			go func(l libraries.Library) {
				defer wg.Done()
				k, err := e.RemoteHostKey(l.IndexRoot)
				mu.Lock()
				if err == nil {
					hostKeys[l.ID] = &k
				} else {
					hostKeys[l.ID] = nil
				}
				mu.Unlock()
			}(l)
		}
		wg.Wait()
	}
	nest := nested.Of(e.libFolders(libs, hostKeys))
	mult = nest.Depth()
	var order []string
	groups := map[string][]libraries.Library{}
	for _, l := range libs {
		words, vec := e.Reg.WordsSearched(l), wantVec(l) && len(vectors) > 0
		host := "local"
		shared := StackLocal()
		if l.Remote() {
			h := hostKeys[l.ID]
			shared = h != nil
			if h != nil {
				host = *h
			}
		}
		key := "one\x00" + l.ID
		// A person's reading is a walk of its own: never one with a
		// library read as the Studio, or as someone else.
		if shared && !e.personRoot(l.IndexRoot) {
			key = fmt.Sprintf("%s\x00%v\x00%v\x00%v\x00%v\x00%v\x00%v", host, words, vec, ownVec(l), ownWords(l), guard(l), commonOnly(l))
		}
		if limited {
			// Labels are each library's own: two that share an index are
			// not one walk.
			for slices.ContainsFunc(groups[key], func(x libraries.Library) bool { return x.IndexRoot == l.IndexRoot }) {
				key += "\x00again"
			}
		}
		if _, ok := groups[key]; !ok {
			order = append(order, key)
		}
		groups[key] = append(groups[key], l)
	}
	// Each library's search runs until the time limit, then is stopped
	// (its gufi_query ends, here or on its host) and left out. A search
	// stopped as a whole (ctx) stops them all.
	deadline := e.TimeLimitMs(o)
	ctx = withBudget(ctx, deadline)
	var slowMu sync.Mutex
	late := func(ls []libraries.Library, since time.Time) {
		for _, l := range ls {
			if limited && slices.ContainsFunc(o.Omitted.Items(), func(w libraries.Omission) bool { return w.ID == l.ID && !w.Partial }) {
				// Left out already, as its labels could not be read.
				continue
			}
			if why := e.unansweredWhy(l, since); why != "" {
				o.leaveOut(libraries.Omission{ID: l.ID, Label: l.Label, Reason: why})
				continue
			}
			if o.Slow != nil {
				slowMu.Lock()
				*o.Slow = append(*o.Slow, l.Label)
				slowMu.Unlock()
			}
			o.leaveOut(libraries.Omission{ID: l.ID, Label: l.Label, Reason: "did not answer within " + deadlineText(deadline), TimeLimit: true})
		}
	}
	results := make([][]gufi.WalkRow, len(order))
	var wg sync.WaitGroup
	for gi, key := range order {
		members := groups[key]
		wg.Add(1)
		go func(gi int, members []libraries.Library) {
			defer wg.Done()
			began := time.Now()
			words, vec := e.Reg.WordsSearched(members[0]), wantVec(members[0]) && len(vectors) > 0
			done := make(chan []gufi.WalkRow, 1)
			wctx, stop := context.WithCancel(ctx)
			defer stop()
			// Folders of a library on another computer that its account
			// there may not open: the walk answers without them.
			var denied *deniedSink
			if members[0].Remote() && !e.personRoot(members[0].IndexRoot) {
				wctx, denied = withDeniedSink(wctx)
			}
			// A root (or a folder of one) the walk found not there: its
			// library was not searched, or only in part.
			wctx, missing := withMissingSink(wctx)
			// A walk here too long for this computer to start runs
			// with names and words only, and says so.
			var meaning *meaningSink
			if !members[0].Remote() {
				wctx, meaning = withMeaningSink(wctx)
			}
			go func() {
				// Labels: the labeled paths of each library, and what asks
				// whether a file carries one.
				paths, covers := map[string][]string{}, map[string]labelCover{}
				members := members
				if limited {
					var read []libraries.Library
					for _, l := range members {
						ps, part, err := e.labelPaths(wctx, l, want)
						if err != nil {
							if wctx.Err() == nil {
								o.leaveOut(libraries.Omission{ID: l.ID, Label: l.Label, Reason: e.labelWhy(ctx, l, err)})
							}
							continue
						}
						if part != "" {
							o.Omitted.Add(libraries.Omission{ID: l.ID, Label: l.Label, Reason: part, Partial: true})
						}
						paths[l.IndexRoot], covers[l.ID] = ps, coverOf(ps)
						read = append(read, l)
					}
					if members = read; len(members) == 0 {
						done <- nil
						return
					}
				}
				var roots []string
				byRoot := map[string][]libraries.Library{}
				for _, l := range members {
					if _, ok := byRoot[l.IndexRoot]; !ok {
						roots = append(roots, l.IndexRoot)
					}
					byRoot[l.IndexRoot] = append(byRoot[l.IndexRoot], l)
				}
				var vs []gufi.QueryVector
				if vec {
					vs = vectors
				}
				lim := limitsFor(words && ownWords(members[0]), vec && ownVec(members[0]), guard(members[0]), commonOnly(members[0]), members)
				var raw []gufi.WalkRow
				var err error
				if limited {
					raw, err = e.labeledWalk(wctx, q, lim, roots, paths, vs, refine)
				} else {
					raw, err = e.WalkSearch(wctx, q, lim, roots, vs, refine)
				}
				var rows []gufi.WalkRow
				if err != nil {
					// Stopped: at the time limit it is left out as late.
					if wctx.Err() == nil {
						for _, l := range members {
							failed(l, err, false, "")
						}
					}
				} else {
					for _, r := range raw {
						for _, l := range byRoot[r.Root] {
							if limited && !covers[l.ID].has(r.Path) {
								continue
							}
							c := r
							c.Path = l.ID + sep + r.Path
							rows = append(rows, c)
						}
					}
					if denied.wasAsked() {
						for _, l := range members {
							o.heard.answered(l)
						}
					}
					if paths := denied.list(); len(paths) > 0 {
						for _, l := range members {
							root, err := e.RemoteIndexRoot(l.IndexRoot)
							if err != nil {
								continue
							}
							if why, partial := libraries.RemoteDeniedReason(l, root, paths); why != "" {
								o.leaveOut(libraries.Omission{ID: l.ID, Label: l.Label, Reason: why, Partial: partial})
							}
						}
					}
					if paths := missing.list(); len(paths) > 0 {
						for _, l := range members {
							root, _ := filepath.Abs(l.IndexRoot)
							if l.Remote() {
								var err error
								if root, err = e.RemoteIndexRoot(l.IndexRoot); err != nil {
									continue
								}
							}
							if why, partial := libraries.MissingReason(l, root, paths); why != "" {
								o.leaveOut(libraries.Omission{ID: l.ID, Label: l.Label, Reason: why, Partial: partial})
							}
						}
					}
				}
				if limited && err != nil {
					// Left out whole.
					done <- nil
					return
				}
				leftOut := meaning.reason()
				if leftOut != "" {
					for _, l := range members {
						o.Omitted.Add(libraries.Omission{ID: l.ID, Label: l.Label, Reason: leftOut, Partial: true})
					}
				}
				// Meaning for a library whose walk could not carry it.
				for _, l := range members {
					// gvec only: none to read where the vectors are in
					// external databases alone.
					if !wantVec(l) || l.Remote() || !ownVec(l) || leftOut != "" || excludes || limited && len(covers[l.ID]) == 0 {
						continue
					}
					if vec {
						has := false
						for _, r := range rows {
							if gufi.IsVectorKind(r.Kind) && strings.HasPrefix(r.Path, l.ID+sep) {
								has = true
								break
							}
						}
						if has {
							continue
						}
					}
					hits, err := e.searchVectorIn(wctx, phrase, vecLimit*mult, l.IndexRoot, covers[l.ID])
					if err != nil {
						if wctx.Err() == nil {
							failed(l, err, true, "not searched by meaning: ")
						}
						continue
					}
					for _, h := range hits {
						if keep(h.Path) && (!limited || covers[l.ID].has(h.Path)) {
							rows = append(rows, gufi.WalkRow{Kind: "vector", R: h.Score, Path: l.ID + sep + h.Path, Name: h.Name, Size: h.Size, Mtime: h.Mtime, Snippet: h.Snippet, Root: l.IndexRoot})
						}
					}
				}
				done <- rows
			}()
			if deadline == 0 {
				results[gi] = <-done
				return
			}
			t := time.NewTimer(time.Duration(deadline) * time.Millisecond)
			defer t.Stop()
			select {
			case r := <-done:
				results[gi] = r
			case <-t.C:
				late(members, began)
				stop()
			case <-ctx.Done():
			}
		}(gi, members)
	}
	wg.Wait()
	var rows []gufi.WalkRow
	for _, r := range results {
		rows = append(rows, r...)
	}
	found := func(kind, id string) bool {
		for _, r := range rows {
			if (r.Kind == kind || (kind == "vector" && gufi.IsVectorKind(r.Kind))) && strings.HasPrefix(r.Path, id+sep) {
				return true
			}
		}
		return false
	}
	list := o.Omitted.Items()
	for i := len(list) - 1; i >= 0; i-- {
		w := list[i]
		if !w.Partial {
			continue
		}
		var left []string
		for _, r := range strings.Split(w.Reason, "; ") {
			if (strings.HasPrefix(r, "words not searched") && found("fts", w.ID)) || (strings.HasPrefix(r, "not searched by meaning") && found("vector", w.ID)) {
				continue
			}
			left = append(left, r)
		}
		if len(left) == 0 {
			list = append(list[:i], list[i+1:]...)
		} else {
			list[i].Reason = strings.Join(left, "; ")
		}
	}
	o.Omitted.Set(list)
	byID := map[string]libraries.Library{}
	for _, l := range libs {
		byID[l.ID] = l
	}
	// A file two libraries found is the closer one's hit (nested.Nesting).
	if nest != nil && o.JoinLater {
		total *= mult
		for k := range caps {
			caps[k] *= mult
		}
	} else if nest != nil {
		tags := make([]string, len(rows))
		for i, r := range rows {
			tags[i] = r.Path
		}
		moved := nest.Moves(tags, sep)
		for i := range rows {
			if to, ok := moved[rows[i].Path]; ok {
				rows[i].Path = to
				rows[i].Root = byID[to[:strings.Index(to, sep)]].IndexRoot
			}
		}
	}
	e.noWords(libs, q, refine, o, func(id string) bool { return found("fts", id) })
	out := []ScopedHit{}
	terms := gufi.QuoteTerms(q)
	for _, h := range gufi.FuseRows(rows, caps, total) {
		i := strings.Index(h.Path, sep)
		l := byID[h.Path[:i]]
		h.Path = h.Path[i+1:]
		if o.Passages > 1 {
			// Quotes of the file's text; where the walk sent none of it,
			// its snippet as one.
			h.QuotePassages(terms, o.Passages)
			if len(h.Passages) == 0 && h.Snippet != "" {
				h.Passages = []string{gufi.QuoteOfSnippet(h.Snippet)}
			}
			h.Passages = h.Passages[:min(len(h.Passages), o.Passages)]
		}
		out = append(out, ScopedHit{SearchHit: h, Library: HitLibrary{ID: l.ID, Label: l.Label, key: kb.StateKey(l.ID, l.IndexRoot), root: l.IndexRoot}})
	}
	return out
}

// passageFilesFor is how many files of a walk bring passages, of the hits it
// is asked for: twice as many, as the hits fuse again across walks.
var passageFilesFor = func(hits int) int { return 2 * hits }

// labelWait is how long a search without a label to narrow it to waits,
// past its hits, for the person's labels.
var labelWait = 2 * time.Second

// personLabelsWithin is PersonLabels until until (none: as long as the
// walk takes): the map, or nil with why it is not there (said as a failed
// search of the library is) and whether until came first.
func (e *Engine) personLabelsWithin(ctx context.Context, root, label string, until time.Time) (*kb.LabelMap, string, bool) {
	wctx := ctx
	if !until.IsZero() {
		var cancel context.CancelFunc
		wctx, cancel = context.WithDeadline(ctx, until)
		defer cancel()
	}
	m, err := e.PersonLabels(wctx, root)
	if err == nil {
		return m, "", false
	}
	if ctx.Err() == nil && wctx.Err() != nil {
		return nil, "did not answer within " + deadlineText(e.TimeLimitMs(ScopeOpts{})), true
	}
	return nil, e.failureReason(ctx, libraries.Library{ID: libraries.PrimaryID, Label: label, IndexRoot: root}, err), false
}

// Annotate is the /api/search route's labels: the main library's from
// its files and index (kb annotateHits), the others' from the Studio's
// stores (annotateLibraryHits); with filter, only hits carrying one, in
// the order searchScope gave them. Hits of the shared library read as the
// person carry the labels of their own reading of its index alone
// (PersonLabels): a path it does not label has none, whoever named it, and
// where it cannot be read they carry none.
func (e *Engine) Annotate(ctx context.Context, hits []ScopedHit, filter []string) []ScopedHit {
	return e.AnnotateOmitting(ctx, hits, filter, nil, time.Now())
}

// AnnotateOmitting is Annotate for a search, begun at started, that says
// what it left out (om). It keeps the search's time limit while the
// person's labels are read. With filter, it waits for what is left of the
// limit; where the labels are not there by then, or cannot be read, the
// shared library is left out with the reason, as for a search of it that
// fails, and the others answer. Without filter, it waits at most labelWait
// and never past the limit; their hits then carry none, and a walk still
// under way (its labels are still being read) or one that failed, with
// why, is said as a note. The walk goes on, so the next search has them.
func (e *Engine) AnnotateOmitting(ctx context.Context, hits []ScopedHit, filter []string, om *libraries.Omissions, started time.Time) []ScopedHit {
	if e.Tags == nil {
		if len(filter) > 0 && om != nil {
			for _, h := range hits {
				om.Add(libraries.Omission{ID: h.Library.ID, Label: h.Library.Label, Reason: errNoLabels.Error()})
			}
		}
		out := []ScopedHit{}
		for _, h := range hits {
			h.Tags = &[]string{}
			if len(filter) == 0 {
				out = append(out, h)
			}
		}
		return out
	}
	var prim, other []ScopedHit
	mine := map[string][]ScopedHit{}
	for _, h := range hits {
		if h.Library.ID == libraries.PrimaryID && e.personRoot(h.Library.root) {
			mine[h.Library.root] = append(mine[h.Library.root], h)
		} else if h.Library.ID == libraries.PrimaryID {
			prim = append(prim, h)
		} else {
			other = append(other, h)
		}
	}
	with := func(h ScopedHit, t []string) ScopedHit {
		if t == nil {
			t = []string{}
		}
		h.Tags = &t
		return h
	}
	pathOf := func(h ScopedHit) string { return h.Path }
	if len(filter) > 0 && om != nil {
		prim, other = e.labelsStillRead(ctx, prim, other, om)
	}
	prim = kb.AnnotateHits(ctx, e.Tags, prim, pathOf, with, filter)
	var until time.Time
	if limit := e.TimeLimitMs(ScopeOpts{}); limit > 0 {
		until = started.Add(time.Duration(limit) * time.Millisecond)
	}
	if len(filter) == 0 {
		if soon := time.Now().Add(labelWait); until.IsZero() || soon.Before(until) {
			until = soon
		}
	}
	for root, hs := range mine {
		m, why, late := e.personLabelsWithin(ctx, root, hs[0].Library.Label, until)
		if m == nil {
			switch {
			case om == nil:
			case len(filter) > 0:
				om.Add(libraries.Omission{ID: hs[0].Library.ID, Label: hs[0].Library.Label, Reason: why, TimeLimit: late})
			case late:
				om.Add(libraries.Omission{ID: hs[0].Library.ID, Label: hs[0].Library.Label, Reason: "its labels are still being read", Partial: true})
			default:
				// Its hits are shown without labels, and the note says why.
				om.Add(libraries.Omission{ID: hs[0].Library.ID, Label: hs[0].Library.Label, Reason: why, Partial: true})
			}
			m = kb.NewLabelMap(nil, nil)
		}
		prim = append(prim, kb.AnnotateHitsFrom(m, hs, pathOf, with, filter)...)
	}
	other = kb.AnnotateLibraryHits(e.Tags, other, func(h ScopedHit) string { return h.Library.StateKey() }, pathOf,
		func(h ScopedHit) []string {
			if h.Tags == nil {
				return nil
			}
			return *h.Tags
		}, with, filter)
	keepP := map[string]ScopedHit{}
	for _, h := range prim {
		keepP[h.Path] = h
	}
	keepO := map[string]ScopedHit{}
	for _, h := range other {
		keepO[h.Library.ID+"\x00"+h.Path] = h
	}
	out := []ScopedHit{}
	for _, h := range hits {
		if h.Library.ID == libraries.PrimaryID {
			if k, ok := keepP[h.Path]; ok {
				k.Library = h.Library
				out = append(out, k)
			}
		} else if k, ok := keepO[h.Library.ID+"\x00"+h.Path]; ok {
			out = append(out, k)
		}
	}
	return out
}

// labelsStillRead is prim and other, a limited search's hits of the main
// library and of the others, without those of a library whose labels can no
// longer be read, which is left out and named: read as having none, its
// hits would go without a word.
func (e *Engine) labelsStillRead(ctx context.Context, prim, other []ScopedHit, om *libraries.Omissions) ([]ScopedHit, []ScopedHit) {
	gone := func(h ScopedHit, err error) {
		om.Add(libraries.Omission{ID: h.Library.ID, Label: h.Library.Label, Reason: err.Error()})
	}
	if len(prim) > 0 {
		paths := make([]string, len(prim))
		for i, h := range prim {
			paths[i] = h.Path
		}
		if _, err := e.Tags.LabelsRead(ctx, paths); err != nil {
			gone(prim[0], err)
			prim = nil
		}
	}
	errs := map[string]error{}
	var kept []ScopedHit
	for _, h := range other {
		k := h.Library.StateKey()
		err, asked := errs[k]
		if !asked {
			if err = e.Tags.Library.Unread(k); err != nil {
				gone(h, err)
			}
			errs[k] = err
		}
		if err == nil {
			kept = append(kept, h)
		}
	}
	return prim, kept
}
