package libapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/parallelworks/activate-studio/server-go/internal/modelkeys"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/embed"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/mounts"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
	"github.com/parallelworks/activate-studio/server-go/internal/sessions"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
	"github.com/parallelworks/activate-studio/server-go/internal/userlibs"
	"github.com/parallelworks/activate-studio/server-go/internal/wslpath"
)

// Libraries the Studio builds of a folder on this computer
// (libraryBuild.ts): the check before a build, the build as an index job,
// the sync that keeps the index in step with the folder on the sweep
// interval, a rebuild, and taking up a build a stop cut off. The passes
// are internal/index's (gufi_dir2index, extraction, the words writer and
// the embedder), under the library's own folder, index, caches and depth.

const (
	manifestName    = ".studio-index.json"
	singleUserBuild = "Libraries are built from folders on this computer only on a Studio with sign-in off."
)

type builds struct {
	s *Service

	mu      sync.Mutex
	running map[string]int // library id -> index job id
	locks   map[string]*sync.Mutex
	denials map[string][]string
	kicks   map[string]*time.Timer
	// phases are the phases of each library's last pass that ended, with
	// their notes, for its support text (librarySupport).
	phases   map[string][]index.Phase
	syncOn   bool
	stopping atomic.Bool
	// cutAt, under mu: when cut ran, from which waitCut counts stopWait.
	cutAt   time.Time
	runs    sync.WaitGroup // the work stop waits for (begin)
	ctx     context.Context
	cancel  context.CancelFunc
	copies  copies
	buckets buckets
	texts   bucketTexts
	pwb     pwBuckets
	ext     extWrites
	bw      bucketWriting
	// unreadSaid, under mu: the wait for a file that cannot be read last
	// logged for each library (unreadWaits).
	unreadSaid map[string]string
	// followers joins the writes to each library here into runs of its
	// sync (followWrite).
	followers follower
	// pagesLooks are the looks over each library's extraction cache, by
	// id (lookPages).
	pagesLooks sync.Map
}

func newBuilds(s *Service) *builds {
	ctx, cancel := context.WithCancel(context.Background())
	b := &builds{s: s, running: map[string]int{}, locks: map[string]*sync.Mutex{}, denials: map[string][]string{}, kicks: map[string]*time.Timer{}, phases: map[string][]index.Phase{}, ctx: ctx, cancel: cancel}
	s.Reg.SetBuildProgressSource(func(id string) *libraries.BuildProgress {
		j := b.jobOf(id)
		if j == nil || j.Progress == nil {
			return nil
		}
		p := j.Progress
		return &libraries.BuildProgress{Phase: p.Phase, Done: int64(p.Done), Total: int64(p.Total), Current: p.Current}
	})
	s.Reg.SetCopyRunningSource(b.copies.runningOf)
	s.Reg.SetBucketListingSource(b.buckets.isListing)
	s.Reg.SetBucketReadingSource(b.texts.isReading)
	s.Reg.SetBucketWritesSource(s.bucketWritable)
	return b
}

func (b *builds) ix() *index.Indexer { return index.Of(b.s.a) }

func (b *builds) lock(id string) func() {
	b.mu.Lock()
	m := b.locks[id]
	if m == nil {
		m = &sync.Mutex{}
		b.locks[id] = m
	}
	b.mu.Unlock()
	m.Lock()
	return m.Unlock
}

func (b *builds) jobOf(id string) *index.IndexJob {
	b.mu.Lock()
	jid, ok := b.running[id]
	b.mu.Unlock()
	if !ok {
		return nil
	}
	j, ok := b.ix().Job(jid)
	if !ok || (j.State != "queued" && j.State != "running") {
		return nil
	}
	return &j
}

func (b *builds) deny(id string, paths ...string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, p := range paths {
		if !slices.Contains(b.denials[id], p) {
			b.denials[id] = append(b.denials[id], p)
		}
	}
}

// settleDenied records what this build or sync could not read, and starts
// the next count afresh.
func (b *builds) settleDenied(id string) { b.settleDeniedIn(id, "", nil) }

// settleDeniedIn is settleDenied after a sync that read again only the
// folders rg names in the library at root (a write's): what the record
// had outside them stays, as the files it counted, until a whole sync.
func (b *builds) settleDeniedIn(id, root string, rg *region) {
	b.mu.Lock()
	d := b.denials[id]
	delete(b.denials, id)
	b.mu.Unlock()
	var folders []string
	for _, p := range d {
		if isDir(p) {
			folders = append(folders, p)
		}
	}
	files := len(d) - len(folders)
	if was := b.s.Reg.ReadDenied(id); rg != nil && was != nil {
		for _, p := range was.Folders {
			rel, err := filepath.Rel(root, p)
			rel = filepath.ToSlash(rel)
			read := err == nil && rel != ".." && !strings.HasPrefix(rel, "../") &&
				slices.ContainsFunc(rg.deep, func(dir string) bool { return under(rel, dir) })
			if !read && !slices.Contains(folders, p) {
				folders = append(folders, p)
			}
		}
		files = max(files, was.Files)
	}
	b.s.Reg.RecordDenied(id, folders, files)
}

// libName is a library as the index log names it, which people read in
// Settings: its name, or its id where it has none.
func (b *builds) libName(id string) string {
	if d := b.s.Reg.BuiltDef(id); d != nil && strings.TrimSpace(d.Label) != "" {
		return d.Label
	}
	return id
}

// shownName is the name library id (or the StateKey its files are kept
// under) is shown by now, after any rename, for the Notices page; libName
// where no library has it.
func (b *builds) shownName(id string) string {
	if n := strings.TrimSpace(b.s.Reg.ShownName(id, b.s.kbLabel())); n != "" {
		return n
	}
	return b.libName(id)
}

func (b *builds) log(msg string) {
	b.ix().Log.Write(msg)
	b.s.a.Log.Info(msg)
}

// logLib logs msg about library id, with its tag (index.LibraryTag), so
// the library's log shows it.
func (b *builds) logLib(id, msg string) {
	b.log("[" + index.LibraryTag(id) + "] " + msg)
}

// ---- the check ----

type buildStep struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
	Warn   bool   `json:"warn,omitempty"`
}

// folderChoice is a folder offered in place of one typed, as one click.
type folderChoice struct {
	Field string `json:"field"`
	Path  string `json:"path"`
}

type localCheck struct {
	OK     bool
	Steps  []buildStep
	Create []string
	// Sudo are the folders in Create made with sudo, and Choices those
	// offered in place of one typed.
	Sudo       []string
	Choices    []folderChoice
	SourceRoot string
	IndexDir   string
	Managed    bool
	ID         string
}

func (s *Service) localBuildOffered(r *http.Request) bool { return !s.authEnabled(r) }

func homeDir() string {
	if h := os.Getenv("HOME"); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}

// expand is a path as typed: ~ is the home folder, and a relative path is
// taken from it.
func expand(p string) string {
	// A Windows path typed under WSL (C:\Users\me) is its /mnt/c folder.
	if q, ok := wslpath.FromWindows(p); ok {
		p = q
	}
	home := homeDir()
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

func within(child, parent string) bool {
	if child == parent {
		return true
	}
	if !strings.HasSuffix(parent, string(filepath.Separator)) {
		parent += string(filepath.Separator)
	}
	return strings.HasPrefix(child, parent)
}

func realOr(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		if a, err := filepath.Abs(r); err == nil {
			return a
		}
		return r
	}
	a, _ := filepath.Abs(p)
	return a
}

