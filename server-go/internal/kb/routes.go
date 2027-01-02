package kb

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"io"
	"math"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/links"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// Module is the files track's state: one per server.
type Module struct {
	A        *app.App
	Roots    Roots
	Libs     *Libraries
	Previews *Previews
	Office   *Office
	Grid     *Grid
	Files    *Files
	Tags     *Tags
	Jobs     *Jobs
	// Fetch is the client /api/kb/upload-url fetches with.
	Fetch *http.Client
	// sel holds selections listed for a download (selectionzip.go).
	sel selections

	// Links is the IDs Copy link gives, and Audit who made and opened them.
	Links *links.Store
	Audit *links.Audit

	stats statsCache
	up    uploads
	// wr is the writes under way, which the stop waits for (stopwrites.go).
	wr writes

	// own is which AGENTS.md files of spaces are the Studio's (ownInSpace).
	ownMu sync.Mutex
	own   map[string]bool
}

// forgetting drops the module's counts whenever the index changes.
type forgetting struct {
	Indexer
	m *Module
}

func (f forgetting) IndexDir(ctx context.Context, rel string) (int64, error) {
	defer f.m.stats.forget()
	return f.Indexer.IndexDir(ctx, rel)
}
func (f forgetting) IndexRootDB(ctx context.Context) (int64, error) {
	defer f.m.stats.forget()
	return f.Indexer.IndexRootDB(ctx)
}
func (f forgetting) Changed(ctx context.Context, what ...string) {
	f.m.stats.forget()
	f.Indexer.Changed(ctx, what...)
}

// New is the module for a.
func New(a *app.App) *Module {
	roots := RootsFrom(a.Cfg)
	m := &Module{A: a, Roots: roots, Office: &Office{}, Grid: &Grid{}, Jobs: &Jobs{}, Fetch: &http.Client{}}
	ix := forgetting{ProviderIndexer{A: a}, m}
	// Any change to the index drops the counts Stats shows, including one
	// not made through this module, such as a sweep's.
	changed := a.Providers.Changed
	a.Providers.Changed = func(ctx context.Context, what ...string) {
		if slices.Contains(what, "dbList") {
			m.stats.forget()
		}
		if changed != nil {
			changed(ctx, what...)
		}
	}
	m.Libs = &Libraries{Roots: roots, Pinned: os.Getenv("STUDIO_LIBRARIES"), AuthEnabled: a.Cfg.AuthEnabled(),
		Label: func() string { return a.Settings.Effective().KbLabel }}
	m.Previews = &Previews{Roots: roots}
	m.Links, m.Audit = links.New(roots.IndexBase), links.NewAudit(roots.IndexBase)
	m.Links.Warn = func(msg string, args ...any) { a.Log.Warn(msg, args...) }
	m.Files = &Files{Roots: roots, Previews: m.Previews, Indexer: followingIndexer{ix}, Links: m.Links, FoldersOn: a.FolderGateOn}
	LocalFiles = localFiles{m}
	m.lookups()
	runner := a.Gufi
	if runner == nil {
		runner = gufi.NewRunner(gufi.NewLocal(a.Cfg.GufiBin), a.Log, gufi.OptionsFrom(a.Cfg.Gufi))
	}
	m.Tags = &Tags{Roots: roots, Overlay: &Overlay{Roots: roots}, Library: &LibraryLabels{Roots: roots},
		Runner: runner, Indexer: ix, GufiAvailable: a.Cfg.GufiAvailable, FoldersOn: a.FolderGateOn}
	return m
}

// Default is the module Register made, for other packages of the server
// (search's label annotations, the index's overlay re-apply).
var Default *Module

// Register registers the KB file, upload and label routes on mux, sets the
// ApplyLabels provider, and the label overlay's recovery at start.
func Register(mux *http.ServeMux, a *app.App) {
	m := New(a)
	Default = m
	m.Routes(mux)
	a.Providers.ApplyLabels = func(ctx context.Context, _ *http.Request, paths, add, remove []string) error {
		_, err := m.Tags.Apply(ctx, paths, add, remove)
		return err
	}
	a.AddBusyAs("a file move, delete or indexing in a library", m.Jobs.Running)
	a.AddBusyAs("an upload", m.up.active)
	a.OnStopWait("files: end uploads", func() int { m.cutUploads(); return 0 }, m.waitUploads)
	a.OnStopWait("files: writes under way", m.wr.stop, m.waitWrites)
	a.OnIndexWork("files: clear ended uploads", func(context.Context) { m.clearUploads() })
	a.OnIndexWork("files: clear cut copies", func(context.Context) { m.clearCopies() })
	// An empty overlay beside an index that still carries labels is a lost
	// overlay; recover once the index is up. With Node behind the Go
	// server, Node's own timer does it (tags.ts).
	a.OnStart("files: label overlay recovery", func(ctx context.Context) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(20 * time.Second):
		}
		if a.NodeFree() && m.Tags.Overlay.Empty() {
			m.recoverOverlay(ctx)
		}
	})
}

// recoverOverlay fills an empty overlay from the index's labels, and says so:
// as a warning where the file was there before (Overlay.Lost), else as the
// first run it is.
func (m *Module) recoverOverlay(ctx context.Context) {
	lost := m.Tags.Overlay.Lost()
	n := m.Tags.Recover(ctx)
	switch {
	case n == 0:
	case lost != "":
		m.A.Log.Warn("the label file "+lost+"; labels taken from the index", "file", m.Tags.Overlay.file(), "labels", n)
	default:
		m.A.Log.Info("labels noted from the index in the label file", "labels", n)
	}
}

// Routes registers the handlers.
func (m *Module) Routes(mux *http.ServeMux) {
	h := func(pattern string, fn func(w http.ResponseWriter, r *http.Request) error) {
		mux.Handle(pattern, apierr.Handler(m.A.Log, fn))
	}
	h("GET /api/kb/tree", m.tree)
	h("GET /api/kb/file", m.file)
	h("GET /api/pages/read", m.pagesRead)
	h("POST /api/pages/read", m.pagesRead)
	h("DELETE /api/pages/read", m.pagesRead)
	h("GET /api/kb/stat", m.stat)
	h("GET /api/kb/text", m.openText)
	h("PUT /api/kb/text", m.writing("saved", m.saveText))
	h("GET /api/kb/download", m.download)
	h("POST /api/kb/download-items", m.downloadItems)
	h("GET /api/kb/download-items/{id}", m.downloadSelection)
	h("GET /api/kb/raw", m.raw)
	h("GET /api/kb/html", m.html)
	h("GET /api/kb/pdf", m.pdf)
	h("GET /api/kb/pdf-info", m.pdfInfo)
	h("GET /api/kb/pdf-page", m.pdfPage)
	h("GET /api/kb/which", m.which)
	h("GET /api/kb/office-preview", m.officePreview)
	h("GET /api/kb/sheet", m.sheetGrid)
	h("GET /api/kb/office-media", m.officeMedia)
	h("GET /api/kb/dirs", m.dirs)
	h("GET /api/kb/stats", m.statsRoute)
	h("POST /api/kb/move", m.writing("moved", m.spaceAware("move", m.move)))
	h("POST /api/kb/copy", m.writing("copied", added(m.spaceAware("copy", m.copy))))
	h("POST /api/kb/rename", m.writing("renamed", m.spaceAware("rename", m.rename)))
	h("POST /api/kb/delete", m.writing("deleted", m.spaceAware("delete", m.bulkDelete)))
	h("DELETE /api/kb/dir", m.writing("deleted", m.spaceAware("dir", m.deleteDir)))
	h("DELETE /api/kb/file", m.writing("deleted", m.spaceAware("file", m.deleteFile)))
	h("POST /api/kb/mkdir", m.writing("made", m.spaceAware("mkdir", m.mkdir)))
	h("POST /api/kb/upload", m.writing("added", added(m.spaceAware("upload", m.upload))))
	h("POST /api/kb/upload-parts", m.writing("added", m.startParts))
	h("PUT /api/kb/upload-parts/{id}/{n}", m.putPart)
	h("POST /api/kb/upload-parts/{id}/finish", m.writing("added", added(m.finishParts)))
	h("DELETE /api/kb/upload-parts/{id}", m.dropParts)
	h("POST /api/kb/upload-url", m.writing("added", added(m.spaceAware("upload-url", m.uploadURL))))
	h("GET /api/tags", m.vocabulary)
	h("GET /api/kb/tags", m.getTags)
	h("POST /api/kb/tags", m.writing("labelled", m.postTags))
	h("POST /api/kb/tags/recover", m.recoverTags)
	h("GET /api/jobs/{id}", m.job)
	h("POST /api/links", m.makeLink)
	h("GET /api/links/{id}", m.openLink)
}

