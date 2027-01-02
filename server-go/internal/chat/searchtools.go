package chat

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/http"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/jsval"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
	"github.com/parallelworks/activate-studio/server-go/internal/refine"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// The corpus tools of tools.ts that run on the libraries track's packages:
// search_kb (with its grep fallback where there is no GUFI here and no
// library on another system), list_kb_dir, list_libraries and
// query_corpus. read_kb_file and read_original are in readtools.go.

func init() {
	goExecutors["search_kb"] = (*Module).toolSearchKB
	goExecutors["list_kb_dir"] = (*Module).toolListKBDir
	goExecutors["list_libraries"] = (*Module).toolListLibraries
	goExecutors["query_corpus"] = (*Module).toolQueryCorpus
}

// citedFiles is tools.ts's citedFiles: at most 60, the main library null.
func citedFiles(rows []conversations.File) []conversations.File {
	if len(rows) > 60 {
		rows = rows[:60]
	}
	out := make([]conversations.File, len(rows))
	for i, r := range rows {
		out[i] = conversations.File{Path: r.Path}
		if r.Library != nil && *r.Library != "" && *r.Library != "kb" {
			out[i].Library = r.Library
		}
	}
	return out
}

func fileIn(path, library string) conversations.File {
	return conversations.File{Path: path, Library: &library}
}

// scopeParam is the libraries a call names (ids or names, separated by
// commas, or "all"), else the conversation's libraries.
func scopeParam(v any, ctx ToolCtx) []string {
	if s := libraryArg(v); len(s) > 0 && jsTrim(strings.Join(s, "")) != "" {
		if all, ids := libraries.ScopeIDs(s); all {
			return []string{libraries.All}
		} else if len(ids) > 0 {
			return ids
		}
	}
	return ctx.Library
}

// queryLibrary is a query body's library: one id as it is, several as a
// list, nil for none.
func queryLibrary(scope []string) any {
	switch len(scope) {
	case 0:
		return nil
	case 1:
		return scope[0]
	}
	return scope
}

// hitsSummary is a search's row: its hits, and how many libraries were
// searched, with how many of them had hits ("10 hits in 3 of 10 libraries
// searched"). The libraries are the ones searched, not ones with hits.
func hitsSummary(hits, with, searched int) string {
	n := strconv.Itoa(hits) + map[bool]string{true: " hit", false: " hits"}[hits == 1]
	libs := strconv.Itoa(searched) + map[bool]string{true: " library", false: " libraries"}[searched == 1] + " searched"
	if hits == 0 || searched <= 1 || with == 0 || with == searched {
		return n + ", " + libs
	}
	return n + " in " + strconv.Itoa(with) + " of " + libs
}

// namedLibrary is the library a read or a listing names, else the
// conversation's one (defaultLibrary); "all" is for search and query only.
func (m *Module) namedLibrary(v any, ctx ToolCtx) (libraries.Library, error) {
	want := jsTrim(jsString(v))
	if want == "" {
		d, err := defaultLibrary(ctx)
		if err != nil {
			return libraries.Library{}, err
		}
		want = d
	}
	if strings.ToLower(want) == "all" {
		return libraries.Library{}, &toolError{errOneLibrary}
	}
	l, err := m.Corpus.Reg.Find(ctx.gate(), want, m.primaryLabel(), viewerOfCtx(ctx))
	if err != nil {
		// A library named as the person sees it, as a message's @[name:path]
		// names it: one name, one library.
		if id, _, ok := namedIn(want+":", m.libraryNames(ctx)); ok {
			l, err = m.Corpus.Reg.Get(ctx.gate(), id, m.primaryLabel(), viewerOfCtx(ctx))
		}
	}
	if err == nil && l.Primary && ctx.closed != nil {
		// Where the call may not reach the shared library (foldergate),
		// this is where it would.
		return libraries.Library{}, &toolError{ctx.closed.Reason}
	}
	return l, err
}

// sliceEnd is the length of Array.prototype.slice(0, end) over n items.
func sliceEnd(n, end int) int {
	if end < 0 {
		end += n
	}
	return max(0, min(n, end))
}

// jsNumberOr is Number(v) || d.
func jsNumberOr(v any, d float64) float64 {
	n := numberOf(v)
	if n == 0 || math.IsNaN(n) {
		return d
	}
	return n
}

func numberOf(v any) float64 {
	switch x := v.(type) {
	case nil:
		return 0
	case float64:
		return x
	case bool:
		if x {
			return 1
		}
		return 0
	case string:
		t := jsTrim(x)
		if t == "" {
			return 0
		}
		f, err := strconv.ParseFloat(t, 64)
		if err != nil {
			return math.NaN()
		}
		return f
	case []any:
		if len(x) == 0 {
			return 0
		}
		if len(x) == 1 {
			return numberOf(jsString(x[0]))
		}
	}
	return math.NaN()
}