func existingAncestor(p string) string {
	a := p
	for !exists(a) && filepath.Dir(a) != a {
		a = filepath.Dir(a)
	}
	return a
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func isDir(p string) bool { st, err := os.Stat(p); return err == nil && st.IsDir() }

func hasControl(s string) bool {
	for _, r := range s {
		if r < 0x20 {
			return true
		}
	}
	return false
}

func (s *Service) gufiTools() bool {
	bin := s.a.Cfg.GufiBin
	return config.HasTool(bin, "gufi_dir2index") && config.HasTool(bin, "gufi_query")
}

func (s *Service) embedModel() string {
	return filepath.Join(s.a.Cfg.IndexBase, "models", "minilm384.gguf")
}

// meaningModel says whether search by meaning can be computed here: the
// GGUF model, or the ONNX one the Go embedder also reads.
func (s *Service) meaningModel() bool {
	return exists(s.embedModel()) || embed.ModelPresent(embed.ModelDir(s.a.Cfg.IndexBase))
}

func (s *Service) extractDetail(depth index.Depth) string {
	if depth == index.DepthNames {
		return "Names, sizes and dates only: nothing is read from inside the files."
	}
	meaning := strings.HasPrefix(string(depth), "meaning-") && s.meaningModel()
	images := " and images"
	if depth == index.DepthText {
		images = ""
	}
	tail := ""
	if meaning {
		tail = ", and by meaning"
	}
	return "Text is extracted from documents" + images + ", so search covers what the files say" + tail + "."
}

func (s *Service) checkLocalBuild(r *http.Request, body reqbody.Body) (localCheck, error) {
	if !s.localBuildOffered(r) {
		return localCheck{}, apierr.New(403, singleUserBuild)
	}
	typed := jsTrim(body.Str("sourceRoot"))
	if typed == "" {
		return localCheck{}, apierr.New(400, "source folder: the folder to index")
	}
	if hasControl(typed) {
		return localCheck{}, apierr.New(400, "source folder: no control characters")
	}
	label := jsTrim(body.Str("label"))
	id := strings.ToLower(jsTrim(body.Str("id")))
	if id == "" {
		id = s.Reg.IDFor(label, typed)
	}
	var steps []buildStep
	create, sudo := []string{}, []string{}
	choices := []folderChoice{}
	chose := func(field string, n *userlibs.FolderNear) {
		if n != nil && n.Meant != "" {
			choices = append(choices, folderChoice{Field: field, Path: n.Meant})
		}
	}
	cfg := s.a.Cfg
	if s.gufiTools() {
		steps = append(steps, buildStep{Name: "gufi", OK: true, Detail: "GUFI is in " + cfg.GufiBin + "."})
	} else {
		steps = append(steps, buildStep{Name: "gufi", Detail: "GUFI is not installed here: there is no gufi_dir2index in " + cfg.GufiBin + "."})
	}

	source := expand(typed)
	src := realOr(source)
	base := realOr(cfg.IndexBase)
	fail := func(name, detail string) { steps = append(steps, buildStep{Name: name, Detail: detail}) }
	pass := func(name, detail string) { steps = append(steps, buildStep{Name: name, OK: true, Detail: detail}) }
	switch {
	case src == filepath.VolumeName(src)+string(filepath.Separator):
		fail("source", "Indexing the top of the disk is not supported; choose a folder.")
	case src == realOr(cfg.KBRoot):
		fail("source", source+" is the main folder, which is indexed already.")
	case within(src, base) || within(base, src):
		fail("source", source+" holds the Studio's own data ("+cfg.IndexBase+"), or is inside it; choose another folder.")
	case exists(source):
		switch {
		case !isDir(source):
			fail("source", source+" is a file, not a folder.")
		case readable(source):
			pass("source", source+" is readable.")
		default:
			fail("source", source+" is there, but the Studio cannot read it.")
		}
	default:
		at := existingAncestor(source)
		n := userlibs.NearHere(r.Context(), source)
		chose("source", n)
		switch {
		case isDir(at) && writable(at):
			create = append(create, source)
			pass("source", source+" does not exist yet. It is made, empty, when you confirm."+userlibs.MeantLine(n))
		case n != nil && n.Sudo:
			create = append(create, source)
			sudo = append(sudo, source)
			pass("source", userlibs.MadeLine(source, at, "", true)+userlibs.MeantLine(n))
		default:
			fail("source", userlibs.CannotMakeLine(source, at, n)+userlibs.MeantLine(n))
		}
	}

	given := jsTrim(body.Str("indexRoot"))
	managed := given == ""
	indexDir := filepath.Join(s.Reg.BuiltLibraryDir(id), "index")
	if !managed {
		indexDir = expand(given)
	}
	idx := realOr(indexDir)
	switch {
	case !managed && hasControl(given):
		fail("index", "The index folder has control characters in its name.")
	case within(idx, src):
		fail("index", "The index folder "+indexDir+" is inside the folder being indexed. Choose an index folder outside it.")
	case within(src, idx):
		fail("index", source+" is inside the index folder "+indexDir+". Choose an index folder outside it.")
	case !managed && within(idx, filepath.Join(base, "gufi")):
		fail("index", indexDir+" is inside the main folder's index. Choose another folder.")
	case exists(indexDir):
		entries, _ := os.ReadDir(indexDir)
		owner := ""
		if raw, err := os.ReadFile(filepath.Join(indexDir, manifestName)); err == nil {
			var m map[string]any
			if json.Unmarshal(raw, &m) == nil {
				owner = reqbody.JSString(m["source"])
			}
		}
		switch {
		case !isDir(indexDir):
			fail("index", indexDir+" is a file, not a folder.")
		case !writable(indexDir):
			fail("index", indexDir+" is not writable.")
		case owner != "" && owner != src:
			fail("index", indexDir+" holds the index of "+owner+". Choose another index folder.")
		case owner != "":
			pass("index", indexDir+" holds an index the Studio built of this folder; the new one replaces it when complete.")
		case len(entries) > 0:
			fail("index", indexDir+" already holds files the Studio did not write. Choose an empty or new folder for the index.")
		default:
			pass("index", "The index is written in "+indexDir+".")
		}
	default:
		at := existingAncestor(indexDir)
		var n *userlibs.FolderNear
		if !managed {
			n = userlibs.NearHere(r.Context(), indexDir)
			chose("index", n)
		}
		switch {
		case !(isDir(at) && writable(at)) && !managed && n != nil && n.Sudo:
			create = append(create, indexDir)
			sudo = append(sudo, indexDir)
			pass("index", userlibs.MadeLine(indexDir, at, "", true)+userlibs.MeantLine(n))
		case !(isDir(at) && writable(at)):
			fail("index", userlibs.CannotMakeLine(indexDir, at, n)+userlibs.MeantLine(n))
		case managed:
			pass("index", "The index is written in the Studio's own data folder.")
		default:
			create = append(create, indexDir)
			pass("index", indexDir+" does not exist yet. It is made when you confirm, and the index is written in it."+userlibs.MeantLine(n))
		}
	}

	// A library not added yet is checked at the depth it would be given.
	depth := index.NewLibraryDepth
	if d := body.Get("depth"); index.IsDepth(d) {
		depth = index.Depth(d.(string))
	} else if s.Reg.AddedDef(id) != nil {
		depth = s.ix().Settings.Get(id).Depth
	}
	pass("extract", s.extractDetail(depth))
	ok := true
	for _, st := range steps {
		ok = ok && st.OK
	}
	return localCheck{OK: ok, Steps: steps, Create: create, Sudo: sudo, Choices: choices, SourceRoot: source, IndexDir: indexDir, Managed: managed, ID: id}, nil
}

func (s *Service) ix() *index.Indexer { return index.Of(s.a) }

// jsTrim is String.prototype.trim.
func jsTrim(v string) string {
	return strings.TrimFunc(v, func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\v', '\f', '\r', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
			return true
		}
		return r >= 0x2000 && r <= 0x200a
	})
}

// ---- routes ----

func (s *Service) buildCheck(w http.ResponseWriter, r *http.Request) error {
	body, err := reqbody.Read(r)
	if err != nil {
		return err
	}
	c, err := s.checkLocalBuild(r, body)
	if err != nil {
		return err
	}
	var dir *string
	if !c.Managed {
		dir = &c.IndexDir
	}
	apierr.JSON(w, 200, struct {
		OK         bool           `json:"ok"`
		Steps      []buildStep    `json:"steps"`
		Create     []string       `json:"create"`
		Sudo       []string       `json:"sudo"`
		Choices    []folderChoice `json:"choices"`
		SourceRoot string         `json:"sourceRoot"`
		IndexDir   *string        `json:"indexDir"`
		// Overlap: the libraries here the folder is in, holds, or is.
		Overlap []overlap `json:"overlap"`
		// Write is whether the folder can be Read and write, and why not.
		Write writeCheck `json:"write"`
	}{c.OK, c.Steps, c.Create, c.Sudo, c.Choices, c.SourceRoot, dir, s.overlaps(c.SourceRoot), s.checkWrite(c.SourceRoot, slices.Contains(c.Create, c.SourceRoot))})
	return nil
}

type libraryAndJob struct {
	Library libraries.SettingsLibrary `json:"library"`
	Job     index.IndexJob            `json:"job"`
}

func (s *Service) settingsLibrary(ctx context.Context, id string) (libraries.SettingsLibrary, error) {
	l, err := s.Reg.Get(ctx, id, s.kbLabel(), libraries.Deployment)
	if err != nil {
		return libraries.SettingsLibrary{}, err
	}
	return s.withPlace(ctx, s.withOverlap(s.Reg.SettingsView(l))), nil
}

