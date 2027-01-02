// Package libapi serves the library and search routes of the Studio
// (routes.ts's /api/search and /api/libraries, libraryScope.ts) from
// internal/libraries and internal/search, and fills the App's Libraries
// provider.
package libapi

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
	"math"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// Service is the track's state, one per server.
type Service struct {
	a      *app.App
	Reg    *libraries.Registry
	Engine *search.Engine
	Pool   *remote.Pool
	builds *builds
}

var (
	buildsMu sync.Mutex
	buildsOf = map[*app.App]*builds{}
)

// New is the service over a's shared registry and engine, and its one
// set of library builds.
func New(a *app.App) *Service {
	e := search.Of(a)
	s := &Service{a: a, Reg: e.Reg, Engine: e, Pool: e.Pool}
	buildsMu.Lock()
	b := buildsOf[a]
	if b == nil {
		b = newBuilds(s)
		buildsOf[a] = b
	}
	buildsMu.Unlock()
	s.builds = b
	return s
}

// Register serves the track's routes on mux and fills its provider.
func Register(mux *http.ServeMux, a *app.App) {
	s := New(a)
	if gufitrace.Default == nil {
		gufitrace.Default = gufitrace.NewLog(os.Getenv("STUDIO_DATA_DIR"), a.Cfg.IndexBase, func() bool { return a.Settings.Effective().GufiLog })
	}
	libraries.CheckDest = remote.SSHDest
	kb.LibraryResolver = kbResolver{s}
	// A library's own files are named on the Notices page by the name it
	// is shown by now.
	unread.LibraryName = s.builds.shownName
	kb.SharedAsPerson = s.sharedAsPerson
	kb.AsPersonErr = s.asPersonErr
	kb.FilesAsPerson = s.filesAsPerson
	kb.PersonLabelsOf = s.personLabelsOf
	kb.AsPersonCacheKey = s.Engine.AsPersonCacheKey
	a.Providers.SharedReadCheck = s.sharedReadCheck
	s.Reg.Users().Shared = s.sharedReading
	kb.BucketFiles, kb.BucketText = bucketFiles{s}, bucketFiles{s}
	s.wireLocalWrite()
	kb.BucketWritable = func(id string) (bool, string) {
		if d := s.Reg.BuiltDef(id); d != nil && d.Bucket != nil {
			return s.bucketWritable(*d)
		}
		return false, ""
	}
	kb.MainWriter = func(r *http.Request) (bool, string) { return mainlib.Request(a, r) }
	kb.MainAdmin = func(r *http.Request) (bool, string) { return mainlib.AdminRequest(a, r) }
	kb.MainAdder = func(r *http.Request) (bool, string) {
		_, add, why := mainlib.Access(a, r)
		return add, why
	}
	// remote-stats.json keeps counts only for libraries that still exist:
	// a removed library's entry goes with it, and entries left by earlier
	// removals are dropped when the file is read.
	users := s.Reg.Users()
	kb.RemoteStatsKnown = func(root string) bool {
		_, d, err := users.FindRoot(root)
		return err == nil && d != nil
	}
	users.OnRemoved(func(root string) { kb.ForgetRemoteStats(a.Cfg.IndexBase, root) })
	kb.LoadRemoteStats(a.Cfg.IndexBase)
	s.Reg.OnRemoved(func(id string) { kb.LinkStore().DropLibrary("", id) })
	s.Reg.OnRemoved(func(id string) {
		if s.builds != nil {
			s.builds.forgetUnread(id)
		}
	})
	a.Providers.Libraries = func(r *http.Request, kbLabel, viewer string) ([]json.RawMessage, error) {
		v := libraries.ViewerOf(viewer)
		if r != nil {
			s.bucketVisit(r)
		}
		var out []json.RawMessage
		listed := s.Reg.List(kbLabel, v)
		named := map[string]int{}
		for _, l := range listed {
			named[strings.ToLower(l.Label)]++
		}
		for _, l := range listed {
			p := libraries.Public(s.forRequest(r, l))
			if named[strings.ToLower(l.Label)] > 1 {
				p.Folder = l.Folder
				// Where people sign in, only a folder of their own is said.
				if p.Folder == "" && !s.authEnabled(r) {
					p.Folder = l.SourceRoot
				}
			}
			p.FullExport = s.mayFullExport(r, l, v)
			p.FullDownload = p.FullExport && !s.authEnabled(r)
			if l.ID == libraries.PrimaryID && a.FolderGateOn() {
				admin := false
				if r != nil {
					admin, _ = mainlib.AdminRequest(a, r)
				}
				notKnown := a.FolderState() == app.FoldersNotKnown
				p.AssistantWhy = foldergate.AssistantWhy(true, notKnown, admin, len(listed) == 1)
				// An administrator's attachments go into the shared library
				// where they have no My library of their own (chat
				// attachSpace); everyone else's are theirs, or refused as
				// they are with the setting off.
				p.ClosedWhy = foldergate.PagesWhy(notKnown, admin, admin && !slices.ContainsFunc(listed, func(o libraries.Library) bool { return o.Space && o.SharedFrom == "" }))
			}
			b, err := json.Marshal(p)
			if err != nil {
				return nil, err
			}
			out = append(out, b)
		}
		return out, nil
	}
	h := func(fn func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
		return apierr.Handler(a.Log, fn)
	}
	// manage is h for a route that manages a library: while the shared
	// library follows its folders' permissions, a request the route table
	// closed does not manage it (its id, or no library named) here either.
	manage := func(fn func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
		return h(func(w http.ResponseWriter, r *http.Request) error {
			if foldergate.MayNameShared(r.PathValue("id")) {
				if err := foldergate.Require(r.Context(), a.FolderGateOn()); err != nil {
					return err
				}
			}
			return fn(w, r)
		})
	}
	// shared is h for a route of the shared library alone (its common
	// external database), checked as manage checks it.
	shared := func(fn func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
		return h(func(w http.ResponseWriter, r *http.Request) error {
			if err := foldergate.Require(r.Context(), a.FolderGateOn()); err != nil {
				return err
			}
			return fn(w, r)
		})
	}
	mux.HandleFunc("GET /api/search", h(s.search))
	mux.HandleFunc("GET /api/libraries", h(s.list))
	mux.HandleFunc("POST /api/libraries/cited", h(s.citedPaths))
	mux.HandleFunc("GET /api/kb/details", h(s.details))
	mux.HandleFunc("GET /api/kb/topology", h(s.topology))
	mux.HandleFunc("GET /api/libraries/{id}/topology", h(s.topology))
	// gufi_vt's remote command reaches the server here (gufiVt.ts): a
	// location's gufi_query, run on its host. Go's own: the locations it
	// answers for are those of the Go server's statements.
	mux.HandleFunc("POST /internal/gufi-vt", s.Engine.ServeGufiVt)
	mux.HandleFunc("POST /api/query", h(s.query))
	mux.HandleFunc("POST /api/query/sql", h(s.querySQL))
	mux.HandleFunc("POST /api/query/export", h(s.queryExport))
	mux.HandleFunc("GET /api/query/exports/{name}", h(s.exportFile))
	mux.HandleFunc("GET /api/query/export-downloads/{token}", h(s.exportDownload))
	mux.HandleFunc("GET /api/query/saved", h(s.savedList))
	mux.HandleFunc("POST /api/query/saved", h(s.savedAdd))
	mux.HandleFunc("DELETE /api/query/saved/{id}", h(s.savedDelete))
	mux.HandleFunc("PUT /api/libraries/{id}/name", manage(s.setName))
	// The library write routes, builds and read-through settings: Go's in
	// Node-free mode. With Node beside, they stay Node's, which keeps the
	// libraries it builds and syncs in its own memory.
	kb.LocalIndexing = s.localIndexing
	if a.NodeFree() {
		mux.HandleFunc("POST /api/libraries", manage(s.addLibrary))
		mux.HandleFunc("DELETE /api/libraries/{id}", manage(s.removeLibrary))
		mux.HandleFunc("PUT /api/libraries/{id}/depth", manage(s.setDepth))
		mux.HandleFunc("PUT /api/libraries/{id}/meaning", manage(s.setMeaning))
		mux.HandleFunc("POST /api/libraries/build/check", h(s.buildCheck))
		mux.HandleFunc("POST /api/libraries/build/count", h(s.localCount))
		mux.HandleFunc("GET /api/libraries/folders", h(s.localFolders))
		mux.HandleFunc("POST /api/libraries/check", h(s.indexCheck))
		mux.HandleFunc("POST /api/libraries/build", h(s.buildAdd))
		mux.HandleFunc("GET /api/libraries/suggestions", h(s.suggestions))
		mux.HandleFunc("POST /api/libraries/suggestions/full-disk-access", h(s.openFullDiskAccess))
		mux.HandleFunc("POST /api/libraries/{id}/rebuild", manage(s.rebuild))
		mux.HandleFunc("PUT /api/libraries/{id}/download", manage(s.setDownload))
		mux.HandleFunc("PUT /api/libraries/{id}/write", manage(s.setWrite))
		mux.HandleFunc("GET /api/libraries/{id}/skip", manage(s.skipGet))
		mux.HandleFunc("PUT /api/libraries/{id}/skip", manage(s.skipPut))
		mux.HandleFunc("GET /api/libraries/{id}/log", manage(s.libraryLog))
		mux.HandleFunc("GET /api/libraries/{id}/support", manage(s.librarySupport))
		mux.HandleFunc("POST /api/libraries/copy", h(s.copyAdd))
		mux.HandleFunc("POST /api/libraries/{id}/update", manage(s.copyUpdate))
		mux.HandleFunc("PUT /api/libraries/{id}/copy", manage(s.copySettings))
		mux.HandleFunc("POST /api/libraries/bucket", h(s.bucketAdd))
		mux.HandleFunc("GET /api/libraries/buckets", h(s.pwBucketsList))
		mux.HandleFunc("POST /api/libraries/buckets/folders", h(s.pwBucketFolders))
		mux.HandleFunc("PUT /api/libraries/{id}/bucket", manage(s.bucketSettings))
		mux.HandleFunc("GET /api/libraries/{id}/bucket/text", manage(s.bucketTextEstimate))
		mux.HandleFunc("GET /api/libraries/{id}/bucket/count", manage(s.bucketCount))
		mux.HandleFunc("POST /api/libraries/{id}/bucket/text/stop", manage(s.bucketTextStop))
		mux.HandleFunc("PUT /api/libraries/{id}/read-through", manage(s.readThroughSave))
		mux.HandleFunc("POST /api/libraries/{id}/read-through/test", manage(s.readThroughTest))
		// The GUFI common external database preview (extdbpreview.go).
		mux.HandleFunc("GET /api/extdb", shared(s.extdbStatus))
		mux.HandleFunc("POST /api/extdb/{id}/write", shared(s.extdbWrite))
		index.Of(a).OnChange(func(string) { s.builds.extChanged(libraries.PrimaryID) })
		index.Of(a).Hooks.RequestAllLibrarySyncs = s.builds.requestAllSyncs
		index.Of(a).Hooks.OtherFormat = func() bool {
			return s.builds.extOn("kb") || s.builds.extRecordOf("kb").Format == "ext"
		}
		index.Of(a).Hooks.JobAllowed = s.jobAllowed
		index.Of(a).Hooks.PressHere = func(r *http.Request) bool { return kb.PressHere(r, libraries.PrimaryID, true) }
		changed := a.Providers.CredentialChanged
		a.Providers.CredentialChanged = func(owner string) {
			s.builds.pwb.forget(owner)
			if changed != nil {
				changed(owner)
			}
		}
		a.OnStart("libraries: ACTIVATE buckets", s.pwStart)
		a.OnIndexWork("libraries: sync", s.builds.startSync)
		a.OnIndexWork("libraries: copies", s.builds.startCopies)
		a.OnIndexWork("libraries: buckets", s.builds.startBuckets)
		a.OnIndexWork("libraries: GUFI's format, for those an earlier Studio converted", s.builds.extConvertEarlier)
		a.OnIndexWork("libraries: scanned documents read in part", s.builds.lookPagesAtStart)
		// The remaining pages of scanned documents, read when a person asks
		// (pagesread.go): one reader for the Studio, whoever signs in.
		pr := s.newPagesReader()
		kb.PagesReader, kb.MayIndex = pr, s.mayIndex
		a.OnIndexWork("libraries: the remaining pages of scanned documents", pr.r.Run)
		a.OnStopWait("libraries: stop builds", s.builds.cut, s.builds.waitCut)
	}
	logLibraryStates(a, s)
}