// tagList is String(v).split(',').filter(Boolean), nil when v is falsy.
func tagList(v any) []string {
	if !jsTruthy(v) {
		return nil
	}
	out := []string{}
	for _, t := range strings.Split(jsString(v), ",") {
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

// traced runs fn with a GUFI command trace and puts the commands on its
// outcome, as executeTool does (traced('tool', ...)).
func traced(r *http.Request, fn func(ctx context.Context) (*Outcome, error)) (*Outcome, error) {
	ctx, commands := gufitrace.Start(r.Context(), "tool")
	out, err := fn(ctx)
	if err != nil {
		// executeToolImpl's catch: the error is the result, and the
		// commands that ran before it stay on it.
		out, err = &Outcome{Result: "Tool error: " + err.Error(), Summary: "error", Failed: true}, nil
	}
	if out != nil {
		if cs := commands(); len(cs) > 0 {
			out.Gufi, _ = jsonv.Marshal(cs)
		}
	}
	return out, err
}

// toolSearchKB is search_kb. In a chat limited to labels, hits say so once;
// with none the answer says it already (noMatches).
func (m *Module) toolSearchKB(r *http.Request, args map[string]any, ctx ToolCtx) (*Outcome, error) {
	o, err := m.searchKB(r, args, ctx)
	if err == nil && o != nil && o.Hits != nil && len(ctx.LabelScope) > 0 {
		o.Result += "\nAny others are left out: this chat's Scope is limited to files " + search.WithLabels(ctx.LabelScope) + "."
	}
	return o, err
}

func (m *Module) searchKB(r *http.Request, args map[string]any, ctx ToolCtx) (*Outcome, error) {
	if m.Corpus == nil {
		return nil, errNotHere
	}
	query := jsval.Slice(jsString(args["query"]), 200)
	limit := int(math.Min(jsNumberOr(args["limit"], 10), 25))
	// passages: several of each file's passages, for a table of quotes;
	// fewer files then, so the answer stays short enough to read whole.
	passages := int(math.Max(1, math.Min(jsNumberOr(args["passages"], 1), maxPassages)))
	cut := ""
	if passages > 1 && limit > maxPassageFiles {
		cut = fmt.Sprintf("\nAsked for %d files; with several passages each, at most %d files are given.", limit, maxPassageFiles)
		limit = maxPassageFiles
	}
	ref := search.RefineOf(jsString(args["name"]), jsString(args["text"]), jsString(args["match"]))
	if jsTrim(query) == "" && ref == nil {
		return &Outcome{Result: "Give query, or name or text.", Summary: "nothing to search for"}, nil
	}
	if ref != nil {
		if err := refine.ValidateText(ref.Text); err != nil {
			return &Outcome{Result: err.Error(), Summary: "text not readable"}, nil
		}
	}
	reg := m.Corpus.Reg
	scope := scopeParam(args["library"], ctx)
	both := false
	if len(scope) == 0 {
		// With a space of their own, a person's search covers it and the
		// main library, and each hit says which.
		if own, ok := ownSpaceLib(r); ok {
			scope, both = []string{libraries.PrimaryID, own.ID}, true
		}
	}
	libs, omittedList, err := reg.Scope(ctx.gate(), scope, viewerOfCtx(ctx), m.primaryLabel())
	if err != nil && both {
		libs, omittedList, err = reg.Scope(ctx.gate(), nil, viewerOfCtx(ctx), m.primaryLabel())
	}
	if err == nil && ctx.closed != nil {
		for _, l := range libs {
			if l.Primary {
				err = &toolError{ctx.closed.Reason}
			}
		}
	}
	if err != nil {
		return nil, err
	}
	labels := labelLimit(ctx.LabelScope, args["tags"])
	remoteLib, mainLib := false, false
	for _, l := range libs {
		if l.Site != "" {
			remoteLib = true
		}
		if l.ID == libraries.PrimaryID {
			mainLib = true
		}
	}
	if !m.gufiInstalled() && !remoteLib {
		// Without GUFI only the main library's files can be read, by grep;
		// the chat's libraries may leave it out.
		if !mainLib {
			return &Outcome{Result: "No matches. GUFI is not installed here, so only the main library can be searched, and this chat does not search it.", Summary: hitsSummary(0, 0, len(libs))}, nil
		}
		return traced(r, func(c context.Context) (*Outcome, error) {
			q := query
			if ref != nil {
				q = ref.Text
				if q == "" {
					q = ref.Name
				}
			}
			c, done := m.A.Gufi.Until(c)
			defer done()
			var carries func(string) bool
			var unread func() int
			if len(labels) > 0 {
				// The labels are read from the files and the Studio's
				// overlay; where they cannot be, nothing is searched.
				var err error
				if carries, unread, err = m.filesCarry(labels); err != nil {
					l := libs[slices.IndexFunc(libs, func(l libraries.Library) bool { return l.ID == libraries.PrimaryID })]
					om := []libraries.Omission{{ID: l.ID, Label: l.Label, Reason: err.Error()}}
					return &Outcome{Result: noMatches(labels, libs, om) + "\n" + libraries.OmissionsText(om), Summary: "0 hits (grep fallback)"}, nil
				}
			}
			rels := search.GrepFallback(c, q, m.A.Cfg.KBRoot, limit, carries)
			files := make([]conversations.File, len(rels))
			for i, p := range rels {
				files[i] = conversations.File{Path: p}
			}
			found := make([]conversations.Hit, len(rels))
			for i, p := range rels {
				found[i] = conversations.Hit{Path: p}
			}
			result := orStr(strings.Join(rels, "\n"), noMatches(labels, mainOf(libs), nil))
			if unread != nil && unread() > 0 {
				result += fmt.Sprintf("\nThe labels of %d files that match could not be read, so they are not listed.", unread())
			}
			return &Outcome{Result: result, Summary: strconv.Itoa(len(rels)) + " hits (grep fallback)", Files: citedFiles(files), Hits: rowHits(found)}, nil
		})
	}
	return traced(r, func(c context.Context) (*Outcome, error) {
		eng := m.Corpus.Search
		slow := []string{}
		om := &libraries.Omissions{}
		om.Set(omittedList)
		q := query
		semantic := true
		if ref != nil {
			q, semantic = "", ref.Text != ""
		}
		var noWords []string
		started := time.Now()
		scoped := eng.SearchScope(c, libs, q, limit+5, search.ScopeOpts{Semantic: semantic, NameLimit: 5, Slow: &slow, Omitted: om, Refine: ref, Passages: passages, Shown: limit, NoWords: &noWords, Labels: labels})
		if len(labels) > 0 {
			// A second look at each hit, as its labels are now.
			scoped = eng.AnnotateOmitting(c, scoped, labels, om, started)
		}
		late := ""
		if items := om.Items(); len(items) > 0 {
			late = "\n" + libraries.OmissionsText(items)
			// Stopped at the search time limit, which searching again does
			// not lift: the user sets it.
			if len(slow) > 0 {
				late += " A library that passes the search time limit is stopped. The user can raise the limit in Settings, Indexing, Sync and search; tell them so rather than searching it again."
			}
		}
		// more is what the answer says after its hits: where a library's
		// words found no file and its files listed came by meaning, then
		// the libraries left out, then an excluded number.
		more := func(hits []search.ScopedHit) string {
			s := ""
			w := search.WordsOf(q, ref)
			w.Labels = labels
			if n := search.MeaningNote(hits, noWords, libs, w); n != "" {
				s = "\n" + n
			}
			s += late
			if n := search.NumbersNote(q); n != "" {
				s += "\n" + n
			}
			return s
		}
		if len(libs) > 1 || libs[0].ID != libraries.PrimaryID {
			var own, other []search.ScopedHit
			for _, h := range scoped {
				if h.Library.ID != libraries.PrimaryID || len(libs) == 1 {
					other = append(other, h)
				}
			}
			if len(libs) > 1 {
				var kbHits []search.ScopedHit
				for _, h := range scoped {
					if h.Library.ID == libraries.PrimaryID {
						kbHits = append(kbHits, h)
					}
				}
				own = kbHits
				if len(labels) == 0 {
					own = eng.Annotate(c, kbHits, nil)
				}
				for i := range own {
					own[i].Library = search.HitLibrary{ID: libraries.PrimaryID}
				}
			}
			hits := append(own, other...)
			hits = hits[:sliceEnd(len(hits), limit)]
			if passages > 1 {
				return m.passagesOutcome(hits, libs, passages, semantic, noMatches(labels, libs, om.Items()), more(hits)+cut), nil
			}
			libOf := func(id string) libraries.Library {
				for _, l := range libs {
					if l.ID == id {
						return l
					}
				}
				return libraries.Library{ID: id}
			}
			var b strings.Builder
			files := []conversations.File{}
			found := []conversations.Hit{}
			for i, h := range hits {
				if i > 0 {
					b.WriteString("\n")
				}
				b.WriteString(libraryMark(libOf(h.Library.ID)) + " " + h.Path + "\n  " + orStr(h.Snippet, "(filename match)"))
				files = append(files, fileIn(h.Path, h.Library.ID))
				found = append(found, rowHit(h, h.Library.ID))
			}
			result := noMatches(labels, libs, om.Items())
			if len(hits) > 0 {
				result = b.String() + "\nRead a hit with read_kb_file and its library."
			}
			with := map[string]bool{}
			for _, h := range hits {
				with[h.Library.ID] = true
			}
			return &Outcome{Result: result + more(hits), Summary: hitsSummary(len(hits), len(with), len(libs)), Files: citedFiles(files), Hits: rowHits(found)}, nil
		}
		scoped = scoped[:sliceEnd(len(scoped), limit+5)]
		hits := scoped
		if len(labels) == 0 {
			hits = eng.Annotate(c, scoped, nil)
		}
		if passages > 1 {
			for i := range hits {
				hits[i].Library = search.HitLibrary{ID: libs[0].ID, Label: libs[0].Label}
			}
			hits = hits[:sliceEnd(len(hits), limit)]
			return m.passagesOutcome(hits, libs, passages, semantic, noMatches(labels, libs, om.Items()), more(hits)+cut), nil
		}
		var b strings.Builder
		files := []conversations.File{}
		found := []conversations.Hit{}
		for i, h := range hits {
			if i > 0 {
				b.WriteString("\n")
			}
			b.WriteString(h.Path)
			if h.Tags != nil && len(*h.Tags) > 0 {
				b.WriteString(" [labels: " + strings.Join(*h.Tags, ", ") + "]")
			}
			b.WriteString("\n  " + orStr(h.Snippet, "(filename match)"))
			files = append(files, fileIn(h.Path, libs[0].ID))
			found = append(found, rowHit(h, libs[0].ID))
		}
		result := noMatches(labels, libs, om.Items())
		if len(hits) > 0 {
			result = b.String()
		}
		return &Outcome{Result: result + more(hits), Summary: strconv.Itoa(len(hits)) + " hits", Files: citedFiles(files), Hits: rowHits(found)}, nil
	})
}

// labelLimit is the labels a search is held to: the conversation's, which
// hold whatever the model asks for, narrowed by the model's tags (tags)
// where one is among them, else the model's. Each is as a label is kept,
// where it can be one; a limit none of whose labels can be finds nothing.
func labelLimit(scope []string, tags any) []string {
	kept := func(v []string) []string {
		var out []string
		for _, t := range v {
			if n := kb.NormalizeTag(t); n != "" {
				t = n
			}
			if t != "" && !contains(out, t) {
				out = append(out, t)
			}
		}
		return out
	}
	limit, asked := kept(scope), kept(tagList(tags))
	if len(limit) == 0 {
		return asked
	}
	var within []string
	for _, t := range asked {
		if contains(limit, t) {
			within = append(within, t)
		}
	}
	if len(within) > 0 {
		return within
	}
	return limit
}

// filesCarry is kb's FilesCarry over the main library.
func (m *Module) filesCarry(labels []string) (func(string) bool, func() int, error) {
	t := m.Corpus.Search.Tags
	if t == nil {
		return nil, nil, errors.New("its labels could not be read")
	}
	return t.FilesCarry(kb.WantedLabels(labels))
}

// mainOf is the main library of libs, alone.
func mainOf(libs []libraries.Library) []libraries.Library {
	for _, l := range libs {
		if l.ID == libraries.PrimaryID {
			return []libraries.Library{l}
		}
	}
	return nil
}

// noMatches is what a search that found nothing answers; of one held to
// labels, that no file with them matches, and the libraries it looked in:
// those of libs that were not left out (omitted).
func noMatches(labels []string, libs []libraries.Library, omitted []libraries.Omission) string {
	if len(labels) == 0 {
		return "No matches."
	}
	var in []string
	for _, l := range libs {
		if !slices.ContainsFunc(omitted, func(o libraries.Omission) bool { return o.ID == l.ID && !o.Partial }) {
			in = append(in, orStr(l.Label, l.ID))
		}
	}
	with := search.WithLabels(labels)
	if len(in) == 0 {
		return "No library could be searched for files " + with + "."
	}
	return "No file " + with + " matches. Searched: " + strings.Join(in, ", ") + "."
}

// rowHit is a hit as the call's row shows it: its snippet on one line,
// cut to HitSnippetMax characters.
func rowHit(h search.ScopedHit, library string) conversations.Hit {
	if library == libraries.PrimaryID {
		library = ""
	}
	snippet := rowSnippet(h.Snippet, conversations.HitSnippetMax)
	kinds := h.Kinds
	if len(kinds) == 0 && h.Mode != "" {
		kinds = []string{h.Mode}
	}
	return conversations.Hit{Path: h.Path, Library: library, Kinds: kinds, Snippet: snippet}
}

// rowSnippet is a passage as the row keeps it: on one line, cut at limit
// characters.
func rowSnippet(s string, limit int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > limit {
		s = string(r[:limit]) + "…"
	}
	return s
}

// passagesHit is a file's row where several of its passages were asked
// for: the first is its snippet, the others follow it, each whole (up to
// HitPassageMax), so the opened row shows each passage as the model was
// given it, a file's one passage too. A file the walk sent none of keeps
// its snippet.
func passagesHit(h search.ScopedHit, ps []string) conversations.Hit {
	hit := rowHit(h, h.Library.ID)
	if len(h.Passages) == 0 || len(ps) == 0 {
		return hit
	}
	hit.Snippet = rowSnippet(ps[0], conversations.HitPassageMax)
	for _, p := range ps[1:] {
		hit.Passages = append(hit.Passages, rowSnippet(p, conversations.HitPassageMax))
	}
	return hit
}

func rowHits(found []conversations.Hit) *conversations.Hits {
	if len(found) == 0 {
		return nil
	}
	return &conversations.Hits{Entries: found}
}

// folderGone says whether rel names a folder that is not in the library at
// root, which kb.ListDir lists as an empty one. The library's own folder
// is not asked about: one not made yet has nothing in it.
func folderGone(rel, root string) bool {
	abs, err := kb.Resolve(rel, root)
	if err != nil || abs == filepath.Clean(root) {
		return false
	}
	_, err = reach.Stat(root, abs)
	return errors.Is(err, fs.ErrNotExist)
}

// folderEntries is what is in the folder rel of lib, hidden names left out.
func (m *Module) folderEntries(c context.Context, lib libraries.Library, rel string) ([]kb.Entry, error) {
	if lib.Site == "" {
		entries, err := kb.ListDir(rel, lib.SourceRoot, false)
		if err != nil {
			return nil, err
		}
		if len(entries) == 0 && folderGone(rel, lib.SourceRoot) {
			return nil, &toolError{strings.Trim(rel, "/") + " is not in " + lib.Label + "."}
		}
		return entries, nil
	}
	// Hidden names left out, as a listing here leaves them out (the tree
	// route's filter).
	all, err := m.Corpus.Search.RemoteTree(c, lib.IndexRoot, rel)
	if err != nil {
		if why, ok := reachSaid(lib, err.Error()); ok {
			return nil, &toolError{lib.Label + " was not listed: " + why + "."}
		}
		return nil, err
	}
	var entries []kb.Entry
	for _, e := range all {
		if !kb.HiddenName(e.Name) {
			entries = append(entries, e)
		}
	}
	return entries, nil
}

func (m *Module) toolListKBDir(r *http.Request, args map[string]any, ctx ToolCtx) (*Outcome, error) {
	if m.Corpus == nil {
		return nil, errNotHere
	}
	lib, err := m.namedLibrary(args["library"], ctx)
	if err != nil {
		return nil, err
	}
	if lib.Site == "" && lib.SourceRoot == "" {
		return nil, &toolError{lib.Label + " has no files on this host; it can be searched but not listed"}
	}
	entries, err := m.folderEntries(r.Context(), lib, jsString(args["path"]))
	if err != nil {
		return nil, err
	}
	// In a chat limited to labels, the files that carry one and the folders
	// that lead to them, and how many others there are.
	left := ""
	if len(ctx.LabelScope) > 0 {
		with := search.WithLabels(ctx.LabelScope)
		reach, err := m.Corpus.Search.LabelReach(r.Context(), lib, ctx.LabelScope)
		if err != nil {
			return nil, &toolError{lib.Label + " was not listed: this chat's Scope is limited to files " + with + ", and " + err.Error() + "."}
		}
		all := len(entries)
		entries = slices.DeleteFunc(slices.Clone(entries), func(e kb.Entry) bool {
			if e.Type == "dir" {
				return !reach.Leads(e.Path)
			}
			return !reach.Has(e.Path)
		})
		if n := all - len(entries); n > 0 {
			left = "\n" + strconv.Itoa(n) + map[bool]string{true: " other is", false: " others are"}[n == 1] + " left out: this chat's Scope is limited to files " + with + "."
		}
		if reach.Part != "" {
			left += "\n" + upperFirst(reach.Part) + "."
		}
	}
	var b strings.Builder
	files := []conversations.File{}
	listing := &conversations.Listing{Total: len(entries), Entries: []conversations.ListEntry{}}
	if lib.ID != "kb" {
		listing.Library = lib.ID
	}
	for i, e := range entries {
		if i > 0 {
			b.WriteString("\n")
		}
		row := conversations.ListEntry{Path: e.Path, Dir: e.Type == "dir"}
		if row.Dir {
			b.WriteString("d " + e.Path + "/")
		} else {
			b.WriteString("- " + e.Path + " (" + jsval.NumberString(float64(e.Size)) + "b)")
			files = append(files, fileIn(e.Path, lib.ID))
			size := e.Size
			row.Size = &size
		}
		if i < conversations.ListedMax {
			listing.Entries = append(listing.Entries, row)
		}
	}
	o := &Outcome{Result: orStr(b.String(), "(empty)") + left, Summary: strconv.Itoa(len(entries)) + " entries", Files: citedFiles(files)}
	if len(entries) > 0 {
		o.Listing = listing
	}
	return o, nil
}

func (m *Module) toolListLibraries(r *http.Request, _ map[string]any, ctx ToolCtx) (*Outcome, error) {
	if m.Corpus == nil {
		return nil, errNotHere
	}
	reg := m.Corpus.Reg
	libs := reg.List(m.primaryLabel(), viewerOfCtx(ctx))
	// A chat the person scoped to some libraries is told only of those.
	head := ""
	if scopeChosen(ctx.Library) {
		var in []libraries.Library
		for _, l := range libs {
			if inScope(l.ID, ctx.Library) {
				in = append(in, l)
			}
		}
		if hidden := len(libs) - len(in); hidden > 0 {
			head = "This chat is scoped to these libraries, chosen by the person in the chat's Scope menu; the tools search and read only these.\n"
		}
		libs = in
	}
	lines := make([]string, len(libs))
	// On a Studio with spaces, what the person may do in each library.
	own, spaces := ownSpaceLib(r)
	writes := map[string]bool{}
	if spaces {
		if all, err := kb.LibraryResolver.All(r); err == nil {
			for _, l := range all {
				if l.WrittenThrough() && l.Writable {
					writes[l.ID] = true
				}
			}
		}
	}
	for i, l := range libs {
		kind := " (read only)"
		switch {
		case spaces && l.Primary:
			kind = m.sharedKind(r)
		case l.Primary:
			kind = " (the knowledge base, read and write)"
		case spaces && l.ID == own.ID:
			kind = " (My library, your own: read and write, written as you; name it My library in a path)"
		case writes[l.ID]:
			kind = " (your library on " + l.Host() + ", read and write)"
		case l.Site != "":
			// Transfers write there with the person's own access.
			kind = " (your library on " + l.Host() + ", read only to the file tools; transfer_files can copy files there where the person's account can write)"
		case l.Local && l.Writable:
			kind = " (a folder on this computer, read and write)"
		case l.WriteChoice != nil:
			kind = " (a folder on this computer, read only: the Studio does not change its files)"
		}
		// Its folder held by a sync (a drive not connected): not read only,
		// and the model is told why nothing is written there now.
		if l.HeldWhy != "" {
			what := "a folder on this computer"
			switch {
			case spaces && l.Primary:
				what = "the shared library"
			case l.Primary:
				what = "the knowledge base"
			}
			kind = " (" + what + "; nothing is written in it now: " + strings.TrimSuffix(l.HeldWhy, ".") + ")"
		}
		// Its name first, as the person sees it; the id after, for a
		// tool's library argument and a link.
		s := l.ID + kind
		if name := strings.TrimSpace(l.Label); name != "" && name != l.ID {
			s = name + ", id " + l.ID + kind
		}
		// The other names it answers to: the one everyone else sees, and the
		// one it had before it was renamed.
		if names := l.Names(); len(names) > 1 {
			s += "; also called " + strings.Join(names[1:], ", ")
		}
		s += "; search: names"
		if reg.WordsSearched(l) {
			s += ", full text"
		}
		if reg.MeaningSearched(l) {
			s += ", semantic"
		}
		lines[i] = s
	}
	noun := "libraries"
	if len(libs) == 1 {
		noun = "library"
	}
	return &Outcome{Result: head + orStr(strings.Join(lines, "\n"), "No libraries."), Summary: strconv.Itoa(len(libs)) + " " + noun}, nil
}

// sharedKind is what list_libraries says of the shared library to the
// person in r, on a Studio with spaces: what is true for them.
func (m *Module) sharedKind(r *http.Request) string {
	err := mainLibraryWritable(r)
	if err == nil {
		return " (the shared library, read and write)"
	}
	if gate := m.mainGate(r); gate != nil {
		// Its folders' permissions apply and this chat may not open it.
		return " (the shared library, not open to this chat: " + strings.TrimSuffix(gate.Error(), ".") + ")"
	}
	return " (the shared library, read only for you: only its administrators change it)"
}

func (m *Module) toolQueryCorpus(r *http.Request, args map[string]any, ctx ToolCtx) (*Outcome, error) {
	if m.Corpus == nil {
		return nil, errNotHere
	}
	body := map[string]any{
		"canned": jsString(args["canned"]),
		"n":      math.Min(jsNumberOr(args["n"], 25), 100),
		"days":   math.Min(jsNumberOr(args["days"], 7), 3650),
	}
	if jsTruthy(args["subtree"]) {
		body["subtree"] = jsString(args["subtree"])
	}
	if lib := queryLibrary(scopeParam(args["library"], ctx)); lib != nil {
		body["library"] = lib
	}
	raw, err := jsonv.Marshal(body)
	if err != nil {
		return nil, err
	}
	return traced(r, func(c context.Context) (*Outcome, error) {
		res, err := m.Corpus.Search.QueryLabeled(c, raw, viewerOfCtx(ctx), m.primaryLabel(), ctx.LabelScope)
		if err != nil {
			return nil, err
		}
		lines := []string{strings.Join(res.Columns, " | ")}
		for _, row := range res.Rows {
			lines = append(lines, strings.Join(row, " | "))
		}
		// In a chat limited to labels, that, and the libraries left out or
		// answered in part.
		held := ""
		if len(ctx.LabelScope) > 0 {
			held = "\nOnly files " + search.WithLabels(ctx.LabelScope) + " are counted: this chat's Scope is limited to them."
		}
		if left := libraries.OmissionsText(res.Omitted); left != "" {
			held += "\n" + left
		}
		return &Outcome{Result: jsval.Slice(strings.Join(lines, "\n"), toolOutputCap) + held,
			Summary: strconv.Itoa(len(res.Rows)) + " rows in " + strconv.FormatInt(res.ElapsedMS, 10) + " ms",
			cite:    m.queryFiles(ctx.gate(), res, scopeParam(args["library"], ctx), viewerOfCtx(ctx))}, nil
	})
}

// queryFiles is the files of a query's rows, where its rows are files: in
// the library each row names, else the one it was asked of.
func (m *Module) queryFiles(gate context.Context, res *search.QueryResult, scope []string, v libraries.Viewer) []conversations.File {
	at := slices.Index(res.Columns, "path")
	if at < 0 || (len(res.RowLibraries) > 0 && len(res.RowLibraries) != len(res.Rows)) {
		return nil
	}
	lib := libraries.PrimaryID
	if len(res.RowLibraries) == 0 {
		switch len(scope) {
		case 0:
		case 1:
			l, err := m.Corpus.Reg.Get(gate, scope[0], m.primaryLabel(), v)
			if err != nil {
				return nil
			}
			lib = l.ID
		default:
			return nil
		}
	}
	var out []conversations.File
	for i, row := range res.Rows {
		if at >= len(row) || row[at] == "" {
			continue
		}
		id := lib
		if len(res.RowLibraries) > 0 {
			id = res.RowLibraries[i]
		}
		out = append(out, fileIn(row[at], id))
	}
	return citedFiles(out)
}

/* ---- the RAG proxy's retrieval (ragProxy.ts buildContext) ---- */

const (
	ragContextCap = 14_000
	ragPerHitCap  = 2_500
)

var ragStopwords = func() map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields("the a an and or but not only what which who whom whose why how when where was were is are be been do does did can could should would will shall may might for from with without about into onto that this these those there their they them its our your you me my we us one two three please tell give show short brief paragraph paragraphs sentence sentences word words line lines answer question explain describe summarize summary list") {
		out[w] = true
	}
	return out
}()

// distill is ragProxy.ts's distill: the informative words of a question,
// at most eight.
func distill(query string) []string {
	var b strings.Builder
	for _, r := range strings.ToLower(query) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || isJSSpace(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
	}
	seen := map[string]bool{}
	out := []string{}
	for _, t := range strings.FieldsFunc(b.String(), isJSSpace) {
		if len(t) >= 3 && !ragStopwords[t] && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	if len(out) > 8 {
		out = out[:8]
	}
	return out
}

// blendHits is gufi.ts's blendHits: the best words and meaning matches
// first, then names, the rest of each after, each path once, and a path
// marked by the kind of match it was last found as.
func blendHits(fts, names, vec []gufi.SearchHit, limit int) []gufi.SearchHit {
	vecTop := vec[:min(len(vec), min(6, max(2, limit/3)))]
	ftsTop := fts[:min(len(fts), max(4, limit-len(vecTop)))]
	exact := map[string]string{}
	for _, list := range [][]gufi.SearchHit{vec, names, fts} {
		for _, h := range list {
			exact[h.Path] = h.Mode
		}
	}
	seen := map[string]bool{}
	out := []gufi.SearchHit{}
	for _, list := range [][]gufi.SearchHit{ftsTop, vecTop, names, fts, vec} {
		for _, h := range list {
			if seen[h.Path] || len(out) >= limit {
				continue
			}
			seen[h.Path] = true
			h.Mode = exact[h.Path]
			out = append(out, h)
		}
	}
	return out
}

// buildContext is ragProxy.ts's buildContext over the main library.
func (m *Module) buildContext(ctx context.Context, query string, topK int, tags []string) (*ragContext, error) {
	q := jsval.Slice(query, 300)
	terms := distill(q)
	termQuery := strings.Join(terms, " ")
	if termQuery == "" {
		termQuery = jsval.Slice(q, 100)
	}
	hits, err := m.contextHits(ctx, q, termQuery, terms, topK, tags)
	if err != nil || len(hits) == 0 {
		return nil, err
	}
	var blocks []string
	total := 0
	cache := kb.RootsFrom(m.A.Cfg).ExtractCache()
	for _, h := range hits {
		text := h.Snippet
		if fc, err := kb.ReadFileContent(h.Path, m.A.Cfg.KBRoot, cache); err == nil {
			if v, ok := fc.Get("content"); ok {
				if s, ok := v.(string); ok && s != "" {
					text = jsval.Slice(s, ragPerHitCap)
				}
			}
		}
		text = jsTrim(text)
		if text == "" {
			continue
		}
		n := jsval.Len(text)
		if total+n > ragContextCap {
			break
		}
		total += n
		labels := ""
		if h.Tags != nil && len(*h.Tags) > 0 {
			labels = " (labels: " + strings.Join(*h.Tags, ", ") + ")"
		}
		blocks = append(blocks, "["+strconv.Itoa(len(blocks)+1)+"] "+h.Path+labels+"\n"+text)
	}
	if len(blocks) == 0 {
		return nil, nil
	}
	return &ragContext{Text: strings.Join(blocks, "\n\n"), Terms: terms, Blocks: len(blocks), Chars: total}, nil
}

// contextHits is the files of the main library the grounded model reads for
// a question, q, and its terms: those found by name, words and meaning
// together. With tags, the search is held to the files that carry one
// (ScopeOpts.Labels), and an error where their labels cannot be read.
func (m *Module) contextHits(ctx context.Context, q, termQuery string, terms []string, topK int, tags []string) ([]search.ScopedHit, error) {
	eng := m.Corpus.Search
	meaning := m.Corpus.Reg.Settings().Meaning(libraries.PrimaryID) != "off"
	strongest := func() string {
		strong := append([]string(nil), terms...)
		sort.SliceStable(strong, func(i, j int) bool { return len(strong[i]) > len(strong[j]) })
		return strings.Join(strong[:3], " ")
	}
	if len(tags) > 0 {
		libs, _, err := m.Corpus.Reg.Scope(ctx, []string{libraries.PrimaryID}, libraries.ViewerOf(""), m.primaryLabel())
		if err != nil {
			return nil, err
		}
		find := func(words string) ([]search.ScopedHit, error) {
			om := &libraries.Omissions{}
			at := time.Now()
			hits := eng.SearchScope(ctx, libs, words, topK, search.ScopeOpts{Semantic: meaning, NameLimit: min(topK, 5), Omitted: om, Labels: tags})
			hits = eng.AnnotateOmitting(ctx, hits, tags, om, at)
			for _, o := range om.Items() {
				if !o.Partial {
					return nil, errors.New(o.Label + " was not searched: " + o.Reason)
				}
			}
			return hits[:min(len(hits), topK)], nil
		}
		hits, err := find(termQuery)
		if err == nil && len(hits) == 0 && len(terms) > 3 {
			hits, err = find(strongest())
		}
		return hits, err
	}
	root := m.A.Cfg.GufiIndex
	var vec []gufi.SearchHit
	vecDone := make(chan struct{})
	go func() {
		defer close(vecDone)
		if meaning {
			if v, err := eng.SearchVector(ctx, q, min(topK, 8), root); err == nil {
				vec = v
			}
		}
	}()
	fts, names, err := eng.SearchWordsAndNames(ctx, termQuery, topK, min(topK, 5), root)
	<-vecDone
	if err != nil {
		return nil, err
	}
	// An over-specified AND query finds nothing; the strongest terms again.
	if len(fts) == 0 && len(terms) > 3 {
		if f, _, err := eng.SearchWordsAndNames(ctx, strongest(), topK, 0, root); err == nil {
			fts = f
		}
	}
	blended := blendHits(fts, names, vec, topK)
	scoped := make([]search.ScopedHit, len(blended))
	for i, h := range blended {
		scoped[i] = search.ScopedHit{SearchHit: h, Library: search.HitLibrary{ID: libraries.PrimaryID}}
	}
	return eng.Annotate(ctx, scoped, nil), nil
}

// maxPassages and maxPassageFiles bound search_kb's passages: at most 5
// of a file, of at most 10 files, so 50 passages of about 200 characters,
// some 12,000 characters with their paths, which a small model reads whole.
const (
	maxPassages     = 5
	maxPassageFiles = 10
)

// passagesOutcome is search_kb's answer where several passages of each
// file were asked for: each file under its library's id and name, its
// path in the library (what read_kb_file and a citation take), where the
// file is on its computer when that is known, and its passages numbered.
// What falls short is said: a library with no meaning in its index gives
// one passage a file; a file all of whose chunks were measured and sent
// has no more distinct passages near the search; any other file with
// fewer than asked may have more, and says so. none is the answer where no
// file was found.
func (m *Module) passagesOutcome(hits []search.ScopedHit, libs []libraries.Library, asked int, meaning bool, none, tail string) *Outcome {
	eng := m.Corpus.Search
	byID := map[string]libraries.Library{}
	for _, l := range libs {
		byID[l.ID] = l
	}
	var b strings.Builder
	files := []conversations.File{}
	found := []conversations.Hit{}
	with := map[string]bool{}
	short, marked := false, false
	// byWords: libraries whose passages came from the places with the
	// words searched, not searched by meaning.
	byWords := map[string]bool{}
	for i, h := range hits {
		l := byID[h.Library.ID]
		if i > 0 {
			b.WriteString("\n")
		}
		if l.ID == "" {
			l.ID = h.Library.ID
		}
		b.WriteString(libraryMark(l) + " " + h.Path)
		if tags := h.Tags; tags != nil && len(*tags) > 0 {
			b.WriteString(" [labels: " + strings.Join(*tags, ", ") + "]")
		}
		b.WriteString("\n")
		if where, host := eng.FilePlace(l, h.Path); where != "" {
			if host != "" {
				b.WriteString("  full path on " + host + ": " + where + "\n")
			} else {
				b.WriteString("  full path: " + where + "\n")
			}
		}
		ps := h.Passages
		if len(ps) == 0 && h.Snippet != "" {
			ps = []string{gufi.QuoteOfSnippet(h.Snippet)}
		}
		if len(ps) == 0 {
			b.WriteString("  (filename match)\n")
		}
		for j, p := range ps {
			b.WriteString(fmt.Sprintf("  %d. %s\n", j+1, p))
		}
		// What the index holds of the file, where it is not all of it.
		byMeaning := meaning && eng.Reg.MeaningSearched(l)
		switch {
		case h.PassagesTextPart:
			b.WriteString("  (the index holds only the first part of this file's text)\n")
		case h.PassagesMeaningPart && byMeaning:
			b.WriteString("  (the index has the meaning of only the first part of this file; the rest was looked at for the words searched)\n")
		}
		if h.PassagesLooked && !byMeaning {
			byWords[h.Library.ID] = true
		}
		if len(ps) < asked && (byMeaning || h.PassagesLooked) {
			if h.PassagesAll && len(ps) > 0 {
				short = true
			} else {
				marked = true
				b.WriteString("  (the search did not bring more passages of this file; it may have more)\n")
			}
		}
		files = append(files, fileIn(h.Path, h.Library.ID))
		found = append(found, passagesHit(h, ps))
		with[h.Library.ID] = true
	}
	result := none
	if len(hits) > 0 {
		result = strings.TrimRight(b.String(), "\n") + "\nRead a hit with read_kb_file and its library."
	}
	var notes []string
	if short {
		other := ""
		if marked {
			other = ", unless marked so,"
		}
		notes = append(notes, fmt.Sprintf("A file with fewer than %d passages%s has no more distinct ones near the search.", asked, other))
	}
	for _, l := range libs {
		switch {
		case !with[l.ID] || meaning && eng.Reg.MeaningSearched(l):
		case byWords[l.ID]:
			notes = append(notes, l.Label+" was not searched by meaning, so its passages are the places in its files that hold the words searched.")
		default:
			notes = append(notes, l.Label+" was not searched by meaning, so its files give one passage each, from the text around the best match.")
		}
	}
	if len(notes) > 0 {
		result += "\n" + strings.Join(notes, " ")
	}
	return &Outcome{Result: result + tail, Summary: hitsSummary(len(hits), len(with), len(libs)), Files: citedFiles(files), Hits: rowHits(found)}
}