func (s *Service) buildAdd(w http.ResponseWriter, r *http.Request) error {
	body, err := reqbody.Read(r)
	if err != nil {
		return err
	}
	c, err := s.checkLocalBuild(r, body)
	if err != nil {
		return err
	}
	if !c.OK {
		detail := ""
		for _, st := range c.Steps {
			if !st.OK {
				detail = st.Detail
				break
			}
		}
		return apierr.New(400, "%s", jsTrim("The check did not pass. "+detail))
	}
	if len(c.Create) > 0 && body.Get("create") != true {
		return apierr.New(409, "These folders do not exist yet: %s. Confirm to create them.", strings.Join(c.Create, ", "))
	}
	if err := s.Reg.CheckNewID(c.ID); err != nil {
		return err
	}
	if body.Has("meaning") && !index.IsMeaningLevel(body.Get("meaning")) {
		return apierr.New(400, "meaning: off, documents, full or whole")
	}
	if body.Has("depth") && !index.IsDepth(body.Get("depth")) {
		return apierr.New(400, "depth: names, text, ocr, meaning-documents, meaning-full or meaning-whole")
	}
	if err := checkLeaveOut(body); err != nil {
		return err
	}
	write := false
	if body.Has("write") {
		on, ok := body.Get("write").(bool)
		if !ok {
			return apierr.New(400, "write: true or false")
		}
		if on {
			if wc := s.checkWrite(c.SourceRoot, slices.Contains(c.Create, c.SourceRoot)); !wc.Offered {
				return apierr.New(409, "%s", wc.Why)
			}
		}
		write = on
	}
	for _, d := range c.Sudo {
		if err := userlibs.SudoMakeHere(r.Context(), d); err != nil {
			return err
		}
	}
	for _, d := range c.Create {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	src := realOr(c.SourceRoot)
	label := jsTrim(body.Str("label"))
	if label == "" {
		label = filepath.Base(src)
	}
	if _, err := s.Reg.AddBuilt(libraries.Def{
		ID: c.ID, Label: label, IndexRoot: filepath.Join(c.IndexDir, filepath.Base(src)), SourceRoot: &src, Write: write,
		Build: &libraries.LocalBuild{IndexDir: c.IndexDir, CacheRoot: filepath.Join(s.Reg.BuiltLibraryDir(c.ID), "extract"), Managed: c.Managed, State: "building"},
	}); err != nil {
		return err
	}
	// The depth is stored with the library, the default included, so a later
	// change of the default leaves it as it was built.
	set := map[string]any{"depth": string(index.NewLibraryDepth)}
	if body.Has("depth") {
		set = map[string]any{"depth": body.Get("depth")}
	} else if body.Has("meaning") {
		set = map[string]any{"meaning": body.Get("meaning")}
	}
	if _, err := s.ix().Settings.Save(c.ID, set); err != nil {
		return err
	}
	if err := s.builds.leaveOut(c.ID, body); err != nil {
		return err
	}
	job, err := s.builds.start(r.Context(), c.ID)
	if err != nil {
		return err
	}
	lib, err := s.settingsLibrary(r.Context(), c.ID)
	if err != nil {
		return err
	}
	apierr.JSON(w, 200, libraryAndJob{lib, job})
	return nil
}

func (s *Service) rebuild(w http.ResponseWriter, r *http.Request) error {
	if s.otherSite(r) {
		return apierr.New(403, "A page of another site cannot rebuild your libraries."+sessions.OtherSiteRemedy)
	}
	// A person's own bucket library, where people sign in.
	if !s.localBuildOffered(r) {
		if d, err := s.ownBucket(r); err == nil {
			return s.bucketStart(w, r, d.ID)
		}
		return apierr.New(403, singleUserBuild)
	}
	id := r.PathValue("id")
	d := s.Reg.AddedDef(id)
	if d == nil || d.Build == nil {
		return apierr.New(404, "%s is not a library the Studio built", id)
	}
	// Its folder not there: a build would fail and leave it failed, so
	// that no sync ran once the folder was put back.
	if d.CopyOf == nil && d.Bucket == nil && d.SourceRoot != nil && *d.SourceRoot != "" && libraries.Gone(*d.SourceRoot) {
		return apierr.New(409, "%s", libraries.FolderGone)
	}
	// A listing asked for tries writing in a bucket again.
	s.builds.bw.refuse(s, id, "")
	job, err := s.builds.start(r.Context(), id)
	if err != nil {
		return err
	}
	lib, err := s.settingsLibrary(r.Context(), id)
	if err != nil {
		return err
	}
	apierr.JSON(w, 200, libraryAndJob{lib, job})
	return nil
}

// setDownload is PUT /api/libraries/{id}/download {download}: whether a
// library of a folder here reads its online only files too, downloading
// them. Turned on, the library is built again, which reads them.
func (s *Service) setDownload(w http.ResponseWriter, r *http.Request) error {
	if s.otherSite(r) {
		return apierr.New(403, "A page of another site cannot change your libraries."+sessions.OtherSiteRemedy)
	}
	if !s.localBuildOffered(r) {
		return apierr.New(403, singleUserBuild)
	}
	body, err := reqbody.Read(r)
	if err != nil {
		return err
	}
	on, ok := body.Get("download").(bool)
	if !ok {
		return apierr.New(400, "download: true or false")
	}
	id := r.PathValue("id")
	d := s.Reg.AddedDef(id)
	if d == nil || d.Build == nil || d.CopyOf != nil || d.Bucket != nil {
		return apierr.New(404, "%s is not a library of a folder on this computer", id)
	}
	was := d.Build.Download
	s.Reg.UpdateBuild(id, func(lb *libraries.LocalBuild) { lb.Download = on })
	var job *index.IndexJob
	if on && !was {
		j, err := s.builds.start(r.Context(), id)
		if err != nil {
			return err
		}
		job = &j
	}
	lib, err := s.settingsLibrary(r.Context(), id)
	if err != nil {
		return err
	}
	apierr.JSON(w, 200, struct {
		Library libraries.SettingsLibrary `json:"library"`
		Job     *index.IndexJob           `json:"job"`
	}{lib, job})
	return nil
}

// ---- building and keeping in step ----

// start starts a full build of a library as an index job; one already
// running is returned. The build tries other computers as from may
// (remote.Carry): a Rebuild pressed, or nothing for one the Studio starts.
func (b *builds) start(from context.Context, id string) (index.IndexJob, error) {
	ctx := remote.Carry(b.ctx, from)
	if j := b.jobOf(id); j != nil {
		return *j, nil
	}
	if err := b.unread(id); err != nil {
		return index.IndexJob{}, err
	}
	job, err := b.ix().StartOwnJob("library:"+id, func(own *index.OwnJob) (int64, error) {
		if !b.begin() {
			return 0, index.ErrCancelled
		}
		defer b.runs.Done()
		unlock := b.lock(id)
		defer unlock()
		if d := b.s.Reg.BuiltDef(id); d != nil && d.Bucket != nil {
			return b.bucketBuild(id, own)
		}
		return b.fullBuild(ctx, id, own)
	})
	if err != nil {
		return index.IndexJob{}, err
	}
	b.mu.Lock()
	b.running[id] = job.ID
	b.mu.Unlock()
	return job, nil
}

func (b *builds) paths(d *libraries.Def) index.LibraryPaths {
	own := b.s.Reg.BuiltLibraryDir(d.ID)
	return index.LibraryPaths{
		Source: deref(d.SourceRoot), Index: d.IndexRoot, IndexDir: d.Build.IndexDir, Cache: d.Build.CacheRoot,
		EmbedCache: filepath.Join(own, "embed-cache.db"), SkipFile: b.skipFile(d.ID), SkipTypesFile: b.skipTypesFile(d.ID),
	}
}

func (b *builds) work(d *libraries.Def, jobID int, s index.Settings) *index.LibraryWork {
	p := b.paths(d)
	// Made here first, from the main folder's: the library's indexer would
	// make a missing one with the built-in list.
	b.skipDirs(d.ID)
	b.skipTypes(d.ID)
	id := d.ID
	return b.ix().LibraryWork(b.ctx, p, index.LibraryWorkOptions{
		JobID: jobID, Library: id, Settings: s, Threads: b.ix().Settings.Threads("kb"), VisionKey: b.visionKey(d), Download: d.Build.Download,
		Denied:   func(paths []string) { b.deny(id, paths...) },
		Embedded: func(time.Duration) {},
	})
}

// visionKey is the key the images of d are described with: a person's own
// library, where each person uses their own credential
// (REQUIRE_PERSONAL_KEY), with its owner's, or none; nil, the Studio's,
// for the rest.
func (b *builds) visionKey(d *libraries.Def) func() (string, string, bool) {
	a := b.s.a
	if d.Owner == "" || !a.Cfg.AuthEnabled() || a.Cfg.DisablePersonalKeys || a.Settings == nil || !a.Settings.Effective().RequirePersonalKey {
		return nil
	}
	owner := d.Owner
	return func() (string, string, bool) {
		if k := b.s.storedKey(owner); k != "" {
			return k, "", true
		}
		return "", modelkeys.SignInFirst, false
	}
}

func (b *builds) scan(id, root string) index.Scan {
	sc := index.ScanLatest(root, b.skipDirs(id))
	for _, rel := range sc.Denied {
		p := root
		if rel != "" {
			p = filepath.Join(root, rel)
		}
		b.deny(id, p)
	}
	return sc
}

// names is gufi_dir2index of src into stage, made whole: a folder the scan
// found readable that the run left without a db.db (gufi_dir2index, meeting
// a folder it may not open, sometimes stops before the readable folders
// beside it) is indexed again on its own and put in place.
func (b *builds) names(w *index.LibraryWork, src, stage string, sc index.Scan) (string, error) {
	built, err := w.Names(src, stage, false)
	if err != nil {
		return "", err
	}
	missing := index.MissingIndexDirs(built, sc)
	sort.Strings(missing)
	var tops []string
	for _, rel := range missing {
		if rel == "" {
			continue
		}
		covered := false
		for _, t := range tops {
			if strings.HasPrefix(rel, t+"/") {
				covered = true
			}
		}
		if !covered {
			tops = append(tops, rel)
		}
	}
	for i, rel := range tops {
		fill := filepath.Join(filepath.Dir(stage), fmt.Sprintf(".fill-%d-%d", time.Now().UnixMilli(), i))
		got, err := w.Names(filepath.Join(src, rel), fill, false)
		if err == nil {
			dest := filepath.Join(built, rel)
			index.RmTree(dest)
			os.MkdirAll(filepath.Dir(dest), 0o755)
			err = os.Rename(got, dest)
		}
		index.RmTree(fill)
		if err != nil {
			return "", err
		}
		b.logLib(w.Library(), fmt.Sprintf("library index: %s was left out by gufi_dir2index; indexed it again", filepath.Join(src, rel)))
	}
	return built, nil
}

// subScan is the part of a scan at or below rel, with paths made relative to it.
func subScan(sc index.Scan, rel string) index.Scan {
	out := index.Scan{Latest: map[string]int64{}}
	cut := func(p string) (string, bool) {
		switch {
		case p == rel:
			return "", true
		case strings.HasPrefix(p, rel+"/"):
			return p[len(rel)+1:], true
		}
		return "", false
	}
	for _, p := range sc.Order {
		if q, ok := cut(p); ok {
			out.Order = append(out.Order, q)
			out.Latest[q] = sc.Latest[p]
		}
	}
	for _, p := range sc.Denied {
		if q, ok := cut(p); ok {
			out.Denied = append(out.Denied, q)
		}
	}
	return out
}

type progressFn func(phase string, done int, current *string)

// enrich reads the text and computes meaning over index, a tree of the
// whole library (or of rel, or of its top folder's own files); a sync
// passes previous, the live index the tree replaces.
func (b *builds) enrich(w *index.LibraryWork, d *libraries.Def, indexTree, previous, rel string, noRecurse, live bool, progress progressFn, s index.Settings) error {
	if s.Depth == index.DepthNames {
		return nil
	}
	share := ""
	if d.SourceRoot != nil {
		share = mounts.Network(*d.SourceRoot)
	}
	w.OnPhase(func(p index.Phase) {
		phaseProgress(p, share, progress)
		b.phaseEnded(d.ID, p)
	})
	progress("Extracting text", 0, nil)
	if err := w.Documents(rel, noRecurse); err != nil {
		return err
	}
	kbRoot, cache := *d.SourceRoot, d.Build.CacheRoot
	if rel != "" {
		kbRoot, cache = filepath.Join(kbRoot, rel), filepath.Join(cache, rel)
	}
	if err := w.Text(kbRoot, indexTree, cache, previous, noRecurse); err != nil {
		return err
	}
	// Its scanned documents read in part, for its card, once the
	// pass is over.
	defer b.lookPages(d.ID)
	// What a pass over the whole folder left unread, for its card.
	if r := w.Read(); r.Counted && rel == "" && !noRecurse {
		files := make([]libraries.UnreadFile, len(r.Unread))
		for i, u := range r.Unread {
			files[i] = libraries.UnreadFile{Path: u.Path, Reason: u.Reason}
		}
		if len(files) == 0 {
			files = nil
		}
		b.s.Reg.UpdateBuild(d.ID, func(lb *libraries.LocalBuild) {
			lb.Unread, lb.UnreadFiles, lb.OnlineOnly, lb.Share = int64(r.Failed), files, int64(r.OnlineOnly), share
			lb.NotIndexed = int64(r.NotIndexed)
		})
	}
	if index.MeaningArgs(s.Meaning, s.MeaningSpeed) != nil && b.s.meaningModel() {
		// Search by meaning comes last. Its words are found now, so search
		// reads them while it runs and says meaning is still being computed.
		if live {
			b.s.Reg.StaleProbe(d.IndexRoot)
			b.s.Reg.Probe(b.ctx, d.IndexRoot)
		}
		progress("Computing search by meaning", 0, nil)
		if err := w.Meaning(indexTree, noRecurse, rel == "" && !noRecurse); err != nil {
			return err
		}
	}
	return nil
}

// phaseProgress shows a phase of a library's passes on its card, with
// its counts: "12 of 113 documents".
func phaseProgress(p index.Phase, share string, progress progressFn) {
	if p.State != "running" {
		return
	}
	var phase, unit string
	switch p.ID {
	case "documents":
		phase, unit = "Extracting text", "documents"
		if share != "" {
			unit = "documents, each copied from the network share first"
		}
	case "text":
		phase, unit = "Adding the text to the index", "folders"
	case "meaning":
		// Its passages, then the folders their vectors are written in.
		phase, unit = "Computing search by meaning", p.Unit
	default:
		return
	}
	var cur *string
	if p.Total > 0 {
		cur = strp(fmt.Sprintf("%s of %s %s", enUS(p.Done), enUS(p.Total), unit))
	}
	progress(phase, p.Done, cur)
}

type counts struct {
	files, dirs int64
	builtAt     string
}

// settle is the counts, the manifest, and the caches that remember the
// old tree.
// sourceOf is where a built library's files are, for its manifest: its
// folder here, or a bucket library's remote and path.
func sourceOf(d *libraries.Def) string {
	if d.Bucket != nil {
		return d.Bucket.Location + "/" + d.Bucket.Path
	}
	return deref(d.SourceRoot)
}

// bucketSource is where a bucket library's index came from, kept with it in
// its manifest: what an index made from it, or shared, says of its source.
type bucketSource struct {
	// URI is the ACTIVATE bucket or the rclone remote, with the folder in
	// it; Bucket, Region and Endpoint the store's own, where known.
	URI      string `json:"uri"`
	Provider string `json:"provider,omitempty"`
	Endpoint string `json:"endpoint,omitempty"`
	Region   string `json:"region,omitempty"`
	Bucket   string `json:"bucket,omitempty"`
	Path     string `json:"path,omitempty"`
	// ListedAt is when the listing began: the index holds what the store
	// held from then on.
	ListedAt string `json:"listedAt"`
	Objects  int64  `json:"objects"`
	Bytes    int64  `json:"bytes"`
}

func (b *builds) settle(d *libraries.Def, from *bucketSource) (counts, error) {
	// Probed again at once. Until it answers, the library keeps the
	// capabilities last found, never "none".
	b.s.Reg.StaleProbe(d.IndexRoot)
	b.s.Reg.Probe(b.ctx, d.IndexRoot)
	search.InvalidateDbList()
	search.InvalidateCounts()
	// And the counts Status shows of this library (GET /api/kb/stats), kept
	// ten minutes; the others' stay.
	kb.ForgetCounts(d.IndexRoot)
	var c counts
	if st, err := b.s.Engine.TreeStats(b.ctx, d.IndexRoot, ""); err == nil {
		c.files, c.dirs = int64(st.Files), int64(st.Dirs)
	}
	c.builtAt = time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	m := struct {
		Version     int           `json:"version"`
		Source      string        `json:"source"`
		Index       string        `json:"index"`
		IndexDir    string        `json:"indexDir"`
		BuiltAt     string        `json:"builtAt"`
		GufiBin     string        `json:"gufiBin"`
		Directories int64         `json:"directories"`
		Files       int64         `json:"files"`
		Bucket      *bucketSource `json:"bucket,omitempty"`
	}{1, sourceOf(d), d.IndexRoot, d.Build.IndexDir, c.builtAt, b.s.a.Cfg.GufiBin, c.dirs, c.files, from}
	raw, err := marshalIndent(m, "  ")
	if err != nil {
		return c, err
	}
	return c, os.WriteFile(filepath.Join(d.Build.IndexDir, manifestName), raw, 0o644)
}

func marshalIndent(v any, indent string) ([]byte, error) {
	var buf bytes.Buffer
	e := json.NewEncoder(&buf)
	e.SetEscapeHTML(false)
	e.SetIndent("", indent)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func (b *builds) stateFile(id string) string {
	return filepath.Join(b.s.Reg.BuiltLibraryDir(id), "sync-state.json")
}
func (b *builds) depthFile(id string) string {
	return filepath.Join(b.s.Reg.BuiltLibraryDir(id), "depth-state.json")
}

// syncState is a sync's record: each folder's latest change, in the order
// the scan walked them (JSON.stringify of Object.fromEntries).
type syncState struct {
	order  []string
	latest map[string]int64
}

func (st syncState) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, k := range jsKeyOrder(st.order) {
		if i > 0 {
			buf.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		buf.Write(kb)
		fmt.Fprintf(&buf, ":%d", st.latest[k])
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// jsKeyOrder is the order Object.fromEntries keeps: integer-like keys
// first, ascending, then the rest as inserted.
func jsKeyOrder(keys []string) []string {
	var ints, rest []string
	for _, k := range keys {
		if isArrayIndex(k) {
			ints = append(ints, k)
		} else {
			rest = append(rest, k)
		}
	}
	sort.SliceStable(ints, func(i, j int) bool {
		if len(ints[i]) != len(ints[j]) {
			return len(ints[i]) < len(ints[j])
		}
		return ints[i] < ints[j]
	})
	return append(ints, rest...)
}

func isArrayIndex(k string) bool {
	if k == "" || len(k) > 10 || (len(k) > 1 && k[0] == '0') {
		return false
	}
	var n uint64
	for _, c := range k {
		if c < '0' || c > '9' {
			return false
		}
		n = n*10 + uint64(c-'0')
	}
	return n < 1<<32-1
}

func (b *builds) loadState(id string) *syncState {
	raw, err := os.ReadFile(b.stateFile(id))
	if err != nil {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return nil
	}
	st := &syncState{latest: map[string]int64{}}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil
		}
		k, _ := kt.(string)
		var v float64
		if err := dec.Decode(&v); err != nil {
			return nil
		}
		if _, had := st.latest[k]; !had {
			st.order = append(st.order, k)
		}
		st.latest[k] = int64(v)
	}
	return st
}

func (b *builds) saveState(id string, st syncState) error {
	f := b.stateFile(id)
	os.MkdirAll(filepath.Dir(f), 0o755)
	raw, _ := st.MarshalJSON()
	return os.WriteFile(f, raw, 0o644)
}

func stateOf(sc index.Scan) syncState {
	st := syncState{order: append([]string{}, sc.Order...), latest: map[string]int64{}}
	for k, v := range sc.Latest {
		st.latest[k] = v
	}
	return st
}

func (st *syncState) set(k string, v int64) {
	if _, had := st.latest[k]; !had {
		st.order = append(st.order, k)
	}
	st.latest[k] = v
}

func (st *syncState) del(k string) {
	if _, had := st.latest[k]; !had {
		return
	}
	delete(st.latest, k)
	st.order = slices.DeleteFunc(st.order, func(x string) bool { return x == k })
}

func (st syncState) clone() syncState {
	c := syncState{order: append([]string{}, st.order...), latest: map[string]int64{}}
	for k, v := range st.latest {
		c.latest[k] = v
	}
	return c
}

func strp(s string) *string { return &s }

// fullBuild is the whole folder, written beside the index there and
// swapped in when complete, so search keeps answering while it runs.
// Where the library has an index already (a rebuild, or a build a restart
// interrupted), the new one gets its text before the swap; a first build
// is swapped in at once, so its names answer while the text is read.
func (b *builds) fullBuild(ctx context.Context, id string, own *index.OwnJob) (int64, error) {
	t0 := time.Now()
	d := b.s.Reg.AddedDef(id)
	if d == nil || d.Build == nil || d.SourceRoot == nil {
		return 0, errors.New("no such library")
	}
	src, tree, bd := *d.SourceRoot, d.IndexRoot, d.Build
	var jobID int
	progress := func(phase string, done int, current *string) {
		own.Set(func(j *index.IndexJob) {
			jobID = j.ID
			j.Progress = &index.Progress{Phase: phase, Done: done, Current: current, Failed: []string{}}
		})
	}
	own.Set(func(j *index.IndexJob) { jobID = j.ID })
	// Read once, so the depth recorded is the one the build read at.
	s := b.ix().Settings.Built(id)
	// A stop between the two renames of an earlier swap left the old index aside.
	if index.RecoverSwap(tree, []string{filepath.Join(bd.IndexDir, ".old")}) != "" {
		b.logLib(id, fmt.Sprintf("library %s: its index was put aside by a swap a stop cut off; restored it", b.libName(id)))
	}
	state := "building"
	if exists(filepath.Join(tree, "db.db")) {
		state = "updating"
	}
	b.s.Reg.UpdateBuild(id, func(lb *libraries.LocalBuild) { lb.State, lb.Error = state, nil })
	err := func() error {
		// A copy library's folder is brought in step with its location first.
		if d.CopyOf != nil {
			named := b.s.copyNamed(ctx, d.CopyOf)
			from := copyWhere(named)
			progress("Copying from "+from, 0, nil)
			if _, _, err := copyPull(b, ctx, id, true, false, "", progress); err != nil {
				// Which place it is, once: the error often says it too.
				if strings.Contains(err.Error(), named.Label) {
					from = copyWhere(d.CopyOf)
				}
				return fmt.Errorf("%s%s: %w", copyStepFailed, from, err)
			}
		}
		if !isDir(src) {
			return errors.New(libraries.NotAFolderAnyMore(src))
		}
		// Taken first, so a change made during the build is still new to the sync.
		sc := b.scan(id, src)
		progress("Indexing folders", 0, nil)
		if err := os.MkdirAll(bd.IndexDir, 0o755); err != nil {
			return err
		}
		if err := os.MkdirAll(bd.CacheRoot, 0o755); err != nil {
			return err
		}
		stage := filepath.Join(bd.IndexDir, ".build")
		if err := index.RmTree(stage); err != nil {
			return err
		}
		w := b.work(d, jobID, s)
		stop := make(chan struct{})
		go func() {
			t := time.NewTicker(time.Second)
			defer t.Stop()
			for {
				select {
				case <-stop:
					return
				case <-t.C:
					n := index.CountDbs(stage)
					progress("Indexing folders", n, strp(enUS(n)+" folders"))
				}
			}
		}()
		built, err := b.names(w, src, stage, sc)
		close(stop)
		if err != nil {
			return err
		}
		if !exists(filepath.Join(built, "db.db")) {
			return fmt.Errorf("gufi_dir2index wrote no index at %s", built)
		}
		// The new index answers a query before it takes the old one's place.
		if err := w.VerifyTree(built); err != nil {
			return err
		}
		replacing := exists(filepath.Join(tree, "db.db"))
		if replacing {
			if err := b.enrich(w, d, built, "", "", false, false, progress, s); err != nil {
				return err
			}
		}
		old := filepath.Join(bd.IndexDir, ".old")
		if err := index.RmTree(old); err != nil {
			return err
		}
		// Moving a folder to another changes its '..', which takes leave to write it.
		if exists(tree) {
			index.OpenDir(tree)
			if err := os.Rename(tree, old); err != nil {
				return err
			}
		}
		if err := os.Rename(built, tree); err != nil {
			return err
		}
		index.RmTree(old)
		index.RmTree(stage)
		if !replacing {
			if err := b.enrich(w, d, tree, "", "", false, true, progress, s); err != nil {
				return err
			}
		}
		// Its words were written without the converter's provenance line.
		if err := index.MarkTextClean(tree); err != nil {
			return err
		}
		progress("Counting", 0, nil)
		c, err := b.settle(d, nil)
		if err != nil {
			return err
		}
		b.settleDenied(id)
		if err := b.saveState(id, stateOf(sc)); err != nil {
			return err
		}
		if err := index.LoadCtimes(b.stateFile(id)).Save(sc, nil); err != nil {
			return err
		}
		if err := index.WriteDepthRecord(b.depthFile(id), index.DepthRecordOf(s, b.s.a.Cfg.IndexBase).With(b.skipDirs(id), b.skipTypes(id))); err != nil {
			return err
		}
		b.s.Reg.UpdateBuild(id, func(lb *libraries.LocalBuild) {
			lb.State, lb.Error, lb.BuiltAt, lb.Files, lb.Dirs = "ready", nil, &c.builtAt, &c.files, &c.dirs
			// Built of the folder as it is: an empty one makes an empty index.
			lb.FolderEmpty, lb.FolderOther, lb.HeldFolders = false, false, nil
		})
		b.remapAfterMeaning(id, s, 5*time.Second)
		b.extChanged(id)
		return nil
	}()
	if err != nil {
		// Cut off by a stop: left 'building' or 'updating' for the next start.
		if b.stopping.Load() {
			return 0, err
		}
		b.logLib(id, fmt.Sprintf("library %s: build failed: %s", b.libName(id), err))
		msg := truncRunes(libraries.PlainBuildError(err.Error()), 400)
		state := "failed"
		if exists(filepath.Join(tree, "db.db")) {
			state = "ready"
		}
		b.s.Reg.UpdateBuild(id, func(lb *libraries.LocalBuild) { lb.State, lb.Error = state, &msg })
		return 0, err
	}
	return time.Since(t0).Milliseconds(), nil
}

func truncRunes(s string, n int) string {
	u := []rune(s)
	if len(u) > n {
		return string(u[:n])
	}
	return s
}

// enUS is toLocaleString('en-US') for a whole number.
func enUS(n int) string {
	s := fmt.Sprint(n)
	var out strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 && s[0] != '-' {
			out.WriteByte(',')
		}
		out.WriteRune(r)
	}
	return out.String()
}

// remapAfterMeaning asks for a library's semantic map again once its
// embeddings changed, where its depth reaches search by meaning.
func (b *builds) remapAfterMeaning(id string, s index.Settings, delay time.Duration) {
	if s.Meaning != "off" {
		b.s.Reg.ScheduleMap(id, delay)
	}
}

// indexSubtree indexes one folder of a library again into a staging folder
// and swaps it in, with its text and meaning read before the swap.
func (b *builds) indexSubtree(w *index.LibraryWork, d *libraries.Def, rel string, sc index.Scan, s index.Settings) error {
	stage := filepath.Join(d.Build.IndexDir, fmt.Sprintf(".inc-%d-%d", time.Now().UnixMilli(), rand.IntN(1_000_000)))
	if err := os.MkdirAll(stage, 0o755); err != nil {
		return err
	}
	defer index.RmTree(stage)
	built, err := b.names(w, filepath.Join(*d.SourceRoot, rel), stage, subScan(sc, rel))
	if err != nil {
		return err
	}
	if err := b.enrich(w, d, built, filepath.Join(d.IndexRoot, rel), rel, false, false, func(string, int, *string) {}, s); err != nil {
		return err
	}
	target := filepath.Join(d.IndexRoot, rel)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if err := index.RmTree(target); err != nil {
		return err
	}
	return os.Rename(built, target)
}

// indexAlone indexes one folder's own files again, "" for the top folder:
// its db.db alone; the folders in it keep their indexes.
func (b *builds) indexAlone(w *index.LibraryWork, d *libraries.Def, rel string, s index.Settings) error {
	stage := filepath.Join(d.Build.IndexDir, fmt.Sprintf(".inc-alone-%d-%d", time.Now().UnixMilli(), rand.IntN(1_000_000)))
	if err := os.MkdirAll(stage, 0o755); err != nil {
		return err
	}
	defer index.RmTree(stage)
	built, err := w.Names(filepath.Join(*d.SourceRoot, rel), stage, true)
	if err != nil {
		return err
	}
	if err := b.enrich(w, d, built, filepath.Join(d.IndexRoot, rel), rel, true, false, func(string, int, *string) {}, s); err != nil {
		return err
	}
	dest := filepath.Join(d.IndexRoot, rel)
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	return os.Rename(filepath.Join(built, "db.db"), filepath.Join(dest, "db.db"))
}

// unread is the refusal of library id's passes while a file of what is
// indexed cannot be read (index/unread.go): its lists, its depth record,
// the lists for all, indexing.json or the embedding endpoint's.
func (b *builds) unread(id string) error {
	return b.ix().UnreadLibrary(b.skipFile(id), b.skipTypesFile(id), b.depthFile(id))
}

// unreadWaits is whether library id's sync waits for such a file; the log
// says why once, until it can be read.
func (b *builds) unreadWaits(id string) bool {
	err := b.ix().LibraryUnread(b.skipFile(id), b.skipTypesFile(id), b.depthFile(id))
	if b.s.Reg.BuiltDef(id) == nil {
		// Removed meanwhile (forgetUnread): a shared file still bad is
		// not held for it.
		b.hold(id, nil)
	} else {
		b.hold(id, err)
	}
	if err != nil {
		err = index.Unread(err)
	}
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	b.mu.Lock()
	if b.unreadSaid == nil {
		b.unreadSaid = map[string]string{}
	}
	say := msg != "" && b.unreadSaid[id] != msg
	b.unreadSaid[id] = msg
	b.mu.Unlock()
	if say {
		b.logLib(id, fmt.Sprintf("library %s: not synced: %s", b.libName(id), msg))
	}
	return err != nil
}

// hold puts the file library id's sync waits for (err, from
// LibraryUnread) on the Notices page for administrators, with what its
// log says, and takes it off once it reads (unread.Show); the page looks
// again through unreadWaits. Its own lists and depth record are titled
// with its name; a file all indexes read has the main index's id, so the
// Notices page lists it once (notices.heldItems).
func (b *builds) hold(id string, err error) {
	source := "library:" + id
	if err == nil {
		unread.Show(source, nil)
		return
	}
	file := source
	var ue *unread.Error
	if errors.As(err, &ue) {
		file = ue.File
	}
	title := filepath.Base(file) + " could not be read"
	if file == b.skipFile(id) || file == b.skipTypesFile(id) || file == b.depthFile(id) {
		title = "Library " + b.shownName(id) + ": " + title
	}
	unread.Show(source, []unread.Held{{File: file, Why: err.Error(), Title: title, Admin: index.UnreadWait(err),
		Again: func() { b.unreadWaits(id) }}})
}

// forgetUnread drops what is kept of removed library id's wait.
func (b *builds) forgetUnread(id string) {
	b.mu.Lock()
	delete(b.unreadSaid, id)
	b.mu.Unlock()
	unread.Show("library:"+id, nil)
}

// pendingDepthChange is the depth change the library's next sync applies:
// nil when there is nothing to run; a depth that only went down, or a
// library with no record yet, is recorded here.
func (b *builds) pendingDepthChange(id string, s index.Settings) *index.DepthChange {
	now := index.DepthRecordOf(s, b.s.a.Cfg.IndexBase).With(b.skipDirs(id), b.skipTypes(id))
	was := index.ReadDepthRecord(b.depthFile(id))
	var ch *index.DepthChange
	if was != nil {
		ch = index.DepthChangeOf(*was, now)
	}
	if was == nil || (ch != nil && !ch.Work()) {
		index.WriteDepthRecord(b.depthFile(id), now)
	}
	if ch.Work() {
		return ch
	}
	return nil
}

// applyDepthChange applies a change of depth over the whole library, on
// its index in place: only the steps the new depth adds.
func (b *builds) applyDepthChange(w *index.LibraryWork, d *libraries.Def, ch *index.DepthChange, s index.Settings) error {
	if len(ch.LeftOut) > 0 {
		if n, found := index.PruneLeftOut(d.IndexRoot, ch.LeftOut); n > 0 {
			b.logLib(d.ID, fmt.Sprintf("library %s: %s", b.libName(d.ID), index.PrunedLine(n, found)))
		}
	}
	if ch.Text && s.Depth != index.DepthNames {
		if err := w.Documents("", false); err != nil {
			return err
		}
		if err := w.Text(*d.SourceRoot, d.IndexRoot, d.Build.CacheRoot, "", false); err != nil {
			return err
		}
	}
	if ch.Meaning && s.Depth != index.DepthNames && index.MeaningArgs(s.Meaning, s.MeaningSpeed) != nil && b.s.meaningModel() {
		if err := w.Meaning(d.IndexRoot, false, true); err != nil {
			return err
		}
	}
	return index.WriteDepthRecord(b.depthFile(d.ID), index.DepthRecordOf(s, b.s.a.Cfg.IndexBase).With(b.skipDirs(d.ID), b.skipTypes(d.ID)))
}

// sync brings a ready library's index up to its folder: folders whose
// content changed since the last pass are indexed again (the topmost of
// each changed branch), the top folder's own files when they changed, and
// the index of a folder that is gone is removed; then a change of depth
// since the last build or sync is applied over the whole library.
// Returns what changed.
func (b *builds) sync(id string) ([]string, error) { return b.syncIn(id, nil) }

// syncIn is sync, of the folders rg names alone when it names some and a
// sync has recorded the library before: what a write here touched
// (follow). Everything else is taken as the last sync left it.
func (b *builds) syncIn(id string, rg *region) ([]string, error) {
	unlock := b.lock(id)
	defer unlock()
	d := b.s.Reg.AddedDef(id)
	if d == nil || d.Build == nil || d.Build.State != "ready" || d.SourceRoot == nil {
		return []string{}, nil
	}
	if !isDir(*d.SourceRoot) {
		msg := libraries.NotAFolderAnyMore(*d.SourceRoot)
		b.s.Reg.UpdateBuild(id, func(lb *libraries.LocalBuild) { lb.Error = &msg })
		return []string{}, nil
	}
	if b.unreadWaits(id) {
		return []string{}, nil
	}
	s := b.ix().Settings.Built(id)
	depth := b.pendingDepthChange(id, s)
	// An index from before the provenance line was dropped: cleaned in place once.
	tidy := index.TextCleanNeeded(d.IndexRoot)
	saved := b.loadState(id)
	ct := index.LoadCtimes(b.stateFile(id))
	partial := rg != nil && saved != nil && ct.Recorded() && depth == nil && !tidy
	var sc index.Scan
	if partial {
		sc = b.scanRegion(id, *d.SourceRoot, *saved, ct, *rg)
	} else {
		sc = b.scan(id, *d.SourceRoot)
	}
	// Nothing at all in the folder, where its index holds files, and it is
	// not the folder indexed last (index.HoldOf): most likely a drive not
	// connected. Nothing of the index is taken for removed, and the card
	// says so till a sync finds files again (with nothing indexed again
	// that did not change) or Rebuild empties it. A folder its owner
	// emptied is synced as any. A write the Studio made itself (rg) is
	// followed as it is, unless a folder it reads is empty and not the
	// folder recorded (index.HeldOnFollow): a drive that went between the
	// write and its follow, held as here, with no inode of it recorded.
	hold := index.NoHold
	var followHeld []index.HeldFolder
	if rg == nil {
		hold = index.HoldOf(sc, ct, d.IndexRoot)
	} else {
		hold, followHeld = index.HeldOnFollow(sc, ct, *d.SourceRoot, d.IndexRoot, b.skipDirs(id))
		if hold != index.NoHold && !d.Build.FolderEmpty {
			b.s.Reg.UpdateBuild(id, func(lb *libraries.LocalBuild) { lb.FolderEmpty, lb.FolderOther = true, true })
			b.logLib(id, fmt.Sprintf("library %s: its folder %s is empty now, after a write; its index is kept as it was until it has files again or is rebuilt", b.libName(id), *d.SourceRoot))
		}
	}
	empty, other := hold != index.NoHold, hold == index.HoldOther
	if rg == nil && (empty != d.Build.FolderEmpty || other != d.Build.FolderOther) {
		b.s.Reg.UpdateBuild(id, func(lb *libraries.LocalBuild) { lb.FolderEmpty, lb.FolderOther = empty, other })
		if empty && !d.Build.FolderEmpty {
			b.logLib(id, fmt.Sprintf("library %s: its folder %s is empty now; its index is kept as it was until it has files again or is rebuilt", b.libName(id), *d.SourceRoot))
		}
	}
	if empty {
		return []string{}, nil
	}
	// The same rule for a folder in it, such as a drive mounted inside the
	// library's folder: that folder is kept as the last pass indexed it,
	// and the rest syncs as always.
	if rg == nil {
		held := index.HeldFolders(sc, ct, d.IndexRoot)
		sc.Keep(held)
		if !slices.Equal(held, d.Build.HeldFolders) {
			b.s.Reg.UpdateBuild(id, func(lb *libraries.LocalBuild) { lb.HeldFolders = held })
			for _, h := range held {
				if !slices.ContainsFunc(d.Build.HeldFolders, func(w index.HeldFolder) bool { return w.Rel == h.Rel }) {
					b.logLib(id, fmt.Sprintf("library %s: %s is empty now; its part of the index is kept as it was until it has files again or is rebuilt", b.libName(id), filepath.Join(*d.SourceRoot, h.Rel)))
				}
			}
		}
	} else if len(followHeld) > 0 {
		sc.Keep(followHeld)
		var add []index.HeldFolder
		for _, h := range followHeld {
			if !slices.ContainsFunc(d.Build.HeldFolders, func(w index.HeldFolder) bool { return w.Rel == h.Rel }) {
				add = append(add, h)
				b.logLib(id, fmt.Sprintf("library %s: %s is empty now, after a write; its part of the index is kept as it was until it has files again or is rebuilt", b.libName(id), filepath.Join(*d.SourceRoot, h.Rel)))
			}
		}
		if len(add) > 0 {
			b.s.Reg.UpdateBuild(id, func(lb *libraries.LocalBuild) { lb.HeldFolders = append(slices.Clone(lb.HeldFolders), add...) })
		}
	}
	index.OpenIndex(d.IndexRoot, sc.Locked)
	scan := stateOf(sc)
	moved := func(rel string) bool { return saved != nil && ct.Moved(sc, rel) }
	before := scan.clone()
	if saved != nil {
		before = *saved
	}
	// A folder the Studio may not read now, or one kept (Scan.Kept), is
	// kept as it was last indexed: not taken for removed, and not indexed
	// again.
	for _, rel := range sc.Untouched() {
		for _, k := range before.order {
			if k == rel || rel == "" || strings.HasPrefix(k, rel+"/") {
				scan.set(k, before.latest[k])
			}
		}
	}
	if saved == nil {
		b.saveState(id, scan)
	}
	top := before.latest[""] < scan.latest[""] || moved("")
	var changed []string
	for _, rel := range scan.order {
		if rel != "" && (before.latest[rel] < scan.latest[rel] || moved(rel)) {
			changed = append(changed, rel)
		}
	}
	// Folders inside a read-only one that such a build left out: indexed now.
	for _, l := range sc.Locked {
		for _, dd := range l.Dirs {
			rel := dd
			if l.Rel != "" {
				rel = l.Rel + "/" + dd
			}
			if _, in := scan.latest[rel]; in && !exists(filepath.Join(d.IndexRoot, rel, "db.db")) {
				changed = append(changed, rel)
			}
		}
	}
	slices.Sort(changed)
	changed = slices.Compact(changed)
	steps := index.SyncSteps(changed, func(rel string) bool { return exists(filepath.Join(d.IndexRoot, rel, "db.db")) })
	var removed []string
	for _, rel := range before.order {
		if rel == "" {
			continue
		}
		if _, in := scan.latest[rel]; in {
			continue
		}
		// A folder indexed whole again drops what is gone below it.
		inChanged := slices.ContainsFunc(steps, func(st index.SyncStep) bool { return !st.Alone && strings.HasPrefix(rel, st.Rel+"/") })
		if !inChanged {
			removed = append(removed, rel)
		}
	}
	if !top && len(steps) == 0 && len(removed) == 0 && depth == nil && !tidy {
		if !ct.Recorded() {
			ct.Save(sc, nil)
		}
		b.settleDeniedIn(id, *d.SourceRoot, regionIf(partial, rg))
		return []string{}, nil
	}
	done := []string{}
	var failed []string
	next := scan.clone()
	kept := map[string]bool{}
	w := b.work(d, 0, s)
	for _, rel := range removed {
		index.RmTree(filepath.Join(d.IndexRoot, rel))
		done = append(done, rel+" (removed)")
	}
	merged := steps
	if partial {
		// The folders a write touched: what they hold is known, the rest's
		// size is not, so each is indexed as it is.
		for i := range merged {
			merged[i].Covers = []string{merged[i].Rel}
		}
	} else {
		merged = index.MergeSyncSteps(steps, sc)
	}
	for _, st := range merged {
		rel := st.Rel
		var err error
		if st.Alone {
			err = b.indexAlone(w, d, rel, s)
		} else {
			err = b.indexSubtree(w, d, rel, sc, s)
		}
		if err != nil {
			failed = append(failed, rel+": "+err.Error())
			for _, k := range slices.Clone(next.order) {
				if k == rel || (!st.Alone && strings.HasPrefix(k, rel+"/")) {
					kept[k] = true
					if v, had := before.latest[k]; had {
						next.set(k, v)
					} else {
						next.del(k)
					}
				}
			}
			continue
		}
		done = append(done, st.Covers...)
	}
	if top {
		if err := b.indexAlone(w, d, "", s); err != nil {
			failed = append(failed, "(top folder): "+err.Error())
			kept[""] = true
			if v, had := before.latest[""]; had {
				next.set("", v)
			} else {
				next.del("")
			}
		} else {
			done = append(done, "(top folder)")
		}
	}
	b.saveState(id, next)
	ct.Save(sc, func(rel string) bool { return kept[rel] })
	if depth != nil {
		// Shown as updating while it runs; a failure keeps the old record, so
		// the next sync tries again.
		b.s.Reg.UpdateBuild(id, func(lb *libraries.LocalBuild) { lb.State, lb.Pending, lb.HasPending = "updating", strp("depth"), true })
		if err := b.applyDepthChange(w, d, depth, s); err != nil {
			failed = append(failed, "index depth: "+err.Error())
		} else {
			if depth.Lists {
				done = append(done, "(what is left out)")
			} else {
				done = append(done, "(index depth: "+string(s.Depth)+")")
			}
		}
		// Cut off by a stop, it stays 'updating', and the next start finishes it with a sync.
		if !b.stopping.Load() {
			b.s.Reg.UpdateBuild(id, func(lb *libraries.LocalBuild) { lb.State, lb.Pending, lb.HasPending = "ready", nil, true })
		}
		if b.stopping.Load() {
			return done, nil
		}
	}
	if tidy {
		if _, rows, err := index.CleanIndexedText(d.IndexRoot, false, func() bool { return b.stopping.Load() }); err != nil {
			failed = append(failed, "tidying the indexed text: "+err.Error())
		} else {
			index.MarkTextClean(d.IndexRoot)
			if rows > 0 {
				done = append(done, "(indexed text tidied)")
			}
		}
	}
	var c counts
	if partial {
		c = b.settleWrite(d)
	} else {
		c, _ = b.settle(d, nil)
	}
	b.settleDeniedIn(id, *d.SourceRoot, regionIf(partial, rg))
	var errMsg *string
	if len(failed) > 0 {
		e := truncRunes(strings.Join(failed, "; "), 400)
		errMsg = &e
	}
	b.s.Reg.UpdateBuild(id, func(lb *libraries.LocalBuild) {
		lb.Error, lb.BuiltAt, lb.Files, lb.Dirs = errMsg, &c.builtAt, &c.files, &c.dirs
	})
	// A new depth that adds meaning maps soon; a sync's changes, later.
	if len(done) > 0 {
		delay := 10 * time.Minute
		if depth != nil && depth.Meaning {
			delay = 5 * time.Second
		}
		b.remapAfterMeaning(id, s, delay)
		b.extChanged(id)
	}
	return done, nil
}

func (b *builds) builtIDs() []string {
	var out []string
	for _, l := range b.s.Reg.List(b.s.kbLabel(), libraries.Deployment) {
		if l.Build != nil {
			out = append(out, l.ID)
		}
	}
	return out
}

func (b *builds) sweepSec() float64 { return float64(b.s.a.Settings.Effective().SweepIntervalSec) }

// requestSync asks for a library's sync soon, as a change of its depth
// does: after a short wait, behind a build that is running. Only where the
// background sync runs and is not paused.
func (b *builds) requestSync(id string, delay time.Duration) {
	if d := b.s.Reg.AddedDef(id); d == nil || d.Build == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stopping.Load() || !b.syncOn || b.sweepSec() <= 0 {
		return
	}
	if t := b.kicks[id]; t != nil {
		t.Stop()
	}
	b.kicks[id] = time.AfterFunc(delay, func() {
		b.mu.Lock()
		delete(b.kicks, id)
		b.mu.Unlock()
		if !b.begin() {
			return
		}
		defer b.runs.Done()
		b.syncLogged(id)
	})
}

// syncLogged syncs library id and says in the log what it indexed again,
// or why it failed.
func (b *builds) syncLogged(id string) {
	changed, err := b.sync(id)
	if err != nil {
		b.logLib(id, fmt.Sprintf("library %s: sync failed: %s", b.libName(id), err))
	} else if len(changed) > 0 {
		b.logLib(id, fmt.Sprintf("library %s: indexed again %s", b.libName(id), strings.Join(changed, ", ")))
	}
}

// localIndexing is kb.LocalIndexing: the main library's index, and that
// of each library built of a folder here, with the background sync that
// keeps it in step.
func (s *Service) localIndexing(lib kb.Library) (kb.LocalIndex, bool) {
	every := float64(s.a.Settings.Effective().SweepIntervalSec)
	if lib.Primary {
		return kb.LocalIndex{Busy: s.ix().Indexing(), SyncEvery: every, CatchUp: "sync"}, true
	}
	d := s.Reg.AddedDef(lib.ID)
	if !s.a.NodeFree() || d == nil || d.Build == nil || d.CopyOf != nil || d.Bucket != nil || d.ReadThrough != nil {
		return kb.LocalIndex{}, false
	}
	b := s.builds
	b.mu.Lock()
	kicked := b.kicks[lib.ID] != nil
	b.mu.Unlock()
	busy := kicked || b.jobOf(lib.ID) != nil || d.Build.State == "building" || d.Build.State == "updating" || b.following(lib.ID)
	return kb.LocalIndex{Busy: busy, SyncEvery: every, CatchUp: "rebuild"}, true
}

func (b *builds) requestAllSyncs() {
	for _, id := range b.builtIDs() {
		b.requestSync(id, 2*time.Second)
	}
}

// startSync keeps built libraries in step with their folders on the sweep
// interval (0 pauses it), one library at a time, and finishes a build a
// restart interrupted.
func (b *builds) startSync(ctx context.Context) {
	if !b.begin() {
		return
	}
	defer b.runs.Done()
	b.mu.Lock()
	b.syncOn = true
	b.mu.Unlock()
	for _, id := range b.builtIDs() {
		d := b.s.Reg.AddedDef(id)
		if d == nil || d.Build == nil {
			continue
		}
		// A swap a stop cut off between its renames: the old index is put back before anything else.
		if index.RecoverSwap(d.IndexRoot, []string{filepath.Join(d.Build.IndexDir, ".old")}) != "" {
			b.logLib(id, fmt.Sprintf("library %s: restored its index from a swap a stop cut off", b.libName(id)))
		}
		// A file of its own, or of all, that cannot be read is said at
		// once, not first at its first sync.
		b.unreadWaits(id)
		st := d.Build.State
		switch {
		case st == "updating" && d.Build.Pending != nil && *d.Build.Pending == "depth" && exists(filepath.Join(d.IndexRoot, "db.db")):
			// A change of depth a stop cut off: its index is whole, and the depth
			// record was not written, so a sync applies the change again.
			b.s.Reg.UpdateBuild(id, func(lb *libraries.LocalBuild) { lb.State, lb.Pending, lb.HasPending = "ready", nil, true })
			b.logLib(id, fmt.Sprintf("library %s: applying its index depth was interrupted; finishing it", b.libName(id)))
			b.goWork(func() {
				if _, err := b.sync(id); err != nil {
					b.logLib(id, fmt.Sprintf("library %s: sync failed: %s", b.libName(id), err))
				}
			})
		case st == "building" || st == "updating":
			b.logLib(id, fmt.Sprintf("library %s: the build was interrupted; building it again from what was read so far", b.libName(id)))
			b.start(context.Background(), id)
		}
	}
	// A person's bucket library needs its owner's sign-in to go on.
	for _, d := range b.s.Reg.EveryOwned() {
		if d.Build == nil || d.Build.State != "building" && d.Build.State != "updating" {
			continue
		}
		index.RecoverSwap(d.IndexRoot, []string{filepath.Join(d.Build.IndexDir, ".old")})
		if b.s.storedKey(d.Owner) != "" {
			b.start(context.Background(), d.ID)
			continue
		}
		st := b.s.Reg.BucketState(d.ID)
		st.Waits = true
		b.s.Reg.WriteBucketState(d.ID, st)
		state := "failed"
		if exists(filepath.Join(d.IndexRoot, "db.db")) {
			state = "ready"
		}
		b.s.Reg.UpdateBuild(d.ID, func(lb *libraries.LocalBuild) { lb.State = state })
	}
	wait := func() time.Duration { return time.Duration(max(b.sweepSec(), 60) * float64(time.Second)) }
	t := time.NewTimer(wait())
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-b.ctx.Done():
			return
		case <-t.C:
		}
		if b.sweepSec() > 0 {
			for _, id := range b.builtIDs() {
				if ctx.Err() != nil || b.ctx.Err() != nil {
					return
				}
				if b.jobOf(id) != nil {
					continue
				}
				b.syncLogged(id)
			}
		}
		t.Reset(wait())
	}
}