/* ---- requests ---- */

// errToNode is a request this module leaves to Node: a library only Node
// reaches (a viewer's own on a cluster, one read through another host).
type errToNode struct{ why string }

func (e errToNode) Error() string { return "to node: " + e.why }

// toNode passes the request on to Node, logging why.
func (m *Module) toNode(w http.ResponseWriter, r *http.Request, why string) error {
	m.A.Log.Info("files: to node", "path", r.URL.Path, "why", why)
	// A deliberate hand-off, marked so the proxy tells Node (and the
	// front harness's strict mode) it was meant. Node-free, it is a 501.
	m.A.Node().ServeHTTP(w, app.HandOff(r, why))
	return nil
}

// handled wraps a handler body: an errToNode goes to Node.
func (m *Module) handled(w http.ResponseWriter, r *http.Request, err error) error {
	var tn errToNode
	if errors.As(err, &tn) {
		return m.toNode(w, r, tn.why)
	}
	return err
}

// q is a query value as Fastify gives it: a repeated key joined by commas
// (String of the array).
func q(r *http.Request, k string) (string, bool) {
	v, ok := r.URL.Query()[k]
	if !ok {
		return "", false
	}
	return strings.Join(v, ","), true
}

func qs(r *http.Request, k string) string { v, _ := q(r, k); return v }

// body is the request's JSON body as Fastify parses it. A body that does
// not parse is a 500, as Fastify's parser error is under the Studio's error
// handler; no body is present false.
type body struct {
	m       map[string]any
	present bool
}

func readBody(r *http.Request) (body, error) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20+1))
	if err != nil {
		return body{}, err
	}
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if len(raw) == 0 && ct == "" {
		return body{}, nil
	}
	if len(raw) > 1<<20 {
		return body{}, errors.New("request body is too large")
	}
	if ct == "application/json" || strings.HasSuffix(ct, "+json") {
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			return body{}, fmt.Errorf("body is not valid JSON: %w", err)
		}
		m, _ := v.(map[string]any)
		if m == nil {
			m = map[string]any{}
		}
		return body{m: m, present: true}, nil
	}
	// Text: a string body, whose fields are all undefined.
	return body{m: map[string]any{}, present: true}, nil
}

// need is a body that a handler reads fields of: none is a TypeError in
// Node, a 500.
func (b body) need() error {
	if !b.present {
		return errors.New("the request has no body")
	}
	return nil
}

func (b body) str(k string) (string, bool) {
	v, ok := b.m[k]
	if !ok || v == nil {
		return "", false
	}
	return jsString(v), true
}

func (b body) list(k string) []string {
	arr, _ := b.m[k].([]any)
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		out = append(out, jsString(x))
	}
	return out
}

func (b body) truthy(k string) bool {
	switch v := b.m[k].(type) {
	case nil:
		return false
	case bool:
		return v
	case float64:
		return v != 0
	case string:
		return v != ""
	}
	return true
}

// libraryParam is ?library=, else the body's library.
func libraryParam(r *http.Request, b body) (string, bool) {
	if v, ok := q(r, "library"); ok {
		return v, true
	}
	if v, ok := b.str("library"); ok {
		return v, true
	}
	return "", false
}

// source is sourceOf: a library's files on this host.
func (m *Module) source(lib Library) (string, error) {
	if lib.SourceRoot == "" {
		return "", Error(409, "%s has no files on this host; it can be searched and described but not opened", lib.Label)
	}
	return lib.SourceRoot, nil
}

func inAll(r *http.Request) bool { return strings.ToLower(qs(r, "library")) == All }

// others are listLibraries(label, viewer) without the main one, for the
// label vocabulary. The viewer's own libraries on other systems come after this host's, so
// labels the Studio keeps for them are counted too.
func (m *Module) others(r *http.Request) ([]Library, error) {
	all, err := m.allLibs(r)
	if err != nil {
		return nil, err
	}
	out := m.Libs.List()[1:]
	seen := map[string]bool{PrimaryID: true}
	for _, l := range out {
		seen[l.ID] = true
	}
	for _, l := range all {
		if !seen[l.ID] {
			seen[l.ID] = true
			out = append(out, l)
		}
	}
	return out, nil
}

// splitAll takes "<library id>/<path>" apart, as the combined tree's paths are.
func (m *Module) splitAll(r *http.Request, rel string) (Library, string, error) {
	libs, err := m.allLibs(r)
	if err != nil {
		return Library{}, "", err
	}
	parts := strings.Split(strings.TrimLeft(rel, "/"), "/")
	for _, l := range libs {
		if l.ID == parts[0] {
			return l, strings.Join(parts[1:], "/"), nil
		}
	}
	return Library{}, "", Error(404, "no library named %s", parts[0])
}

/* ---- listings and contents ---- */

func (m *Module) tree(w http.ResponseWriter, r *http.Request) error {
	return m.handled(w, r, m.treeBody(w, r))
}