// viewer is req.user?.id ?? null as Node's routes read it, through the
// platform track's ViewerOf (the front's verified user, or Node's answer
// over the bridge where identity headers pass through).
func (s *Service) viewer(r *http.Request) (libraries.Viewer, error) {
	v, err := platform.Of(s.a).ViewerOf(r)
	if err != nil {
		var ne *app.NodeError
		if errors.As(err, &ne) && ne.Status == http.StatusUnauthorized {
			return nil, apierr.New(401, "authentication required")
		}
		return nil, err
	}
	if v != nil && v.User != nil {
		return libraries.ViewerOf(v.User.ID), nil
	}
	if v != nil && v.AuthEnabled {
		// ownerOf(null) with sign-in on: nobody, so no user libraries.
		return libraries.Deployment, nil
	}
	return libraries.ViewerOf(""), nil
}

func (s *Service) kbLabel() string { return s.a.Settings.Effective().KbLabel }

func jsNumberOr(v string, d float64) float64 {
	v = strings.TrimSpace(v)
	if v == "" {
		return d
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil || n == 0 || math.IsNaN(n) {
		return d
	}
	return n
}

// first is Fastify's querystring value for a key given once (a repeated
// key is an array; the routes here read the first).
func first(q map[string][]string, k string) string {
	if v := q[k]; len(v) > 0 {
		return v[0]
	}
	return ""
}

// validateText is refine.ts validateText.
func (s *Service) validateText(ctx context.Context, text string) error {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	why := checkShape(text)
	if why == "" {
		why = s.Engine.CheckFTS(ctx, text)
	}
	if why == "" {
		return nil
	}
	why = strings.TrimPrefix(why, "fts5: ")
	if strings.HasPrefix(why, "fts5:") {
		why = strings.TrimLeft(why[5:], " ")
	}
	if c, ok := strings.CutPrefix(why, "no such column: "); ok {
		why = `"` + c + `" was read as a column name, so a word with a hyphen or a colon needs quotes`
	}
	return apierr.New(400, "The text search cannot be read (%s). Put a word with punctuation in double quotes, such as \"covid-19\", and write AND, OR and NOT in capitals between words.", why)
}

func checkShape(expr string) string {
	if strings.Count(expr, `"`)%2 == 1 {
		return "a quotation mark is not closed"
	}
	bare := quoted.ReplaceAllString(expr, "")
	depth := 0
	for _, c := range bare {
		if c == '(' {
			depth++
		}
		if c == ')' {
			depth--
			if depth < 0 {
				return "a closing bracket has no opening one"
			}
		}
	}
	if depth != 0 {
		return "a bracket is not closed"
	}
	if opEnds.MatchString(expr) {
		return "AND, OR and NOT need words on both sides"
	}
	return ""
}

type searchAnswer struct {
	Hits    []search.ScopedHit   `json:"hits"`
	Gufi    []gufitrace.Command  `json:"gufi"`
	Slow    []string             `json:"slow,omitempty"`
	Omitted []libraries.Omission `json:"omitted,omitempty"`
	// Searched names the libraries the search covered, by id: with no
	// library asked for, the main library alone, as on every route; a caller
	// asks for library=all to search every library it can read.
	Searched []string `json:"searched"`
	// LastSearch is, for each library on another computer in scope, what
	// its card in Settings says of its last search; null for nothing.
	LastSearch map[string]*libraries.LastSearch `json:"lastSearch,omitempty"`
	// Notes are the lines the search says besides its hits, in search_kb's
	// words (search.PageNotes): that a library's files listed came by
	// meaning, none holding the one word or phrase searched, and that an
	// excluded number left files out.
	Notes []string `json:"notes,omitempty"`
}

func (s *Service) search(w http.ResponseWriter, r *http.Request) error {
	qs := r.URL.Query()
	q := first(qs, "q")
	refine := search.RefineOf(first(qs, "name"), first(qs, "text"), first(qs, "match"))
	if strings.TrimSpace(q) == "" && refine == nil {
		apierr.JSON(w, 200, map[string]any{"hits": []any{}, "searched": []string{}})
		return nil
	}
	if refine != nil {
		if err := s.validateText(r.Context(), refine.Text); err != nil {
			return err
		}
	}
	n := int(math.Min(jsNumberOr(first(qs, "limit"), 50), 1000))
	viewer, err := s.viewer(r)
	if err != nil {
		return err
	}
	libs, omitted, err := s.Reg.Scope(r.Context(), qs["library"], viewer, s.kbLabel())
	if err != nil {
		return err
	}
	om := &libraries.Omissions{}
	om.Set(omitted)
	if libs, err = s.sharedInScope(r, libs, om); err != nil {
		return err
	}
	if !s.Engine.GufiInstalled() {
		remoteAny := false
		for _, l := range libs {
			remoteAny = remoteAny || l.Site != ""
		}
		if !remoteAny {
			apierr.JSON(w, 200, map[string]any{"hits": []any{}, "error": "GUFI is not installed here", "searched": []string{}})
			return nil
		}
	}
	var semantic bool
	if refine != nil {
		semantic = refine.Text != "" && gufi.WantsSemantic(search.MeaningPhrase(refine.Text))
	} else {
		semantic = gufi.WantsSemantic(q)
	}
	text := q
	if refine != nil {
		text = ""
	}
	slow := []string{}
	started := time.Now()
	ctx, commands := gufitrace.Start(s.personReason(r.Context(), r), "search")
	var filter []string
	if t := first(qs, "tags"); t != "" {
		for _, x := range strings.Split(t, ",") {
			if x != "" {
				filter = append(filter, x)
			}
		}
	}
	// Labels are each library's own: with a label filter, a file two
	// nested libraries found is joined after the filter, so one labelled
	// in the outer library alone keeps its hit there.
	later := len(filter) > 0
	var noWords []string
	hits := s.Engine.SearchScope(ctx, libs, text, n, search.ScopeOpts{Semantic: semantic, Slow: &slow, Omitted: om, Refine: refine, JoinLater: later, NoWords: &noWords, Labels: filter})
	cmds := commands()
	hits = s.Engine.AnnotateOmitting(ctx, hits, filter, om, started)
	if later {
		hits = s.Engine.JoinNested(libs, hits, n)
	}
	if cmds == nil {
		cmds = []gufitrace.Command{}
	}
	notes := search.PageNotes(hits, noWords, libs, text, refine, filter)
	apierr.JSON(w, 200, searchAnswer{Hits: hits, Gufi: cmds, Slow: slow, Omitted: om.Items(), Searched: searchedOf(libs, om.Items()), LastSearch: s.lastSearches(libs), Notes: notes})
	return nil
}

func (s *Service) list(w http.ResponseWriter, r *http.Request) error {
	libs := s.Reg.ProbeAll(r.Context(), s.kbLabel())
	viewer, verr := s.viewer(r)
	if verr == nil {
		s.Reg.NamesFor(libs, viewer)
	}
	out := make([]libraries.SettingsLibrary, 0, len(libs))
	auth := s.authEnabled(r)
	for _, l := range libs {
		v := s.withPlace(r.Context(), s.withOverlap(s.Reg.SettingsView(s.forRequest(r, l))))
		// The card's lines of scanned documents say how to read the rest,
		// to one who may press.
		if v.Build != nil && v.Build.PagesNotRead != nil && kb.PressHere(r, v.ID, l.Primary) {
			b := *v.Build
			b.PagesNotRead = b.PagesNotRead.WithHow()
			v.Build = &b
		}
		// Where people sign in, the deployment's libraries are removed by
		// its administrators.
		if auth && !l.Primary && !l.Pinned {
			v.RemoveWhy = s.removeWhy(r)
		}
		out = append(out, v)
	}
	// A person's own bucket libraries, where people sign in; those that
	// waited for them are listed now.
	s.bucketVisit(r)
	if v := viewer; verr == nil && v != nil {
		for _, d := range s.Reg.Owned(s.Reg.Users().OwnerOf(*v)) {
			if l, err := s.Reg.Get(r.Context(), d.ID, s.kbLabel(), v); err == nil {
				out = append(out, s.Reg.SettingsView(l))
			}
		}
	}
	// canBuild: localBuildOffered(), libraries built of folders here
	// where nobody signs in.
	apierr.JSON(w, 200, struct {
		Libraries []libraries.SettingsLibrary `json:"libraries"`
		CanBuild  bool                        `json:"canBuild"`
		// Buckets: Add a library speaks of ACTIVATE buckets (pwShown).
		Buckets bool `json:"buckets"`
		// BucketEndpoints: the endpoints a bucket can be given, where people
		// sign in (STUDIO_BUCKET_ENDPOINTS).
		BucketEndpoints []string `json:"bucketEndpoints,omitempty"`
	}{out, !s.authEnabled(r), s.pwShown(r), s.bucketEndpoints(r)})
	return nil
}

// forRequest is l as the person in r may use it: the main library is
// written by everyone signed in unless Settings narrows that, to adding
// new files and folders (AddOnly) or to its administrators (mainlib).
// mayFullExport is whether the person in r may run a full query export of l:
// the Studio's administrators, l's owner, or everyone where the Studio's
// setting says so. A person who may not is offered only the export of the
// rows shown.
func (s *Service) mayFullExport(r *http.Request, l libraries.Library, v libraries.Viewer) bool {
	if !s.Engine.FullExportThere(l) {
		return false
	}
	if ok, _ := mainlib.AdminRequest(s.a, r); ok {
		return true
	}
	if s.a.Settings.Effective().QueryExporters == "everyone" {
		return true
	}
	return s.Engine.MayExportFull(l, v)
}

func (s *Service) forRequest(r *http.Request, l libraries.Library) libraries.Library {
	if r == nil {
		return l
	}
	// A name an administrator gives the Studio's own library is everyone's.
	if l.NameSeenBy != "" && !l.Remote() && l.Owner == "" && s.authEnabled(r) {
		if ok, _ := mainlib.AdminRequest(s.a, r); ok {
			l.NameSeenBy, l.NameBase = libraries.NameSeenByEveryone, l.DefaultLabel
		}
	}
	if !l.Remote() && l.Owner == "" && s.authEnabled(r) {
		l = libraries.OpenTo(l, mainlib.Says(s.a, l.Primary && l.Writable))
	}
	if !l.Primary || !l.Writable {
		return l
	}
	if write, add, why := mainlib.Access(s.a, r); !write {
		l = libraries.ReadOnlyFor(l, why)
		l.AddOnly = add
	}
	return l
}

func (s *Service) authEnabled(r *http.Request) bool {
	if v, err := platform.Of(s.a).ViewerOf(r); err == nil && v != nil {
		return v.AuthEnabled
	}
	return s.a.Cfg.AuthEnabled()
}

// lastSearches is what the last search of each library on another computer
// came to, so a page that shows its card need not ask.
func (s *Service) lastSearches(libs []libraries.Library) map[string]*libraries.LastSearch {
	out := map[string]*libraries.LastSearch{}
	for _, l := range libs {
		if l.Remote() {
			out[l.ID] = s.Reg.LastSearch(l.IndexRoot)
		}
	}
	return out
}

// searchedOf is the libraries a search covered: those in scope, less one
// stopped at the time limit, which is in slow and omitted instead. One that
// answered with nothing, or in part, was searched and says why in omitted.
func searchedOf(libs []libraries.Library, omitted []libraries.Omission) []string {
	left := map[string]bool{}
	for _, o := range omitted {
		if o.TimeLimit {
			left[o.ID] = true
		}
	}
	searched := make([]string, 0, len(libs))
	for _, l := range libs {
		if !left[l.ID] {
			searched = append(searched, l.ID)
		}
	}
	return searched
}