// stopWait is how long stop waits for the work it cut off to end.
const stopWait = 20 * time.Second

// begin counts work in the libraries' folders that stop waits for, and is
// false once stop has begun: that work does not start.
func (b *builds) begin() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stopping.Load() {
		return false
	}
	b.runs.Add(1)
	return true
}

// goWork runs fn in the background as work stop waits for; false, and fn
// does not run, once stop has begun.
func (b *builds) goWork(fn func()) bool {
	if !b.begin() {
		return false
	}
	go func() {
		defer b.runs.Done()
		fn()
	}()
	return true
}

// stop ends the programs of every library build as the server stops, and
// returns once that work and the registry's background probes and counts
// have ended (up to stopWait), so none of it writes in the index folder
// after the server let go of it (app.Drain releases the index lock after
// the stop hooks, for a restarted Studio to take). Their state stays
// 'building' or 'updating', so the next start resumes them. Returns how
// many builds were running.
func (b *builds) stop() int {
	n := b.cut()
	b.waitCut()
	return n
}

// cut is stop's first half, which the Studio's stop runs with the other
// stop hooks (app.OnStopWait): no build starts any more, those running
// are cut off, and the registry starts no probe or count. Returns how many
// builds were running.
func (b *builds) cut() int {
	b.mu.Lock()
	b.stopping.Store(true)
	for _, t := range b.kicks {
		t.Stop()
	}
	b.kicks = map[string]*time.Timer{}
	b.cutAt = time.Now()
	b.mu.Unlock()
	n := 0
	for _, id := range b.builtIDs() {
		if b.jobOf(id) != nil {
			n++
		}
	}
	for _, d := range b.s.Reg.EveryOwned() {
		if b.jobOf(d.ID) != nil {
			n++
		}
	}
	b.cancel()
	b.s.Reg.StopBackground()
	return n
}

// waitCut is stop's second half: it waits, up to stopWait from cut, for
// the work cut off and the registry's probes and counts to end.
func (b *builds) waitCut() {
	b.mu.Lock()
	deadline := b.cutAt.Add(stopWait)
	b.mu.Unlock()
	done := make(chan struct{})
	go func() {
		b.runs.Wait()
		close(done)
	}()
	ended := true
	select {
	case <-done:
	case <-time.After(time.Until(deadline)):
		ended = false
	}
	// The probes and counts a build or sync started write library-caps.json.
	if !b.s.Reg.Close(time.Until(deadline)) || !ended {
		b.s.a.Log.Warn("libraries: work in the library folders was still running " + stopWait.String() + " after the stop")
	}
}
