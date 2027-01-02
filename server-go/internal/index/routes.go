package index

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/cloudhome"
	"github.com/parallelworks/activate-studio/server-go/internal/embedendpoint"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
	"github.com/parallelworks/activate-studio/server-go/internal/memlimit"
	"github.com/parallelworks/activate-studio/server-go/internal/skipfile"
	"github.com/parallelworks/activate-studio/server-go/internal/wslpath"
)

// Register serves the index's routes (indexRoutes.ts) and the history routes (history.ts) where Go builds the index
// (Node-free mode, or STUDIO_GO_INDEX=1), sets the index providers, and
// runs the background sync where this process holds the index lock.
// Elsewhere it registers nothing, and the routes stay Node's.
func Register(mux *http.ServeMux, a *app.App) {
	if !a.GoIndexes() {
		return
	}
	ix := Of(a)
	if !a.Cfg.NodeOff {
		// Node runs beside (STUDIO_GO_INDEX=1) and numbers its own index jobs
		// (a library's build) from 1: Go's start above them, and a job id
		// below that is Node's.
		ix.mu.Lock()
		if ix.seq == ix.jobsBefore {
			// No job given yet: this start's random place, above Node's.
			ix.seq += NodeJobIDs
			ix.jobsBefore = ix.seq
		}
		ix.seq = max(ix.seq, NodeJobIDs)
		ix.mu.Unlock()
	}
	ix.Hooks.RequireWritable = ix.defaultRequireWritable
	ix.Hooks.RequireAddable = ix.defaultRequireAddable
	ix.History = newHistory(ix)
	// Before the server listens, so no write is taken into a folder held.
	ix.LookAtStart()
	ix.register(mux)
	a.Providers.StartBuild = func(r *http.Request) (json.RawMessage, error) {
		j, err := ix.StartBuild()
		if err != nil {
			return nil, err
		}
		return marshal(j)
	}
	a.Providers.IndexDir = func(r *http.Request, rel string) error {
		_, err := ix.IndexDir(r.Context(), rel)
		return err
	}
	a.Providers.SetupIndexState = func(r *http.Request, indexed, files bool) (app.SetupIndex, error) {
		out := app.SetupIndex{Job: json.RawMessage("null"), EarlierIndex: json.RawMessage("null")}
		if j := ix.CurrentBuild(); j != nil {
			out.Job, _ = marshal(j)
		}
		if !indexed {
			if e := ix.EarlierIndexOf(ix.P.KBRoot); e != nil {
				out.EarlierIndex, _ = marshal(e)
			}
		}
		// ?files=1 (Settings, Libraries and the wizard): the main folder's
		// count from its index, as setup.ts reads corpusStats.
		if files && indexed && kb.Default != nil {
			if ok, n, _, _ := kb.Default.CorpusStats(r.Context()); ok {
				f := int(n)
				out.Files = &f
			}
		}
		return out, nil
	}
	a.Providers.PeopleGufi = func() (string, string, bool) {
		if !ix.FollowsFiles() {
			// The index in use does not follow its folders: the Studio's
			// own, as before.
			return a.Cfg.GufiBin, "", false
		}
		dir, why := ix.PeopleGufi()
		return dir, why, why == gufiMaking
	}
	a.Providers.IndexDirMS = func(ctx context.Context, rel string) (int64, error) { return ix.IndexDir(ctx, rel) }
	a.Providers.IndexRootDB = func(ctx context.Context) (int64, error) { return ix.IndexRootDb(ctx) }
	// afterChange: the folder list and the assistant's view of the folder
	// are stale (gufi.ts, chat/context.ts); their owners answer Changed.
	ix.Hooks.InvalidateContext = func() { a.Providers.Changed(context.Background(), "context") }
	ix.OnChange(func(string) { a.Providers.Changed(context.Background(), "dbList", "context") })
	registerOverlay(a, ix)
	a.AddBusyAs("indexing", ix.Running)
	a.OnIndexWork("index sync", func(ctx context.Context) {
		ix.Start(ctx, func(ctx context.Context, log func(string)) {
			if snap, err := ix.History.CaptureIfStale(ctx); err == nil && snap != nil {
				log(fmt.Sprintf("history: captured snapshot %s (%d files)", snap.ID, snap.Files))
			}
		})
	})
	a.OnNoIndexWork("index: another Studio does the index work", func(context.Context) { ix.othersIndex() })
	a.OnStopWait("index jobs", ix.cutJobs, ix.waitJobs)
}