func (m *Module) treeBody(w http.ResponseWriter, r *http.Request) error {
	rel := qs(r, "path")
	showHidden := qs(r, "hidden") == "1"
	if inAll(r) {
		libs, err := m.allLibs(r)
		if err != nil {
			return err
		}
		if trimSlashes(rel) == "" {
			entries := []Entry{}
			for _, l := range libs {
				name := l.Label
				if l.Site != "" {
					name = l.Label + " (on " + remote.ShortName(cmp.Or(l.SSHSite, l.Site)) + ")"
				}
				entries = append(entries, Entry{Name: name, Path: l.ID, Type: "dir", Kind: "dir"})
			}
			writeJSON(w, 200, O("path", "", "entries", entries))
			return nil
		}
		lib, sub, err := m.splitAll(r, rel)
		if err != nil {
			return err
		}
		labeled := []Entry{}
		if lib.Site != "" || lib.Bucket {
			list, err := m.remoteTree(r, lib, sub, showHidden)
			if err != nil {
				return err
			}
			labeled = list
		} else if lib.SourceRoot != "" {
			list, err := ListDir(sub, lib.SourceRoot, showHidden)
			if err != nil {
				return err
			}
			labeled = m.withLocalLabels(lib, lib.SourceRoot, list)
		}
		for i := range labeled {
			labeled[i].Path = lib.ID + "/" + labeled[i].Path
		}
		writeJSON(w, 200, O("path", rel, "entries", labeled))
		return nil
	}
	lib, err := m.lib(r, body{})
	if err != nil {
		return err
	}
	// A user's library on another system lists from its index there, and
	// a bucket library from its index here.
	if lib.Site != "" || lib.Bucket {
		list, err := m.remoteTree(r, lib, rel, showHidden)
		if err != nil {
			return err
		}
		writeJSON(w, 200, O("path", rel, "entries", list))
		return nil
	}
	root, err := m.source(lib)
	if err != nil {
		return err
	}
	list, err := ListDir(rel, root, showHidden)
	if err != nil {
		return err
	}
	writeJSON(w, 200, O("path", rel, "entries", m.withLocalLabels(lib, root, list)))
	return nil
}

// withLocalLabels gives a listing each entry's own labels from its xattr
// (or the overlay), so a label just applied shows without the index, and
// for a library other than the main one the labels the Studio keeps.
func (m *Module) withLocalLabels(lib Library, root string, entries []Entry) []Entry {
	abs := make([]string, len(entries))
	for i, e := range entries {
		abs[i], _ = Resolve(e.Path, root)
	}
	tagged := m.Tags.ReadBatch(abs)
	for i := range entries {
		if t := tagged[abs[i]]; len(t) > 0 {
			entries[i].Tags = t
		}
	}
	if !lib.Primary {
		kept := m.Tags.Library.Map(lib.StateKey())
		for i := range entries {
			if k := kept[entries[i].Path]; len(k) > 0 {
				entries[i].Tags = uniq(append(append([]string{}, entries[i].Tags...), k...))
			}
		}
	}
	return entries
}

func (m *Module) file(w http.ResponseWriter, r *http.Request) error {
	rel := qs(r, "path")
	if inAll(r) {
		lib, sub, err := m.splitAll(r, rel)
		if err != nil {
			return err
		}
		if lib.Elsewhere() {
			out, err := m.remoteFile(r, lib, sub)
			if err != nil {
				return err
			}
			writeJSON(w, 200, out.Set("path", rel))
			return nil
		}
		if lib.SourceRoot == "" {
			return Error(409, "%s has no files on this host; it can be searched and described but not opened", lib.Label)
		}
		out, err := ReadFileContent(sub, lib.SourceRoot, m.cacheRoot(lib))
		if err != nil {
			return err
		}
		if note := localIndexNote(lib, sub, out); note != nil {
			out.Set("index", note)
		}
		writeJSON(w, 200, out.Set("path", rel))
		return nil
	}
	lib, err := m.lib(r, body{})
	if err != nil {
		return err
	}
	if lib.Elsewhere() {
		out, err := m.remoteFile(r, lib, rel)
		if err != nil {
			return err
		}
		writeJSON(w, 200, out)
		return nil
	}
	root, err := m.source(lib)
	if err != nil {
		return err
	}
	out, err := ReadFileContent(rel, root, m.cacheRoot(lib))
	if err != nil {
		return err
	}
	if note := localIndexNote(lib, rel, out); note != nil {
		out.Set("index", note)
	}
	writeJSON(w, 200, out)
	return nil
}

func (m *Module) cacheRoot(lib Library) string {
	if lib.CacheRoot != "" {
		return lib.CacheRoot
	}
	return m.Roots.ExtractCache()
}

// contentDisposition is attachment; filename="<name>" for an ASCII name, as
// Node writes it. Node cannot send a name outside Latin-1 (it answers 500)
// and sends Latin-1 as raw bytes; here such a name is sent with its UTF-8
// form in filename* (RFC 6266) and an ASCII stand-in in filename.
func contentDisposition(name string) string {
	name = strings.ReplaceAll(name, `"`, "")
	ascii := true
	for i := 0; i < len(name); i++ {
		if name[i] >= 0x80 || name[i] < 0x20 {
			ascii = false
			break
		}
	}
	if ascii {
		return `attachment; filename="` + name + `"`
	}
	var fallback, enc strings.Builder
	for _, r := range name {
		if r >= 0x20 && r < 0x7f {
			fallback.WriteRune(r)
		} else {
			fallback.WriteByte('_')
		}
	}
	for _, c := range []byte(name) {
		if c >= 0x80 || c < 0x20 || strings.IndexByte(" \"%'()*,/:;<=>?@[\\]{}", c) >= 0 {
			fmt.Fprintf(&enc, "%%%02X", c)
		} else {
			enc.WriteByte(c)
		}
	}
	return `attachment; filename="` + fallback.String() + `"; filename*=UTF-8''` + enc.String()
}

// sendFile streams a file as Node's reply.send(createReadStream) does: the
// whole file with a 200 (no ranges). A file that is no longer there is a
// 404 and a directory a 400, where Node answered a 500; any other file
// that cannot be opened is a 500 with the headers already set left off.
func sendFile(w http.ResponseWriter, abs string, headers map[string]string) error {
	f, err := os.Open(abs)
	if err != nil {
		return notFound(err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return notFound(err)
	}
	if st.IsDir() {
		return Error(400, "path is a directory")
	}
	for k, v := range headers {
		w.Header().Set(k, v)
	}
	w.Header().Set("Content-Length", strconv.FormatInt(st.Size(), 10))
	w.WriteHeader(200)
	io.Copy(w, f)
	return nil
}

func (m *Module) download(w http.ResponseWriter, r *http.Request) error {
	rel := qs(r, "path")
	var lib Library
	sub := rel
	var err error
	if inAll(r) {
		if lib, sub, err = m.splitAll(r, rel); err != nil {
			return err
		}
	} else if lib, err = m.lib(r, body{}); err != nil {
		return err
	}
	if lib.Elsewhere() {
		if LibraryResolver == nil {
			return Error(409, "%s has no files on this host", lib.Label)
		}
		// A folder, which the Library names with folder=1, comes down as a
		// zip of its files, each read as a download of it is.
		if qs(r, "folder") == "1" {
			name := zipName(lib, sub)
			files, err := m.remoteFolderFiles(r, lib, sub, name)
			if err != nil {
				return err
			}
			return m.zipOrSize(w, r, lib, name, files)
		}
		name, data, err := LibraryResolver.Download(r, lib, sub)
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", MimeFor(name))
		w.Header().Set("Content-Disposition", `attachment; filename="`+strings.ReplaceAll(name, `"`, "")+`"`)
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(200)
		w.Write(data)
		return nil
	}
	root := lib.SourceRoot
	if inAll(r) {
		if root == "" {
			return Error(409, "%s has no files on this host", lib.Label)
		}
	} else if root, err = m.source(lib); err != nil {
		return err
	}
	abs, err := Resolve(sub, root)
	if err != nil {
		return err
	}
	// A folder comes down as a zip when the Library names it a folder;
	// otherwise a folder is not a file to download.
	if st, err := os.Lstat(abs); err == nil && st.IsDir() && qs(r, "folder") == "1" {
		name := zipName(lib, sub)
		files, err := localFolderFiles(root, abs, name)
		if err != nil {
			return err
		}
		return m.zipOrSize(w, r, lib, name, files)
	}
	f, err := reach.Open(root, abs)
	if err != nil {
		return notFound(err)
	}
	defer f.Close()
	return sendFile(w, f.Path(), map[string]string{"Content-Type": MimeFor(abs), "Content-Disposition": contentDisposition(filepath.Base(abs))})
}

// Source is the file a viewing route shows, held open: what is drawn is
// the file that was judged (internal/reach), whatever is put at its path
// since.
type Source struct {
	Lib Library
	// Rel is its path in the library, and Abs on this host: what it is
	// called, and what is kept of it is kept by.
	Rel, Abs string
	*reach.File
}

// openSource opens the file at abs of the library whose folder is root.
func openSource(lib Library, rel, abs, root string) (*Source, error) {
	// A file open in the viewer may be renamed or deleted under it: the
	// routes that draw it answer 404 then, which the viewer shows as a
	// moved or deleted file, not a fault.
	f, err := reach.Open(root, abs)
	if err != nil {
		return nil, notFound(err)
	}
	st, err := f.Stat()
	if err == nil && st.IsDir() {
		err = Error(400, "path is a directory")
	}
	if err != nil {
		f.Close()
		return nil, notFound(err)
	}
	return &Source{lib, rel, abs, f}, nil
}

// MainSource is the file at rel in the main library, whose folder is root.
func MainSource(rel, root string) (*Source, error) {
	abs, err := Resolve(rel, root)
	if err != nil {
		return nil, err
	}
	return openSource(Library{Primary: true}, InRoot(abs, root, rel), abs, root)
}

// sourceFile is the file a viewing route names in the library asked for.
func (m *Module) sourceFile(r *http.Request) (*Source, error) {
	lib, err := m.lib(r, body{})
	if err != nil {
		return nil, err
	}
	root, err := m.source(lib)
	if err != nil {
		return nil, err
	}
	rel := qs(r, "path")
	abs, err := Resolve(rel, root)
	if err != nil {
		return nil, err
	}
	// What is kept of the file is kept by its path as resolved, whatever
	// way the request wrote it.
	return openSource(lib, InRoot(abs, root, rel), abs, root)
}

// SourceFile is the file on this host that a request's library and path
// name, for routes outside this package (the 3D model preview).
func (m *Module) SourceFile(r *http.Request) (*Source, error) { return m.previewSource(r, true) }

// Key names what is kept of the file's library: "" for the main library,
// and its StateKey for another.
func (s *Source) Key() string { return renderingsOf(s.Lib) }

func (m *Module) raw(w http.ResponseWriter, r *http.Request) error {
	src, err := m.previewSource(r, true)
	if err != nil {
		return m.handled(w, r, err)
	}
	defer src.Close()
	return sendFile(w, src.Path(), rawHeaders(MimeFor(src.Abs)))
}

// rawHeaders serves a library file inline as its own type, never sniffed.
// A file that a browser runs when opened as a page (HTML, SVG) gets a
// sandbox with no scripts, so a script in a library, uploaded or written
// file never runs on the Studio's origin with the user's session. The
// header binds only a page: as an <img>, or fetched for pdf.js, a file
// shows as before. /api/kb/html is the route that runs a page's scripts,
// in a sandbox of its own.
func rawHeaders(mime string) map[string]string {
	h := map[string]string{"Content-Type": mime, "Content-Disposition": "inline", "X-Content-Type-Options": "nosniff"}
	if activeMIME(mime) {
		h["Content-Security-Policy"] = "sandbox; default-src 'none'; style-src 'unsafe-inline'; img-src data:"
	}
	return h
}

func activeMIME(mime string) bool {
	t := strings.ToLower(strings.TrimSpace(strings.SplitN(mime, ";", 2)[0]))
	return t == "text/html" || t == "image/svg+xml" || t == "application/xhtml+xml" || strings.HasSuffix(t, "/xml")
}

var htmlFile = func(p string) bool {
	low := strings.ToLower(p)
	return strings.HasSuffix(low, ".html") || strings.HasSuffix(low, ".htm")
}

// htmlCSP is the sandbox corpus HTML runs in: inline script and style
// run, nothing loads, and the page has no origin. Modals are allowed so
// a page's own print button (and print=1) can open the print dialog.
const htmlCSP = "sandbox allow-scripts allow-modals; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:"

// printScript opens the print dialog once the page has drawn, for the
// viewer's Print button (?print=1), which opens the page in a tab of its
// own: a page framed in the Studio cannot be printed by the Studio, as
// the sandbox gives it no origin.
const printScript = "\n<script>addEventListener('load',function(){setTimeout(function(){print()},250)})</script>\n"

// html serves corpus HTML under htmlCSP, with printScript added after it
// when print=1.
func (m *Module) html(w http.ResponseWriter, r *http.Request) error {
	src, err := m.previewSource(r, true)
	if err != nil {
		return m.handled(w, r, err)
	}
	defer src.Close()
	if !htmlFile(src.Abs) {
		return Error(415, "not an html file")
	}
	headers := map[string]string{"Content-Type": "text/html; charset=utf-8", "Content-Security-Policy": htmlCSP}
	if r.URL.Query().Get("print") != "1" {
		return sendFile(w, src.Path(), headers)
	}
	data, err := os.ReadFile(src.Path())
	if err != nil {
		return notFound(err)
	}
	for k, v := range headers {
		w.Header().Set(k, v)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(200)
	w.Write(data)
	io.WriteString(w, printScript)
	return nil
}

func (m *Module) pdf(w http.ResponseWriter, r *http.Request) error {
	src, err := m.previewSource(r, true)
	if err != nil {
		return m.handled(w, r, err)
	}
	defer src.Close()
	if !Convertible[strings.ToLower(ExtName(src.Abs))] {
		return Error(415, "no PDF preview for this file type")
	}
	out, err := m.Previews.OfficeToPDF(r.Context(), src.Path(), src.Key(), src.Rel)
	if err != nil {
		return notFound(err)
	}
	return sendFile(w, out, map[string]string{"Content-Type": "application/pdf", "Content-Disposition": "inline"})
}

// renderingsOf names a library's renderings: "" for the main library, and
// its StateKey for another.
func renderingsOf(lib Library) string {
	if lib.Primary && !lib.AsPerson {
		return ""
	}
	return lib.StateKey()
}

func (m *Module) pdfInfo(w http.ResponseWriter, r *http.Request) error {
	src, err := m.previewSource(r, true)
	if err != nil {
		return m.handled(w, r, err)
	}
	defer src.Close()
	pdf, err := m.Previews.PreviewPDF(r.Context(), src.Path(), src.Key(), src.Rel)
	if err != nil {
		return notFound(err)
	}
	n, err := m.Previews.PageCount(r.Context(), pdf)
	if err != nil {
		return missingSince(src.Abs, err)
	}
	writeJSON(w, 200, O("pages", n))
	return nil
}

func (m *Module) pdfPage(w http.ResponseWriter, r *http.Request) error {
	src, err := m.previewSource(r, false)
	if err != nil {
		return m.handled(w, r, err)
	}
	defer src.Close()
	page := "1"
	if v, ok := q(r, "page"); ok {
		page = v
	}
	n := 1
	if f := jsNumberOr(page, 1); f >= 1 {
		n = int(f)
	}
	// dpi: the Viewer asks for a finer image of a page it has zoomed in.
	dpi := PageDPIs[0]
	if f := jsNumberOr(qs(r, "dpi"), 0); f > 0 {
		dpi = PageDPI(f)
	}
	part := "p" + strconv.Itoa(n)
	if dpi != PageDPIs[0] {
		part += "@" + strconv.Itoa(dpi)
	}
	if fresh(w, r, src.Path(), part) {
		return nil
	}
	png, err := m.Previews.PagePNG(r.Context(), src.Path(), src.Key(), src.Rel, n, dpi)
	if err != nil {
		// The tag belongs to a page image, not to an error.
		w.Header().Del("ETag")
		w.Header().Del("Cache-Control")
		var past *PastLastPage
		if errors.As(err, &past) {
			// A PDF rewritten shorter while it is open: the answer carries
			// the page count, so the viewer shows the pages there are.
			w.Header().Set("X-Page-Count", strconv.Itoa(past.Pages))
			writeJSON(w, http.StatusRequestedRangeNotSatisfiable, O("error", past.Error(), "page", past.Page, "pages", past.Pages))
			return nil
		}
		return missingSince(src.Abs, err)
	}
	return sendFile(w, png, map[string]string{"Content-Type": "image/png"})
}

// fresh tags a preview made from the file at abs (a page image, a
// picture inside an Office file) with that file's size and modification
// time, and answers 304 when the browser already holds that version. A
// browser asks again on every view (no-cache), so a file rewritten under
// the same name shows its new pages at once; a fixed max-age kept the old
// ones for minutes.
func fresh(w http.ResponseWriter, r *http.Request, abs, part string) bool {
	st, err := os.Stat(abs)
	if err != nil {
		return false
	}
	tag := fmt.Sprintf(`"%x-%x-%s"`, st.ModTime().UnixNano(), st.Size(), url.PathEscape(part))
	h := w.Header()
	h.Set("ETag", tag)
	h.Set("Cache-Control", "private, no-cache")
	if r.Header.Get("If-None-Match") == tag {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	return false
}

func (m *Module) officePreview(w http.ResponseWriter, r *http.Request) error {
	src, err := m.previewSource(r, true)
	if err != nil {
		return m.handled(w, r, err)
	}
	defer src.Close()
	out, err := m.Office.outlineOf(src.Abs, src.Path())
	if err != nil {
		return notFound(err)
	}
	writeJSON(w, 200, out)
	return nil
}

func (m *Module) officeMedia(w http.ResponseWriter, r *http.Request) error {
	src, err := m.previewSource(r, false)
	if err != nil {
		return m.handled(w, r, err)
	}
	defer src.Close()
	if fresh(w, r, src.Path(), "m"+qs(r, "name")) {
		return nil
	}
	b, typ, err := m.Office.mediaOf(src.Abs, src.Path(), qs(r, "name"))
	if err != nil {
		w.Header().Del("ETag")
		w.Header().Del("Cache-Control")
		return notFound(err)
	}
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:; sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Type", typ)
	h.Set("Content-Length", strconv.Itoa(len(b)))
	w.WriteHeader(200)
	w.Write(b)
	return nil
}

func (m *Module) dirs(w http.ResponseWriter, r *http.Request) error {
	// The shared library's folders, read with the Studio's account,
	// whatever library is asked for: refused for a request the gate closed.
	if err := foldergate.Require(r.Context(), m.A.FolderGateOn()); err != nil {
		return err
	}
	writeJSON(w, 200, O("dirs", Dirs(m.Roots.KBRoot)))
	return nil
}

/* ---- file operations ---- */

func (m *Module) writableLib(r *http.Request, b body) error {
	lib, err := m.lib(r, b)
	if err != nil {
		return err
	}
	return RequireWritable(lib)
}

// addableLib is the library of a request that only adds new files or
// folders, checked as RequireAddable checks it.
func (m *Module) addableLib(r *http.Request, b body) (Library, error) {
	lib, err := m.lib(r, b)
	if err != nil {
		return lib, err
	}
	return lib, RequireAddable(lib)
}

// addition is mutation for a request that only adds new files or folders:
// a person who may only add to the library is let through, and fn is told
// so (noReplace), so nothing there is written over.
func (m *Module) addition(w http.ResponseWriter, r *http.Request, fn func(b body, noReplace bool) error) error {
	b, err := readBody(r)
	if err != nil {
		return err
	}
	lib, err := m.addableLib(r, b)
	if err != nil {
		return m.handled(w, r, err)
	}
	return fn(b, lib.AddOnly)
}

// mutation reads the body and checks the library is writable.
func (m *Module) mutation(w http.ResponseWriter, r *http.Request, fn func(b body) error) error {
	b, err := readBody(r)
	if err != nil {
		return err
	}
	if err := m.writableLib(r, b); err != nil {
		return m.handled(w, r, err)
	}
	return fn(b)
}

func capPaths(p []string) []string { return p[:min(len(p), 500)] }

// indexAfter is a write's answer, given once the files have changed: what
// result says with an indexMs of 0, reindexing, and the job that re-indexes
// roots (and the root's db) after it, which the panel below the tree
// watches (GET /api/jobs/<id>) and whose result is result's with the time
// it took. In a large library the re-index can outlast a proxy in front of
// the Studio, which would answer for it with an error though the change
// was made. Where nothing needs a re-index, result's alone.
func (m *Module) indexAfter(r *http.Request, kind string, roots []string, rootDB bool, result func(ms int64) *Obj) *Obj {
	out := result(0)
	if len(roots) == 0 && !rootDB {
		return out
	}
	first := func(h *JobHandle) { h.Progress("indexing", 1, "") }
	job := m.Jobs.Start(context.WithoutCancel(r.Context()), kind, 1, first, func(ctx context.Context, h *JobHandle) (any, error) {
		ms, err := ReindexRoots(ctx, m.Files.Indexer, roots, rootDB)
		if err != nil {
			m.A.Log.Warn("files: re-index after a "+kind+" failed", "err", err.Error())
			return nil, err
		}
		return result(ms), nil
	})
	return out.Set("reindexing", true).Set("job", job)
}

func (m *Module) move(w http.ResponseWriter, r *http.Request) error {
	return m.mutation(w, r, func(b body) error {
		if err := b.need(); err != nil {
			return err
		}
		paths := capPaths(b.list("paths"))
		dest, _ := b.str("dest")
		if b.truthy("async") {
			// The stop waits for the files to be moved, as for the request.
			m.wr.also()
			job := m.Jobs.Start(context.WithoutCancel(r.Context()), "move", len(paths), nil, func(ctx context.Context, h *JobHandle) (any, error) {
				held := sync.OnceFunc(m.wr.end)
				defer held()
				o, err := m.Files.Move(ctx, paths, dest, func(done int, cur string) { h.Progress("moving", done, cur) })
				held()
				if err != nil {
					return nil, err
				}
				m.changedMoves(r, "move", o.Moved)
				h.Progress("indexing", len(paths), "")
				ms, err := ReindexRoots(ctx, m.Files.Indexer, o.Roots, o.RootDB)
				o.IndexMS = ms
				if err != nil {
					return nil, err
				}
				return o.Result(), nil
			})
			writeJSON(w, 200, job)
			return nil
		}
		o, err := m.Files.Move(r.Context(), paths, dest, nil)
		if err != nil {
			return err
		}
		m.changedMoves(r, "move", o.Moved)
		writeJSON(w, 200, m.indexAfter(r, "move", o.Roots, o.RootDB, func(ms int64) *Obj {
			return O("moved", o.Moved, "skipped", o.Skipped, "indexMs", ms)
		}))
		return nil
	})
}

func (m *Module) copy(w http.ResponseWriter, r *http.Request) error {
	// A copy never writes over a file: it is named "<name> copy" where the
	// name is taken, so a person who may only add to the library copies.
	return m.addition(w, r, func(b body, _ bool) error {
		if err := b.need(); err != nil {
			return err
		}
		paths := capPaths(b.list("paths"))
		dest, _ := b.str("dest")
		if b.truthy("async") {
			// The stop waits for the files to be copied, as for the request.
			m.wr.also()
			job := m.Jobs.Start(context.WithoutCancel(r.Context()), "move", len(paths), nil, func(ctx context.Context, h *JobHandle) (any, error) {
				held := sync.OnceFunc(m.wr.end)
				defer held()
				o, err := m.Files.Copy(ctx, paths, dest, func(done int, cur string) { h.Progress("copying", done, cur) })
				held()
				if err != nil {
					return nil, err
				}
				m.changedMoves(r, "copy", o.Moved)
				h.Progress("indexing", len(paths), "")
				ms, err := ReindexRoots(ctx, m.Files.Indexer, o.Roots, o.RootDB)
				o.IndexMS = ms
				if err != nil {
					return nil, err
				}
				return o.Result(), nil
			})
			writeJSON(w, 200, job)
			return nil
		}
		o, err := m.Files.Copy(r.Context(), paths, dest, nil)
		if err != nil {
			return err
		}
		m.changedMoves(r, "copy", o.Moved)
		writeJSON(w, 200, m.indexAfter(r, "move", o.Roots, o.RootDB, func(ms int64) *Obj {
			return O("copied", o.Moved, "skipped", o.Skipped, "indexMs", ms)
		}))
		return nil
	})
}

func (m *Module) rename(w http.ResponseWriter, r *http.Request) error {
	return m.mutation(w, r, func(b body) error {
		if err := b.need(); err != nil {
			return err
		}
		p, _ := b.str("path")
		n, _ := b.str("name")
		o, err := m.Files.Rename(r.Context(), p, n)
		if err != nil {
			return err
		}
		m.changedMoves(r, "rename", o.Moved)
		var renamed any
		if len(o.Moved) > 0 {
			renamed = o.Moved[0]
		}
		writeJSON(w, 200, m.indexAfter(r, "move", o.Roots, o.RootDB, func(ms int64) *Obj {
			return O("renamed", renamed, "indexMs", ms)
		}))
		return nil
	})
}

func (m *Module) bulkDelete(w http.ResponseWriter, r *http.Request) error {
	return m.mutation(w, r, func(b body) error {
		if err := b.need(); err != nil {
			return err
		}
		paths := capPaths(b.list("paths"))
		if len(paths) == 0 {
			return Error(400, "paths required")
		}
		reindex := func(ctx context.Context, d *Deleted) (int64, error) {
			return ReindexRoots(ctx, m.Files.Indexer, d.Roots, d.RootDB)
		}
		if b.truthy("async") {
			first := func(h *JobHandle) { h.Progress("deleting", 0, trimSlashes(paths[0])) }
			job := m.Jobs.Start(context.WithoutCancel(r.Context()), "delete", len(paths), first, func(ctx context.Context, h *JobHandle) (any, error) {
				d, err := m.Files.DeletePaths(ctx, paths, func(done int, cur string) { h.Progress("deleting", done, cur) })
				if err != nil {
					return nil, err
				}
				m.changed(r, "delete", d.Deleted...)
				h.Progress("indexing", len(paths), "")
				ms, err := reindex(ctx, d)
				if err != nil {
					return nil, err
				}
				return O("deleted", d.Deleted, "skipped", d.Skipped, "indexMs", ms), nil
			})
			writeJSON(w, 200, job)
			return nil
		}
		d, err := m.Files.DeletePaths(r.Context(), paths, nil)
		if err != nil {
			return err
		}
		m.changed(r, "delete", d.Deleted...)
		writeJSON(w, 200, m.indexAfter(r, "delete", d.Roots, d.RootDB, func(ms int64) *Obj {
			return O("deleted", d.Deleted, "skipped", d.Skipped, "indexMs", ms)
		}))
		return nil
	})
}

func (m *Module) deleteDir(w http.ResponseWriter, r *http.Request) error {
	if err := m.writableLib(r, body{}); err != nil {
		return m.handled(w, r, err)
	}
	cleaned := trimSlashes(qs(r, "path"))
	if cleaned == "" {
		return Error(400, "refusing to delete the knowledge base root")
	}
	if protected(cleaned) {
		return Error(400, "path not deletable")
	}
	abs, err := Resolve(cleaned, m.Roots.KBRoot)
	if err != nil {
		return err
	}
	st, err := reach.Stat(m.Roots.KBRoot, abs)
	if err != nil {
		return notThere(cleaned)
	}
	if !st.IsDir() {
		return Error(400, "not a directory; use the file delete")
	}
	// Refused at once, not in the job: another library's folder. Asked
	// here alone.
	if err := m.Files.reach(r.Context()); err != nil {
		return err
	}
	if err := m.Files.Keep(r.Context(), cleaned); err != nil {
		return err
	}
	if qs(r, "async") == "1" {
		first := func(h *JobHandle) { h.Phase("deleting", cleaned) }
		job := m.Jobs.Start(context.WithoutCancel(r.Context()), "delete", 1, first, func(ctx context.Context, h *JobHandle) (any, error) {
			if err := m.Files.deleteDir(ctx, cleaned, abs, nil); err != nil {
				return nil, err
			}
			m.changed(r, "delete", cleaned)
			return O("deleted", []string{cleaned}, "skipped", []Skipped{}), nil
		})
		writeJSON(w, 200, job)
		return nil
	}
	if err := m.Files.deleteDir(r.Context(), cleaned, abs, nil); err != nil {
		return err
	}
	m.changed(r, "delete", cleaned)
	writeJSON(w, 200, O("deleted", cleaned))
	return nil
}

func (m *Module) deleteFile(w http.ResponseWriter, r *http.Request) error {
	rel := qs(r, "path")
	err := func() error {
		// With All libraries an earlier client sent the combined tree's
		// path; it is taken apart.
		if inAll(r) {
			lib, sub, err := m.splitAll(r, rel)
			if err != nil {
				return err
			}
			if err := RequireWritable(lib); err != nil {
				return err
			}
			rel = sub
		} else if err := m.writableLib(r, body{}); err != nil {
			return err
		}
		return nil
	}()
	if err != nil {
		return m.handled(w, r, err)
	}
	if rel == "" {
		return Error(400, "path required")
	}
	for _, part := range strings.Split(rel, "/") {
		if ExcludeDirs[part] || strings.HasPrefix(part, ".") {
			return Error(400, "path not deletable")
		}
	}
	abs, linked, err := m.Files.linkOr(rel)
	if err != nil {
		return err
	}
	st, err := os.Stat(abs)
	if err != nil && !linked {
		return notThere(rel)
	}
	if !linked && !st.Mode().IsRegular() {
		return Error(400, "only files can be deleted")
	}
	if err := m.Files.DeleteFile(r.Context(), rel, abs); err != nil {
		return err
	}
	m.changed(r, "delete", rel)
	o := newOutcome()
	o.touch(rel)
	writeJSON(w, 200, m.indexAfter(r, "delete", o.Roots, o.RootDB, func(ms int64) *Obj {
		return O("deleted", rel, "indexMs", ms)
	}))
	return nil
}

/* ---- uploads ---- */

func (m *Module) mkdir(w http.ResponseWriter, r *http.Request) error {
	return m.addition(w, r, func(b body, _ bool) error {
		if err := b.need(); err != nil {
			return err
		}
		p, _ := b.str("path")
		rel := JSTrim(p)
		if rel == "" {
			return Error(400, "path required")
		}
		clean, err := SanitizeRelPath(rel)
		if err != nil {
			return err
		}
		_, cleaned, err := m.Files.TargetDir(r.Context(), clean)
		if err != nil {
			return err
		}
		m.changed(r, "new folder", cleaned)
		writeJSON(w, 200, O("created", cleaned))
		return nil
	})
}

func (m *Module) upload(w http.ResponseWriter, r *http.Request) error {
	lib, err := m.addableLib(r, body{})
	if err != nil {
		return m.handled(w, r, err)
	}
	dir := "uploads"
	if v, ok := q(r, "dir"); ok {
		dir = v
	}
	saved, rel, err := m.Files.upload(r, dir, lib.AddOnly)
	if err != nil {
		return err
	}
	m.changed(r, "upload", saved...)
	if len(saved) == 0 {
		return Error(400, "no files in request")
	}
	// index=0 answers once the files are on disk; the client asks for one
	// pass at the end of a bulk upload.
	if qs(r, "index") == "0" {
		writeJSON(w, 200, O("saved", saved, "indexed", false, "deferred", true))
		return nil
	}
	ms, err := ReindexForDir(r.Context(), m.Files.Indexer, rel)
	if err != nil {
		m.A.Log.Error("upload saved but indexing failed", "err", err.Error())
		writeJSON(w, 200, O("saved", saved, "indexed", false, "indexError", SliceUTF16(errMessage(err), 300)))
		return nil
	}
	writeJSON(w, 200, O("saved", saved, "indexed", true, "indexMs", ms))
	return nil
}

func (m *Module) uploadURL(w http.ResponseWriter, r *http.Request) error {
	return m.addition(w, r, func(b body, noReplace bool) error {
		if err := b.need(); err != nil {
			return err
		}
		u, _ := b.str("url")
		dir := "uploads"
		if v, ok := b.str("dir"); ok {
			dir = v
		}
		saved, rel, err := m.Files.fetchURL(r.Context(), u, dir, m.Fetch, noReplace)
		if err != nil {
			return err
		}
		m.changed(r, "upload", saved)
		roots, rootDB := dirRoots(rel)
		writeJSON(w, 200, m.indexAfter(r, "upload", roots, rootDB, func(ms int64) *Obj {
			return O("saved", []string{saved}, "indexed", true, "indexMs", ms)
		}))
		return nil
	})
}

/* ---- labels ---- */

// labelLib is tags.ts's libraryAndPath.
func (m *Module) labelLib(r *http.Request, b body, rel string) (Library, string, error) {
	want := ""
	if v, ok := libraryParam(r, b); ok {
		want = strings.ToLower(JSTrim(v))
	}
	return m.labelLibNamed(r, want, rel)
}

// labelLibNamed is labelLib for a library already read from the request.
func (m *Module) labelLibNamed(r *http.Request, want, rel string) (Library, string, error) {
	cleaned := trimSlashes(rel)
	if want == All {
		// The one library the path names, so that another the person may
		// not read stops none of this.
		id, rest, _ := strings.Cut(cleaned, "/")
		if id == "" {
			return Library{}, "", Error(404, "no library named %s", id)
		}
		lib, err := m.libByID(r, id)
		if err != nil {
			return Library{}, "", err
		}
		return lib, rest, nil
	}
	lib, err := m.libByID(r, want)
	if err != nil {
		return Library{}, "", err
	}
	return lib, cleaned, nil
}

func stored(lib Library) string {
	if lib.ID == PrimaryID {
		return "files"
	}
	return "studio"
}

func (m *Module) vocabulary(w http.ResponseWriter, r *http.Request) error {
	if !m.A.FolderGateOn() {
		others, err := m.others(r)
		if err != nil {
			return m.handled(w, r, err)
		}
		writeJSON(w, 200, O("tags", m.Tags.Vocabulary(r.Context(), others)))
		return nil
	}
	// While the shared library follows its folders' permissions: its
	// labels are those the person's own reading of its index gives
	// (PersonLabelsOf), never the Studio's, and where it cannot be read as
	// them it is left out, saying why, with the others counted.
	libs, sharedErr, err := m.allLibsKeeping(r)
	if err != nil {
		return m.handled(w, r, err)
	}
	others := m.othersOf(libs)
	mine := NewLabelMap(nil, nil)
	if sharedErr == nil {
		for _, l := range libs {
			if !l.Primary || !l.AsPerson {
				continue
			}
			if PersonLabelsOf == nil {
				sharedErr = Error(http.StatusServiceUnavailable, "The shared library cannot be read as you on this Studio.")
			} else if got, err := PersonLabelsOf(r, l); err != nil {
				sharedErr = err
			} else {
				mine = got
			}
		}
	}
	if sharedErr == nil {
		writeJSON(w, 200, O("tags", m.Tags.VocabularyFrom(mine, others)))
		return nil
	}
	label := ""
	if all := m.Libs.List(); len(all) > 0 {
		label = all[0].Label
	}
	writeJSON(w, 200, O("tags", m.Tags.VocabularyFrom(NewLabelMap(nil, nil), others),
		"omitted", []*Obj{O("id", PrimaryID, "label", label, "reason", personReason(sharedErr), "partial", false)}))
	return nil
}

func (m *Module) getTags(w http.ResponseWriter, r *http.Request) error {
	lib, rel, err := m.labelLib(r, body{}, qs(r, "path"))
	if err != nil {
		return m.handled(w, r, err)
	}
	var out *Obj
	if lib.ID == PrimaryID {
		out = m.Tags.Effective(r.Context(), rel)
	} else {
		out = m.Tags.Library.Effective(lib.StateKey(), rel)
	}
	writeJSON(w, 200, out.Set("stored", stored(lib)))
	return nil
}

// applyLibraryLabels is tags.ts's applyLibraryLabels: labels on a library
// whose files the Studio does not write, kept by the Studio.
func (m *Module) applyLibraryLabels(lib Library, rels, addRaw, removeRaw []string) (map[string][]string, error) {
	add, remove := normalizeAll(addRaw), normalizeAll(removeRaw)
	if len(rels) == 0 || (len(add) == 0 && len(remove) == 0) {
		return nil, Error(400, "paths and add or remove required")
	}
	removeSet := setOf(remove)
	out := map[string][]string{}
	for _, rel := range rels[:min(len(rels), 1000)] {
		for _, part := range strings.Split(rel, "/") {
			if part == ".." || strings.HasPrefix(part, ".") {
				return nil, Error(400, "not taggable: %s", rel)
			}
		}
		if lib.SourceRoot != "" && !exists(filepath.Join(lib.SourceRoot, rel)) {
			return nil, Error(404, "no such file: %s", rel)
		}
		var next []string
		for _, t := range m.Tags.Library.Of(lib.StateKey(), rel) {
			if !removeSet[t] {
				next = append(next, t)
			}
		}
		got, err := m.Tags.Library.Set(lib, rel, append(next, add...))
		if err != nil {
			return nil, err
		}
		out[rel] = got
	}
	return out, nil
}

func (m *Module) postTags(w http.ResponseWriter, r *http.Request) error {
	b, err := readBody(r)
	if err != nil {
		return err
	}
	if err := b.need(); err != nil {
		return err
	}
	type group struct {
		lib   Library
		rels  []string
		asked []string
	}
	var order []string
	groups := map[string]*group{}
	for _, p := range b.list("paths") {
		lib, rel, err := m.labelLib(r, b, p)
		if err != nil {
			return m.handled(w, r, err)
		}
		// Labels in the main library change it for everyone: only those who
		// may change it set them (ForRequest).
		if lib.ID == PrimaryID {
			if l := ForRequest(r, lib); l.ReadOnlyWhy != "" {
				return Error(403, "%s", l.ReadOnlyWhy)
			}
		}
		g := groups[lib.ID]
		if g == nil {
			g = &group{lib: lib}
			groups[lib.ID] = g
			order = append(order, lib.ID)
		}
		g.rels = append(g.rels, rel)
		g.asked = append(g.asked, p)
	}
	if len(groups) == 0 {
		return Error(400, "paths and add or remove required")
	}
	updated := O()
	st := "files"
	for _, id := range order {
		g := groups[id]
		got := map[string][]string{}
		if g.lib.ID == PrimaryID {
			o, err := m.Tags.Apply(r.Context(), g.rels, b.list("add"), b.list("remove"))
			if err != nil {
				return err
			}
			m.changed(r, "label", g.rels...)
			for _, k := range o.keys {
				got[k] = o.vals[k].([]string)
			}
		} else {
			if got, err = m.applyLibraryLabels(g.lib, g.rels, b.list("add"), b.list("remove")); err != nil {
				return err
			}
			st = "studio"
			Wrote(r, g.lib)
		}
		for i, rel := range g.rels {
			if v, ok := got[rel]; ok {
				updated.Set(g.asked[i], v)
			}
		}
	}
	writeJSON(w, 200, O("updated", updated, "stored", st))
	return nil
}

func (m *Module) recoverTags(w http.ResponseWriter, r *http.Request) error {
	if err := foldergate.Require(r.Context(), m.A.FolderGateOn()); err != nil {
		return m.handled(w, r, err)
	}
	// Taking labels back from the index is upkeep: the administrators'.
	if MainAdmin != nil {
		if ok, why := MainAdmin(r); !ok {
			return Error(403, "%s", why)
		}
	}
	writeJSON(w, 200, O("adopted", m.Tags.Recover(r.Context())))
	return nil
}

/* ---- jobs ---- */

// job is GET /api/jobs/:id: this server's jobs, and Node's (ids below
// JobIDBase) from Node.
func (m *Module) job(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	n := jsNumberOr(id, -1)
	if n >= JobIDBase {
		viewer := ""
		if JobOwner != nil {
			viewer = JobOwner(r)
		}
		if m.A.FolderGateOn() && m.sharedJob(int(n)) && !m.adminRequest(r) {
			// While the shared library follows its folders' permissions,
			// its jobs are its administrators' changes, and their progress
			// names its files.
			writeJSON(w, 404, map[string]string{"error": "no such job"})
			return nil
		}
		j, earlier := m.Jobs.Lookup(int(n), viewer)
		if j != nil {
			writeJSON(w, 200, j)
			return nil
		}
		if earlier {
			writeJSON(w, 404, restartedJob())
			return nil
		}
		writeJSON(w, 404, map[string]string{"error": "no such job"})
		return nil
	}
	// Every route that starts a job runs here, so Node has none to show:
	// an id below JobIDBase is from an earlier start too.
	if n >= 0 && n == math.Trunc(n) {
		writeJSON(w, 404, restartedJob())
		return nil
	}
	writeJSON(w, 404, map[string]string{"error": "no such job"})
	return nil
}

// restartedJob answers a job this start did not give out: the Studio
// restarted since it began, and its jobs are kept only in memory, so
// whether it finished is to be seen in its folder.
func restartedJob() map[string]any { return map[string]any{"error": "no such job", "restarted": true} }

// sharedJob reports whether job n is one any viewer may read: a job of
// no one's space, in the shared library or a library of the deployment.
func (m *Module) sharedJob(n int) bool {
	m.Jobs.mu.Lock()
	defer m.Jobs.mu.Unlock()
	job := m.Jobs.jobs[n]
	return job != nil && job.Owner == ""
}

// adminRequest reports whether r is from an administrator of the shared
// library (MainAdmin).
func (m *Module) adminRequest(r *http.Request) bool {
	if MainAdmin == nil {
		return false
	}
	ok, _ := MainAdmin(r)
	return ok
}

// lookups tell the route table (internal/foldergate) which library an id
// this module made is in, for the person asking: a person's own goes on,
// the shared library's is held to the table, and one that names nothing
// goes on to be answered as gone.
func (m *Module) lookups() {
	own := func(shared bool, lib string) (string, bool) {
		if shared {
			return PrimaryID, true
		}
		return lib, true
	}
	foldergate.SetLookup(foldergate.Upload, func(r *http.Request, id string) (string, bool) {
		m.up.mu.Lock()
		u := m.up.open[id]
		m.up.mu.Unlock()
		if u == nil || u.owner != uploadOwner(r) {
			return foldergate.NoSuch, true
		}
		return own(u.lib.Primary || u.lib.ID == PrimaryID, u.lib.ID)
	})
	foldergate.SetLookup(foldergate.Link, func(r *http.Request, id string) (string, bool) {
		rec, ok, err := m.Links.Get(id)
		if err != nil {
			return "", false
		}
		if !ok {
			return foldergate.NoSuch, true
		}
		return own(rec.Lib == "" || rec.Lib == PrimaryID, rec.Lib)
	})
	foldergate.SetLookup(foldergate.Job, func(r *http.Request, id string) (string, bool) {
		n := int(jsNumberOr(id, -1))
		m.Jobs.mu.Lock()
		job := m.Jobs.jobs[n]
		m.Jobs.mu.Unlock()
		if job == nil {
			return foldergate.NoSuch, true
		}
		// A job of no one's space works in the shared library, and its
		// progress names its files.
		return own(job.Owner == "", job.Owner)
	})
	foldergate.SetLookup(foldergate.Selection, func(r *http.Request, id string) (string, bool) {
		sel := m.sel.get(id, uploadOwner(r))
		if sel == nil {
			return foldergate.NoSuch, true
		}
		return own(sel.shared, "own")
	})
}