// NodeJobIDs is where Go's index job ids start while Node runs beside it.
const NodeJobIDs = 1 << 21

// jobIDRoom is how far a start's index job ids may begin above where they
// start (1, or NodeJobIDs with Node beside). Each start begins at a random
// place in it, so an id a page holds from before a restart is not given to
// another job, and stays far below 2^53.
const jobIDRoom = 1 << 30

// jobIDStart is where a start's ids begin in jobIDRoom (a test puts its own).
var jobIDStart = func() int { return rand.IntN(jobIDRoom) }

func writeOK(w http.ResponseWriter, v any) error {
	b, err := marshal(v)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, err = w.Write(b)
	return err
}

// readBody is the request's JSON object, or an empty one.
func readBody(r *http.Request) map[string]any {
	m := map[string]any{}
	if r.Body == nil {
		return m
	}
	b, _ := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	// Kept, for a request handed on to Node.
	r.Body = io.NopCloser(bytes.NewReader(b))
	if len(b) > 0 {
		json.Unmarshal(b, &m)
	}
	if m == nil {
		m = map[string]any{}
	}
	return m
}

// jsNum is JavaScript's Number(v); NaN for what is not a number.
func jsNum(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case bool:
		if x {
			return 1
		}
		return 0
	case nil:
		return 0
	case string:
		t := strings.TrimSpace(x)
		if t == "" {
			return 0
		}
		f, err := strconv.ParseFloat(t, 64)
		if err != nil {
			return math.NaN()
		}
		return f
	}
	return math.NaN()
}

// jsString is String(v) for the values a JSON body holds.
func jsString(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case float64:
		b, _ := json.Marshal(x)
		return string(b)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func (ix *Indexer) defaultRequireWritable(r *http.Request, library string) error {
	return ix.requireAccess(r, library, false)
}

// defaultRequireAddable is defaultRequireWritable that also lets through
// a person who may add to the library though not change it.
func (ix *Indexer) defaultRequireAddable(r *http.Request, library string) error {
	return ix.requireAccess(r, library, true)
}

func (ix *Indexer) requireAccess(r *http.Request, library string, adding bool) error {
	want := strings.TrimSpace(library)
	if want == "" {
		want = "kb"
	}
	if strings.ToLower(want) == "all" {
		return apierr.New(400, "This action works in one library at a time, and the items are in more than one (All libraries is selected).")
	}
	if ix.App == nil || ix.App.Providers.Libraries == nil {
		if want == "kb" {
			return nil
		}
		return apierr.New(404, "no library named %s", want)
	}
	label := ""
	if ix.App.Settings != nil {
		label = ix.App.Settings.Effective().KbLabel
	}
	viewer := ""
	if u := auth.UserOf(r); u != nil {
		viewer = u.ID
	}
	libs, err := ix.App.Providers.Libraries(r, label, viewer)
	if err != nil {
		return err
	}
	for _, raw := range libs {
		var l struct {
			ID          string `json:"id"`
			Label       string `json:"label"`
			Writable    bool   `json:"writable"`
			ReadOnlyWhy string `json:"readOnlyWhy"`
			AddOnly     bool   `json:"addOnly"`
			HeldWhy     string `json:"heldWhy"`
		}
		if json.Unmarshal(raw, &l) != nil || l.ID != want {
			continue
		}
		if adding && l.AddOnly {
			return nil
		}
		if l.ReadOnlyWhy != "" {
			return apierr.New(403, "%s", l.ReadOnlyWhy)
		}
		// A library a sync holds (its folder empty and not the one indexed,
		// or the main folder not there) says so, as its card does.
		if !l.Writable && l.HeldWhy != "" {
			return apierr.New(403, "%s", l.HeldWhy)
		}
		if !l.Writable {
			return apierr.New(403, "%s is read only", l.Label)
		}
		return nil
	}
	return apierr.New(404, "no library named %s", want)
}

// primary is the library a request names (?library= or its body's).
func primaryOf(r *http.Request, body map[string]any) string {
	q := r.URL.Query()
	if q.Has("library") {
		return q.Get("library")
	}
	if v, ok := body["library"]; ok && v != nil {
		return jsString(v)
	}
	return ""
}

func (ix *Indexer) authEnabled() bool { return ix.App != nil && ix.App.Cfg.AuthEnabled() }

func (ix *Indexer) requireSingleUser(what string) error {
	if ix.authEnabled() {
		return apierr.New(403, "%s is for a single-user install; on this Studio the deployment manages the index", what)
	}
	return nil
}

func (ix *Indexer) readerOptions() ReaderOptions {
	s := ix.Settings.Get("kb")
	vision := false
	if ix.App != nil && ix.App.Settings != nil {
		eff := ix.App.Settings.Effective()
		vision = eff.AiEnabled && s.OCR && s.ImageDescriptions && eff.VisionModel != ""
	}
	return ReaderOptions{Documents: s.Documents, OCR: s.OCR, LegacyOffice: s.LegacyOffice, PDFReader: s.PDFReader, Vision: vision}
}

func (ix *Indexer) report() Report { return ExtractorReportFor(ix.readerOptions(), ix.P.ProjectRoot) }

func expandHome(p string) string {
	// A Windows path typed under WSL (C:\Users\me) is its /mnt/c folder.
	if q, ok := wslpath.FromWindows(p); ok {
		p = q
	}
	home, _ := os.UserHomeDir()
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(home, p)
}

func within(parent, child string) bool {
	return child == parent || strings.HasPrefix(child, parent+string(filepath.Separator))
}

func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		if a, err := filepath.Abs(r); err == nil {
			return a
		}
	}
	a, _ := filepath.Abs(p)
	return a
}

func (ix *Indexer) register(mux *http.ServeMux) {
	var log = ix.App.Log
	plain := func(h func(http.ResponseWriter, *http.Request) error) http.HandlerFunc { return apierr.Handler(log, h) }
	// wrap is plain for a route of the shared library's index: while the
	// shared library follows its folders' permissions, a request the route
	// table closed is refused here too (internal/foldergate).
	wrap := func(h func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
		return plain(func(w http.ResponseWriter, r *http.Request) error {
			if err := foldergate.Require(r.Context(), ix.App.FolderGateOn()); err != nil {
				return err
			}
			return h(w, r)
		})
	}
	// with the request's body read once, and the library it names checked.
	writable := func(h func(w http.ResponseWriter, r *http.Request, body map[string]any) error) http.HandlerFunc {
		return wrap(func(w http.ResponseWriter, r *http.Request) error {
			body := readBody(r)
			if err := ix.Hooks.RequireWritable(r, primaryOf(r, body)); err != nil {
				return err
			}
			return h(w, r, body)
		})
	}
	// managed is writable for what only the Studio's administrators do to
	// the main library's index: build it again, delete it, and its
	// snapshots. Everyone who may change its files still indexes them.
	managed := func(h func(w http.ResponseWriter, r *http.Request, body map[string]any) error) http.HandlerFunc {
		return writable(func(w http.ResponseWriter, r *http.Request, body map[string]any) error {
			if err := ix.requireAdmin(r); err != nil {
				return err
			}
			return h(w, r, body)
		})
	}
	notFound := func(w http.ResponseWriter) error {
		apierr.JSON(w, 404, map[string]string{"error": "no such job"})
		return nil
	}
	ix.registerEmbedEndpoint(mux, plain)
	jobID := func(r *http.Request) int {
		f := jsNum(r.PathValue("id"))
		if f != math.Trunc(f) || math.IsNaN(f) {
			return -1
		}
		return int(f)
	}

	allowed := func(r *http.Request, j IndexJob) bool {
		return ix.Hooks.JobAllowed == nil || ix.Hooks.JobAllowed(r, j.Dir)
	}

	// Not checked again by the gate's second line: what it answers someone
	// who does not administer, while folders' permissions apply or it is
	// not known whether they do, names nothing (below).
	mux.HandleFunc("GET /api/index/status", plain(func(w http.ResponseWriter, r *http.Request) error {
		st := ix.Status()
		o := st["\x00ordered"].(ordered)
		writes, own := mainlib.Writes(r)
		if ix.Hooks.PressHere != nil && ix.Hooks.PressHere(r) {
			for i, kv := range o {
				if c, ok := kv[1].(*pagesread.Count); ok && kv[0] == "pagesNotRead" {
					o[i] = [2]any{kv[0], c.WithHow()}
				}
			}
		}
		if ix.App.FolderGateOn() && !administers(r) {
			// While folders' permissions apply, everyone else is told
			// whether it runs, is built, and when it last synced: no name,
			// count or error, but for how often they changed something themselves.
			brief := ordered{}
			for _, kv := range o {
				switch kv[0] {
				case "running", "indexed", "lastSweepAt", "sweepIntervalSec":
					brief = append(brief, kv)
				case "scan":
					brief = append(brief, [2]any{"scan", briefScan(kv[1])})
				}
			}
			// What they changed themselves, for their open pages.
			brief = append(brief, [2]any{"writes", own})
			return writeOK(w, brief.Map())
		}
		o = append(o, [2]any{"writes", writes})
		// Where the log is, for those who may read it.
		if !administers(r) {
			return writeOK(w, o.Map())
		}
		info := ix.Log.Info()
		logObj := ordered{}
		for _, k := range []string{"path", "bytes", "updatedAt"} {
			if v, ok := info[k]; ok {
				logObj = append(logObj, [2]any{k, v})
			}
		}
		for k, v := range info {
			if k != "path" && k != "bytes" && k != "updatedAt" {
				logObj = append(logObj, [2]any{k, v})
			}
		}
		logObj = append(logObj, [2]any{"reveal", canReveal && !ix.authEnabled()})
		o = append(o, [2]any{"log", logObj.Map()})
		return writeOK(w, o.Map())
	}))

	mux.HandleFunc("GET /api/index/extractors", wrap(func(w http.ResponseWriter, r *http.Request) error {
		if r.URL.Query().Get("fresh") == "1" {
			ForgetExtractors()
		}
		return writeOK(w, ix.report())
	}))

	mux.HandleFunc("POST /api/index/dir", writable(func(w http.ResponseWriter, r *http.Request, body map[string]any) error {
		rel := ""
		if v, ok := body["path"]; ok && v != nil {
			rel = jsString(v)
		}
		if rel == "" {
			return writeOK(w, map[string]string{"error": "path required"})
		}
		ms, err := ix.IndexDir(r.Context(), rel)
		if err != nil {
			return err
		}
		return writeOK(w, ordered{{"indexed", rel}, {"ms", ms}}.Map())
	}))

	// A person who may only add to the main library indexes what they
	// added: the upload that adds files in batches leaves them to one job.
	addable := func(h func(w http.ResponseWriter, r *http.Request, body map[string]any) error) http.HandlerFunc {
		return wrap(func(w http.ResponseWriter, r *http.Request) error {
			body := readBody(r)
			gate := ix.Hooks.RequireAddable
			if gate == nil {
				gate = ix.Hooks.RequireWritable
			}
			if err := gate(r, primaryOf(r, body)); err != nil {
				return err
			}
			return h(w, r, body)
		})
	}
	mux.HandleFunc("POST /api/index/job", addable(func(w http.ResponseWriter, r *http.Request, body map[string]any) error {
		// The job indexes the main library. Another library keeps its own
		// index, updated after each change through the Studio; running
		// this one for its path would index the main library's folder of
		// that name instead.
		if lib := primaryOf(r, body); lib != "" && lib != "kb" {
			return apierr.New(409, "%s keeps its own index, which the Studio updates after each change: there is no index job to start for it.", lib)
		}
		rel := ""
		if v, ok := body["path"]; ok && v != nil {
			rel = jsString(v)
		}
		j, err := ix.Enqueue(strings.Trim(rel, "/"))
		if err != nil {
			return err
		}
		return writeOK(w, j)
	}))

	// A job of Node's: with Node beside, library builds are Node's (the
	// libraries track serves them in Go only Node-free), so their job ids
	// are answered there.
	nodeJob := func(w http.ResponseWriter, r *http.Request) bool {
		id := jobID(r)
		if ix.App.NodeFree() || id < 0 || id >= NodeJobIDs {
			return false
		}
		ix.App.Node().ServeHTTP(w, app.HandOff(r, "an index job of Node's"))
		return true
	}
	getJob := wrap(func(w http.ResponseWriter, r *http.Request) error {
		j, ok := ix.Job(jobID(r))
		if ok && !allowed(r, j) {
			return notFound(w)
		}
		if !ok {
			if nodeJob(w, r) {
				return nil
			}
			if ix.EarlierJob(jobID(r)) {
				// The Studio restarted since the job began: its jobs are
				// kept only in memory. A folder pass cut off then writes no
				// sync record, so the background sync takes it up, where it
				// runs (synced); elsewhere only Sync now does.
				apierr.JSON(w, 404, map[string]any{"error": "no such job", "restarted": true, "synced": ix.SyncsByItself()})
				return nil
			}
			return notFound(w)
		}
		return writeOK(w, j)
	})
	mux.HandleFunc("GET /api/index/job/{id}", getJob)

	mux.HandleFunc("POST /api/index/job/{id}/cancel", writable(func(w http.ResponseWriter, r *http.Request, _ map[string]any) error {
		if j, ok := ix.Job(jobID(r)); ok && !allowed(r, j) {
			return notFound(w)
		}
		j, ok := ix.Cancel(jobID(r))
		if !ok {
			if nodeJob(w, r) {
				return nil
			}
			return notFound(w)
		}
		return writeOK(w, j)
	}))

	mux.HandleFunc("POST /api/index/cancel", writable(func(w http.ResponseWriter, r *http.Request, _ map[string]any) error {
		return writeOK(w, map[string]int{"stopped": ix.CancelAll()})
	}))

	mux.HandleFunc("POST /api/index/build", managed(func(w http.ResponseWriter, r *http.Request, _ map[string]any) error {
		j, err := ix.StartBuild()
		if err != nil {
			return err
		}
		return writeOK(w, j)
	}))

	mux.HandleFunc("POST /api/reindex", managed(func(w http.ResponseWriter, r *http.Request, _ map[string]any) error {
		j, err := ix.StartBuild()
		if err != nil {
			return err
		}
		return writeOK(w, ordered{{"started", true}, {"job", j}}.Map())
	}))

	mux.HandleFunc("DELETE /api/index", wrap(func(w http.ResponseWriter, r *http.Request) error {
		if err := ix.requireSingleUser("Deleting the index"); err != nil {
			return err
		}
		body := readBody(r)
		if err := ix.Hooks.RequireWritable(r, primaryOf(r, body)); err != nil {
			return err
		}
		if err := ix.requireAdmin(r); err != nil {
			return err
		}
		if r.URL.Query().Get("confirm") != "1" {
			return apierr.New(400, "add ?confirm=1: this deletes the index (the files stay)")
		}
		j, err := ix.StartDelete()
		if err != nil {
			return err
		}
		return writeOK(w, j)
	}))

	mux.HandleFunc("POST /api/index/sweep", writable(func(w http.ResponseWriter, r *http.Request, _ map[string]any) error {
		if err := ix.refusesIndexWork(); err != nil {
			return err
		}
		changed := ix.Sweep(r.Context(), func(m string) { log.Info(m) })
		return writeOK(w, map[string][]string{"changed": changed})
	}))

	mux.HandleFunc("GET /api/index/log", wrap(func(w http.ResponseWriter, r *http.Request) error {
		if !administers(r) {
			return apierr.New(403, "%s", mainlib.IndexLog)
		}
		q := r.URL.Query()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if q.Get("full") == "1" {
			b, _ := os.ReadFile(ix.Log.File)
			w.Write(b)
			return nil
		}
		n := 400
		if f := jsNum(q.Get("lines")); !math.IsNaN(f) && f != 0 {
			n = int(f)
		}
		n = min(max(n, 1), 5000)
		w.Write([]byte(ix.Log.Tail(n)))
		return nil
	}))

	mux.HandleFunc("POST /api/index/log/reveal", wrap(func(w http.ResponseWriter, r *http.Request) error {
		if err := ix.requireSingleUser("Opening the log"); err != nil {
			return err
		}
		if !canReveal {
			return apierr.New(409, "open %s on the machine the Studio runs on", ix.Log.File)
		}
		if !exists(ix.Log.File) {
			return apierr.New(404, "nothing has been logged yet")
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		if err := revealFile(ctx, ix.Log.File); err != nil {
			return err
		}
		return writeOK(w, map[string]string{"opened": ix.Log.File})
	}))

	mux.HandleFunc("GET /api/index/settings", wrap(func(w http.ResponseWriter, r *http.Request) error {
		launcher := app.LauncherConfigFile() != ""
		saved := ""
		if launcher {
			saved = app.ReadLauncherSettings()["STUDIO_INDEX_DIR"]
		}
		aiOn, vm := false, ""
		if ix.App.Settings != nil {
			eff := ix.App.Settings.Effective()
			aiOn, vm = eff.AiEnabled, eff.VisionModel
		}
		out := ordered{
			{"settings", ix.Settings.Get("kb")},
			{"defaults", Defaults()},
			{"single", !ix.authEnabled()},
			{"cpus", CPUCount()},
			{"threads", ix.Settings.Threads("kb")},
			{"readers", ix.report()},
			{"ai", ordered{{"enabled", aiOn}, {"visionModel", vm}}.Map()},
			{"embed", embedendpoint.Of(ix.P.IndexBase).Summary()},
			{"location", ordered{
				{"current", ix.P.IndexDir}, {"default", ix.P.IndexBase}, {"folder", ix.P.KBRoot},
				{"canChange", !ix.authEnabled() && launcher}, {"saved", saved},
				// Under home on a cloud cluster, which can lose it.
				{"cloudHome", cloudhome.StudioNote(ix.P.IndexBase, ix.P.KBRoot)},
			}.Map()},
		}
		// unread: a file of what is indexed that cannot be read, so the
		// settings shown are the defaults, a save is refused, and nothing
		// is indexed until it can be read (unread.go).
		if err := ix.UnreadFiles(); err != nil {
			out = append(out, ordered{{"unread", UnreadWait(err)}}...)
		}
		return writeOK(w, out.Map())
	}))

	mux.HandleFunc("PUT /api/index/settings", wrap(func(w http.ResponseWriter, r *http.Request) error {
		// How the main library is indexed is its administrators' to set.
		if kb.MainAdmin != nil {
			if ok, _ := kb.MainAdmin(r); !ok {
				return apierr.New(403, "%s", mainlib.Settings)
			}
		}
		body := readBody(r)
		s, err := ix.Settings.Save("kb", body)
		if err != nil {
			return err
		}
		ForgetExtractors()
		for _, k := range []string{"depth", "documents", "ocr", "meaning", "embeddings", "meaningSpeed", "embedModel"} {
			if _, ok := body[k]; ok {
				ix.RequestSweep(2 * time.Second)
				break
			}
		}
		// Built libraries follow the main folder's speed and endpoint
		// model (builtLibrarySettings), so a change of either syncs them.
		_, speed := body["meaningSpeed"]
		_, model := body["embedModel"]
		if speed || model {
			ix.Hooks.RequestAllLibrarySyncs()
		}
		return writeOK(w, ordered{{"settings", s}, {"threads", ix.Settings.Threads("kb")}, {"readers", ix.report()}}.Map())
	}))

	// The lists for all libraries of what is left out: the folders
	// gufi_dir2index passes over, and the file types not read. The main
	// folder's index uses them, and each library the Studio builds follows
	// them until its own lists are changed.
	skipAnswer := func(w http.ResponseWriter) error {
		out := ordered{{"dirs", ix.SkipDirs()}, {"types", ix.SkipTypes()}, {"default", skipfile.Default}}
		// unread: a list that cannot be read, whose place the defaults take
		// here and which a save does not write over.
		for _, f := range []string{ix.P.SkipFile, ix.P.SkipTypesFile} {
			if err := UnreadFile(f, nil); err != nil {
				out = append(out, ordered{{"unread", UnreadWait(err)}}...)
				break
			}
		}
		return writeOK(w, out.Map())
	}
	mux.HandleFunc("GET /api/index/skip", wrap(func(w http.ResponseWriter, r *http.Request) error {
		return skipAnswer(w)
	}))
	mux.HandleFunc("PUT /api/index/skip", wrap(func(w http.ResponseWriter, r *http.Request) error {
		if kb.MainAdmin != nil {
			if ok, _ := kb.MainAdmin(r); !ok {
				return apierr.New(403, "%s", mainlib.Settings)
			}
		}
		body := readBody(r)
		list := func(k string) ([]string, bool, error) {
			v, ok := body[k]
			if !ok {
				return nil, false, nil
			}
			l, ok := v.([]any)
			if !ok {
				return nil, true, apierr.New(400, "%s: a list of names", k)
			}
			out := make([]string, 0, len(l))
			for _, x := range l {
				s, ok := x.(string)
				if !ok {
					return nil, true, apierr.New(400, "%s: a list of names", k)
				}
				out = append(out, s)
			}
			return out, true, nil
		}
		dirs, hasDirs, err := list("dirs")
		if err != nil {
			return err
		}
		types, hasTypes, err := list("types")
		if err != nil {
			return err
		}
		if !hasDirs && !hasTypes {
			return apierr.New(400, "dirs or types: a list of names")
		}
		// A list that cannot be read is not written over: the page shows
		// the defaults for it (unread.go).
		if hasDirs {
			if err := UnreadSkip(ix.P.SkipFile); err != nil {
				return err
			}
		}
		if hasTypes {
			if err := UnreadSkip(ix.P.SkipTypesFile); err != nil {
				return err
			}
		}
		if hasDirs {
			if err := skipfile.Write(ix.P.SkipFile, skipfile.CleanDirs(dirs)); err != nil {
				return err
			}
		}
		if hasTypes {
			if err := skipfile.Write(ix.P.SkipTypesFile, skipfile.CleanTypes(types)); err != nil {
				return err
			}
		}
		// Applied at the next sync of the main folder and of each library
		// that follows the lists.
		ix.RequestSweep(2 * time.Second)
		ix.Hooks.RequestAllLibrarySyncs()
		return skipAnswer(w)
	}))

	ix.registerLinks(mux, wrap)
	ix.registerAccess(mux, wrap)
	if ix.library == "" {
		kb.LabelWithheld = ix.labelWithheld
		kb.LabelsChanged = ix.labelsChanged
	}

	mux.HandleFunc("POST /api/index/location", wrap(func(w http.ResponseWriter, r *http.Request) error {
		if err := ix.requireSingleUser("Moving the index"); err != nil {
			return err
		}
		if a := ix.savedAccess(); ix.unknown != "" || (a.On && ix.forHere(a)) {
			// Its tree has its own place then, and a copy would not keep the
			// access lists its folders have.
			return apierr.New(409, "The main library's index follows its folders' permissions, in a place of its own. Turn that off first.")
		}
		if app.LauncherConfigFile() == "" {
			return apierr.New(409, "Set STUDIO_INDEX_DIR in the Studio's environment and restart it.")
		}
		body := readBody(r)
		raw := ""
		if v, ok := body["path"]; ok && v != nil {
			raw = strings.TrimSpace(jsString(v))
		}
		target := ix.P.IndexBase
		if raw != "" {
			target = expandHome(raw)
		}
		if realPath(target) == realPath(ix.P.IndexDir) {
			return writeOK(w, ordered{{"moved", false}, {"restarting", false}, {"note", "The index is already kept there."}}.Map())
		}
		if st, err := os.Stat(target); err == nil && !st.IsDir() {
			return apierr.New(400, "%s is not a folder", target)
		}
		if err := os.MkdirAll(target, 0o755); err != nil || !writableDir(target) {
			return apierr.New(400, "%s is not writable", target)
		}
		if within(realPath(ix.P.KBRoot), realPath(target)) {
			return apierr.New(400, "%s is inside the folder being indexed; choose a place outside it", target)
		}
		if within(realPath(target), realPath(ix.P.KBRoot)) {
			return apierr.New(400, "%s contains the folder being indexed; choose a place outside it", target)
		}
		if ix.Running() {
			return apierr.New(409, "Indexing is running; stop it or wait for it to finish, then move the index.")
		}
		from := ix.P.IndexDir
		job, err := ix.StartOtherJob("move", "Moving the index to "+target, func(logf func(string)) error {
			for _, name := range []string{"gufi", "extract", "embed-cache.db", "folders", "indexed-root", "semantic-map"} {
				src := filepath.Join(from, name)
				if !exists(src) {
					continue
				}
				dst := filepath.Join(target, name)
				os.RemoveAll(dst)
				if err := os.Rename(src, dst); err != nil {
					if !isCrossDevice(err) {
						return err
					}
					if err := os.CopyFS(dst, os.DirFS(src)); err != nil {
						return err
					}
					os.RemoveAll(src)
				}
				logf(fmt.Sprintf("moved %s to %s", src, dst))
			}
			v := ""
			if raw != "" && realPath(target) != realPath(ix.P.IndexBase) {
				v = target
			}
			return app.SaveLauncherSetting("STUDIO_INDEX_DIR", v)
		})
		if err != nil {
			return err
		}
		go func() {
			until := time.Now().Add(6 * time.Hour)
			for time.Now().Before(until) {
				j, ok := ix.Job(job.ID)
				if !ok || (j.State != "queued" && j.State != "running") {
					break
				}
				time.Sleep(500 * time.Millisecond)
			}
			if j, ok := ix.Job(job.ID); ok && j.State == "done" {
				ix.App.RequestRestart(0)
			}
		}()
		if app.CanRestart() {
			return writeOK(w, ordered{{"moved", true}, {"restarting", true}, {"job", job}}.Map())
		}
		return writeOK(w, ordered{{"moved", true}, {"restarting", false}, {"job", job}, {"note", "Restart the Studio to use the index there."}}.Map())
	}))

	// Snapshots are the main library's history: only its administrators
	// take, prune or delete one.
	// Each change to the main library is kept for History, with who made it.
	mainlib.Record = ix.History.RecordChange
	ix.History.register(mux, wrap, func(r *http.Request) error {
		if err := ix.Hooks.RequireWritable(r, "kb"); err != nil {
			return err
		}
		return ix.requireAdmin(r)
	})
}

// requireAdmin refuses a person who does not administer the Studio
// (kb.MainAdmin) what is the administrators' to do to the main index.
func (ix *Indexer) requireAdmin(r *http.Request) error {
	if !administers(r) {
		return apierr.New(403, "%s", mainlib.Index)
	}
	return nil
}

func administers(r *http.Request) bool {
	if kb.MainAdmin == nil {
		return true
	}
	ok, _ := kb.MainAdmin(r)
	return ok
}

func writableDir(p string) bool {
	f, err := os.CreateTemp(p, ".studio-write-*")
	if err != nil {
		return false
	}
	name := f.Name()
	f.Close()
	os.Remove(name)
	return true
}

// RegisterMemory is the Studio's memory limit's routes, served whichever
// of Go and Node indexes: what the limit is and where it came from, what
// the Studio holds now and what was stopped for it. Its administrators
// change it here, at once, unless the deployment locked it
// (memlimit.LockEnv).
func RegisterMemory(mux *http.ServeMux, a *app.App) {
	wrap := func(h func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
		return apierr.Handler(a.Log, h)
	}
	// Anyone sees the limit and what the Studio holds; what was stopped
	// (programs and their sizes) and changing it are for its
	// administrators.
	memoryAnswer := func(w http.ResponseWriter, r *http.Request) error {
		admin, _ := mainlib.AdminRequest(a, r)
		info := memlimit.Current()
		stops := []memlimit.Stop{}
		if admin {
			stops = memlimit.Stops()
		}
		return writeOK(w, ordered{
			{"limit", info}, {"used", memlimit.Used()}, {"stops", stops},
			{"governed", runtime.GOOS == "linux"}, {"canChange", admin && !info.Locked},
			{"floor", memlimit.Floor()},
		}.Map())
	}
	mux.HandleFunc("GET /api/memory", wrap(func(w http.ResponseWriter, r *http.Request) error {
		return memoryAnswer(w, r)
	}))
	mux.HandleFunc("PUT /api/memory", wrap(func(w http.ResponseWriter, r *http.Request) error {
		if ok, _ := mainlib.AdminRequest(a, r); !ok {
			return apierr.New(403, "%s", mainlib.Settings)
		}
		v, ok := readBody(r)["limit"].(string)
		if !ok {
			return apierr.New(400, "limit: a share (50%%), an amount (6G), off, or empty for the deployment's")
		}
		if err := memlimit.Set(v); err != nil {
			return apierr.New(400, "%s", err.Error())
		}
		return memoryAnswer(w, r)
	}))
}

// briefScan is the look for changes as the brief status gives it: null
// when none runs, and one with no count or time while it does.
func briefScan(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case bool:
		if !x {
			return nil
		}
	case *sweepScan:
		if x == nil {
			return nil
		}
	}
	return map[string]any{"folders": nil, "since": nil}
}
