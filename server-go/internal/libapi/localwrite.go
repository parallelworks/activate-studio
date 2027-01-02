package libapi

import (
	"context"
	"net/http"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/appstore"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
	"github.com/parallelworks/activate-studio/server-go/internal/sessions"
	"github.com/parallelworks/activate-studio/server-go/internal/staging"
	"github.com/parallelworks/activate-studio/server-go/internal/transfers"
)

// A library the Studio builds of a folder on this computer may be written
// here on a Studio nobody signs in to (libraries.WriteChoice, kb.LocalFiles).
// Its index follows each write at once, of the folders the write touched
// alone, and joined with the writes that come close after it (followWrite). A
// write in one library here also reaches every other index here that holds
// the same files: the main library's, and another library's of a folder
// inside or around it (alsoHeld).

// followWait is how long a write waits for those that come close after
// it, so that they are indexed in one run.
var followWait = 300 * time.Millisecond

// region is the folders of a library a sync reads: alone, each folder's
// own files and the folders in it as names (shallow), and whole, with
// everything below (deep). A deep path no longer there is taken as gone.
type region struct {
	shallow, deep []string
}

func (rg *region) add(rel string) {
	rel = strings.Trim(path.Clean("/"+rel), "/")
	if rel != "" && !slices.Contains(rg.deep, rel) {
		rg.deep = append(rg.deep, rel)
	}
	parent := strings.Trim(path.Dir("/"+rel), "/")
	if !slices.Contains(rg.shallow, parent) {
		rg.shallow = append(rg.shallow, parent)
	}
}

// regionIf is rg where the sync read only it, else nil.
func regionIf(partial bool, rg *region) *region {
	if partial {
		return rg
	}
	return nil
}

func under(rel, dir string) bool {
	return dir == "" || rel == dir || strings.HasPrefix(rel, dir+"/")
}

// scanRegion is a scan of the library at root made of the last sync's
// record, with the folders rg names read again. A folder the record does
// not have is read whole from its topmost new folder, so the index never
// has a folder without the one above it.
func (b *builds) scanRegion(id, root string, before syncState, ct index.Ctimes, rg region) index.Scan {
	skip := b.skipDirs(id)
	passOver := map[string]bool{}
	for _, s := range skip {
		passOver[s] = true
	}
	usable := func(rel string) bool {
		if rel == "" {
			return true
		}
		for _, part := range strings.Split(rel, "/") {
			if passOver[part] || staging.Name(part) {
				return false
			}
		}
		return true
	}
	known := func(rel string) bool { _, ok := before.latest[rel]; return ok }
	var shallow, deep []string
	addDeep := func(rel string) {
		if !slices.ContainsFunc(deep, func(d string) bool { return under(rel, d) }) {
			deep = slices.DeleteFunc(deep, func(d string) bool { return under(d, rel) })
			deep = append(deep, rel)
		}
	}
	climb := func(rel string) string {
		top := ""
		for q := rel; q != "" && !known(q); q = strings.Trim(path.Dir("/"+q), "/") {
			top = q
		}
		return top
	}
	for _, rel := range rg.deep {
		if !usable(rel) {
			continue
		}
		if top := climb(rel); top != "" {
			rel = top
		}
		addDeep(rel)
		shallow = append(shallow, strings.Trim(path.Dir("/"+rel), "/"))
	}
	for _, rel := range rg.shallow {
		if !usable(rel) {
			continue
		}
		if top := climb(rel); top != "" {
			addDeep(top)
			rel = strings.Trim(path.Dir("/"+top), "/")
		}
		shallow = append(shallow, rel)
	}
	slices.Sort(shallow)
	shallow = slices.Compact(shallow)

	sc := index.Scan{Latest: map[string]int64{}, Ctime: map[string]int64{}, Ino: map[string]uint64{}, Mounts: map[string]index.Mount{}, Files: map[string]int{}, Denied: []string{}}
	set := func(k string, latest, ctime int64, ino uint64, mount index.Mount, files int) {
		if _, had := sc.Latest[k]; !had {
			sc.Order = append(sc.Order, k)
		}
		sc.Latest[k], sc.Ctime[k], sc.Ino[k], sc.Mounts[k], sc.Files[k] = latest, ctime, ino, mount, files
	}
	inDeep := func(k string) bool { return slices.ContainsFunc(deep, func(d string) bool { return under(k, d) }) }
	for _, k := range before.order {
		if inDeep(k) {
			continue
		}
		c, ino := ct.Of(k)
		set(k, before.latest[k], c, ino, ct.MountOf(k), 0)
	}
	join := func(rel, k string) string {
		switch {
		case rel == "":
			return k
		case k == "":
			return rel
		}
		return rel + "/" + k
	}
	take := func(rel string, part index.Scan) {
		for _, k := range part.Order {
			set(join(rel, k), part.Latest[k], part.Ctime[k], part.Ino[k], part.MountOf(k), part.Files[k])
		}
		for _, k := range part.Denied {
			sc.Denied = append(sc.Denied, join(rel, k))
			b.deny(id, filepath.Join(root, filepath.FromSlash(join(rel, k))))
		}
		for _, l := range part.Locked {
			l.Rel = join(rel, l.Rel)
			sc.Locked = append(sc.Locked, l)
		}
	}
	for _, rel := range shallow {
		if inDeep(rel) {
			continue
		}
		take(rel, index.ScanOne(filepath.Join(root, filepath.FromSlash(rel)), skip))
	}
	for _, rel := range deep {
		take(rel, index.ScanLatest(filepath.Join(root, filepath.FromSlash(rel)), skip))
	}
	return sc
}

// follower joins the writes to one library into runs of its sync.
type follower struct {
	mu      sync.Mutex
	pending map[string]*region
	running map[string]bool
	idle    sync.Cond
}

// followWrite has library id's index follow a write at rels, soon: writes that
// come within followWait of it, or while it runs, are joined into the next
// run. The write's answer never waits for it.
func (b *builds) followWrite(id string, rels []string) {
	f := &b.followers
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pending == nil {
		f.pending, f.running = map[string]*region{}, map[string]bool{}
		f.idle.L = &f.mu
	}
	rg := f.pending[id]
	if rg == nil {
		rg = &region{}
		f.pending[id] = rg
	}
	for _, rel := range rels {
		rg.add(rel)
	}
	if f.running[id] {
		return
	}
	f.running[id] = true
	if !b.goWork(func() { b.followRuns(id) }) {
		delete(f.running, id)
		delete(f.pending, id)
		f.idle.Broadcast()
	}
}

func (b *builds) followRuns(id string) {
	f := &b.followers
	for {
		time.Sleep(followWait)
		f.mu.Lock()
		rg := f.pending[id]
		delete(f.pending, id)
		if rg == nil || b.stopping.Load() {
			delete(f.running, id)
			f.idle.Broadcast()
			f.mu.Unlock()
			return
		}
		f.mu.Unlock()
		if id == libraries.PrimaryID {
			b.followMain(rg)
			continue
		}
		start := time.Now()
		changed, err := b.syncIn(id, rg)
		switch {
		case err != nil:
			b.logLib(id, "library "+b.libName(id)+": following a write failed: "+err.Error())
		case len(changed) > 0:
			b.logLib(id, "library "+b.libName(id)+": indexed again after a write, in "+time.Since(start).Round(time.Millisecond).String()+": "+strings.Join(changed, ", "))
		}
	}
}

// followMain re-indexes the main library where rg's writes, made through
// another library here, touched it: the top-level folders they are in,
// and its own files where one is at the top or holds it all.
func (b *builds) followMain(rg *region) {
	var roots []string
	top := slices.Contains(rg.shallow, "")
	for _, rel := range rg.deep {
		if i := strings.IndexByte(rel, '/'); i >= 0 {
			roots = append(roots, rel[:i])
		}
	}
	slices.Sort(roots)
	roots = slices.Compact(roots)
	if _, err := kb.ReindexRoots(b.ctx, kb.ProviderIndexer{A: b.s.a}, roots, top); err != nil {
		b.s.a.Log.Warn("files: the main library's index did not follow a write in another library", "err", err.Error())
	}
}

// followed waits until no write to library id is waiting for its index;
// the tests use it.
func (b *builds) followed(id string) {
	f := &b.followers
	f.mu.Lock()
	defer f.mu.Unlock()
	for f.running[id] {
		f.idle.Wait()
	}
}

func (b *builds) following(id string) bool {
	f := &b.followers
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running[id]
}

// localRoots are the folders of the libraries built here.
func (s *Service) localRoots() []string {
	var out []string
	for _, d := range s.Reg.AddedDefs() {
		if d.Build != nil && d.CopyOf == nil && d.Bucket == nil && d.SourceRoot != nil && *d.SourceRoot != "" {
			out = append(out, *d.SourceRoot)
		}
	}
	return out
}

// heldIn is p's path in dir where p is inside dir or dir itself (""),
// by real paths.
func heldIn(p, dir string) (string, bool) {
	rel, err := filepath.Rel(dir, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	if rel == "." {
		rel = ""
	}
	return filepath.ToSlash(rel), true
}

// alsoHeld has every index here other than the library from's that holds
// one of the paths abs (files and folders a write touched) follow it: the
// main library's re-indexes what covers them, a library built here syncs
// them, and one whose whole folder is inside a path syncs all of it.
func (s *Service) alsoHeld(from string, abs []string) {
	if len(abs) == 0 {
		return
	}
	real := make([]string, len(abs))
	for i, p := range abs {
		real[i] = realOr(p)
	}
	if from != libraries.PrimaryID && kb.Default != nil && kb.Default.A == s.a {
		main := realOr(s.a.Cfg.KBRoot)
		var rels []string
		for _, p := range real {
			if rel, ok := heldIn(p, main); ok {
				rels = append(rels, rel)
			} else if _, ok := heldIn(main, p); ok {
				rels = append(rels, "")
			}
		}
		// Joined as a library's writes are, one run at a time.
		if len(rels) > 0 {
			s.builds.followWrite(libraries.PrimaryID, rels)
		}
	}
	for _, d := range s.Reg.AddedDefs() {
		if d.ID == from || d.Build == nil || d.CopyOf != nil || d.Bucket != nil || d.SourceRoot == nil || *d.SourceRoot == "" {
			continue
		}
		root := realOr(*d.SourceRoot)
		var rels []string
		for _, p := range real {
			if rel, ok := heldIn(p, root); ok {
				rels = append(rels, rel)
			} else if _, ok := heldIn(root, p); ok {
				rels = append(rels, "")
			}
		}
		if len(rels) > 0 {
			s.builds.followWrite(d.ID, rels)
		}
	}
}

// libFolder is a library's folder as localHolds reads it, once for a
// call: where it really is, and where its path, as the library was given
// it, and each folder above in that path are (appstore.Given), so a link
// the path goes through is known.
type libFolder struct {
	label  string
	main   bool // the main library
	pinned bool // the deployment's
	real   string
	given  []string // the path's, then each folder's above it
}

func folderOf(label, root string) libFolder {
	f := libFolder{label: label, real: appstore.Real(root)}
	for q := filepath.Clean(root); ; q = filepath.Dir(q) {
		if filepath.Dir(q) == q {
			break
		}
		f.given = append(f.given, appstore.Given(q))
	}
	return f
}

func samePath(a, b string) bool { return appstore.Within(a, b) && appstore.Within(b, a) }

// takes says whether taking away abs, a folder or a link, takes f's folder
// away. A folder does where f's folder is in it or is it, or f's path goes
// through it; a link only where f's path goes through the link, since a
// link to the folder is changed alone. is says abs is f's folder itself.
func (f libFolder) takes(abs string, link bool) (is, takes bool) {
	if link {
		at := appstore.Given(abs)
		for i, g := range f.given {
			if samePath(g, at) {
				return i == 0, true
			}
		}
		return false, false
	}
	real := appstore.Real(abs)
	if appstore.Within(f.real, real) {
		return samePath(f.real, real), true
	}
	for _, g := range f.given {
		if appstore.Within(g, real) {
			return false, true
		}
	}
	return false, false
}

// localHolds is kb.LocalHooks.Holds: for one call in lib, whether a folder
// or link it takes away is or holds the main library's folder or another
// library's here: one the Studio builds or connects, or one the deployment
// gives, which are listed for everyone. The folders are read once.
func (s *Service) localHolds(lib kb.Library, who *auth.User) func(abs string, link bool) string {
	var folders []libFolder
	if lib.ID != libraries.PrimaryID && s.a.Cfg.KBRoot != "" {
		f := folderOf(s.kbLabel(), s.a.Cfg.KBRoot)
		f.main = true
		folders = append(folders, f)
	}
	for _, g := range []struct {
		defs   []libraries.Def
		pinned bool
	}{{s.Reg.PinnedDefs(), true}, {s.Reg.AddedDefs(), false}} {
		for _, d := range g.defs {
			if d.ID == lib.ID || d.CopyOf != nil || d.Bucket != nil || d.ReadThrough != nil || d.SourceRoot == nil || *d.SourceRoot == "" {
				continue
			}
			label := d.Label
			if strings.TrimSpace(label) == "" {
				label = d.ID
			}
			f := folderOf(label, *d.SourceRoot)
			f.pinned = g.pinned
			folders = append(folders, f)
		}
	}
	// With sign-in, the administrators remove a library: one of them is
	// told to, anyone else that they do.
	remove := " Remove that library first, in Settings, Indexing, Libraries."
	if s.a.Cfg.AuthEnabled() && !adminOf(who) {
		remove = " Its administrators remove that library first, in Settings, Indexing, Libraries."
	}
	return func(abs string, link bool) string {
		for _, f := range folders {
			is, takes := f.takes(abs, link)
			switch {
			case !takes:
				continue
			case f.main:
				return "This folder holds " + f.label + ", the main library of this Studio. Change its folder first."
			}
			what := "This folder holds " + f.label + ", a library of this Studio."
			if is {
				what = "This folder is the folder of " + f.label + ", a library of this Studio."
			}
			if f.pinned {
				return what + " It is set by the deployment, so it is not renamed, moved or deleted here."
			}
			return what + remove
		}
		return ""
	}
}

// adminOf says whether who administers this Studio, as their sign-in
// tells (mainlib.Admin).
func adminOf(who *auth.User) bool {
	if who == nil {
		return false
	}
	p := mainlib.Person{AuthEnabled: true, ID: who.ID, Username: who.Username, Groups: who.Groups}
	if e, ok := who.Claims["email"].(string); ok {
		p.Email = e
	}
	return mainlib.Admin(p)
}

// localFollow is kb.LocalFollow: lib's own index follows rels, and so does
// every other index here that holds them.
func (s *Service) localFollow(lib kb.Library, rels []string) {
	if !lib.Local || lib.SourceRoot == "" {
		return
	}
	mainlib.Wrote("", lib.ID, false)
	s.builds.followWrite(lib.ID, rels)
	abs := make([]string, 0, len(rels))
	for _, rel := range rels {
		abs = append(abs, filepath.Join(lib.SourceRoot, filepath.FromSlash(strings.Trim(rel, "/"))))
	}
	s.alsoHeld(lib.ID, abs)
}

// mainFollowed is kb.MainFollowed: a write in the main library reaches the
// other indexes here that hold the same files.
func (s *Service) mainFollowed(rels []string, top bool) {
	abs := make([]string, 0, len(rels)+1)
	for _, rel := range rels {
		abs = append(abs, filepath.Join(s.a.Cfg.KBRoot, filepath.FromSlash(rel)))
	}
	if top {
		// The main folder's own files: the libraries inside it are not
		// touched, but one around it is.
		for _, d := range s.Reg.AddedDefs() {
			if d.SourceRoot != nil {
				if _, ok := heldIn(realOr(s.a.Cfg.KBRoot), realOr(*d.SourceRoot)); ok {
					abs = append(abs, s.a.Cfg.KBRoot)
					break
				}
			}
		}
	}
	s.alsoHeld(libraries.PrimaryID, abs)
}

// localLanded is kb.LocalLanded: files a transfer wrote in, or removed
// from, a library here that the person writes in.
func (s *Service) localLanded(id string, rels []string) {
	l, err := s.Reg.Get(context.Background(), id, s.kbLabel(), libraries.ViewerOf(""))
	if err != nil || !l.Local {
		return
	}
	s.localFollow(ToKB(l), rels)
}

// wireLocalWrite sets what kb needs to write in a library built here.
func (s *Service) wireLocalWrite() {
	kb.SetLocalHooks(&kb.LocalHooks{
		Allowed:      func() bool { return !s.a.Cfg.AuthEnabled() },
		Follow:       s.localFollow,
		Holds:        s.localHolds,
		Roots:        s.localRoots,
		MainFollowed: s.mainFollowed,
		Landed:       s.localLanded,
		Writable: func(id string) bool {
			d := s.Reg.AddedDef(id)
			return d != nil && d.Write && libraries.LocalWriteOffered(*d, false, s.a.Cfg.AuthEnabled()) &&
				libraries.FolderWriteWhy(*d.SourceRoot) == ""
		},
		Held: s.Reg.HeldWhy, HeldAt: s.Reg.HeldWhyAt,
	})
}

// settleWrite is settle after a write: the caches that remember the old
// tree, and the counts, with no probe of what the index supports, which a
// write does not change.
func (b *builds) settleWrite(d *libraries.Def) counts {
	search.InvalidateDbList()
	search.InvalidateCounts()
	// And the counts Status shows of this library (GET /api/kb/stats), kept
	// ten minutes; the others' stay.
	kb.ForgetCounts(d.IndexRoot)
	var c counts
	if st, err := b.s.Engine.TreeStats(b.ctx, d.IndexRoot, ""); err == nil {
		c.files, c.dirs = int64(st.Files), int64(st.Dirs)
	} else if d.Build != nil && d.Build.Files != nil && d.Build.Dirs != nil {
		c.files, c.dirs = *d.Build.Files, *d.Build.Dirs
	}
	// Its index has the change now: what pages show of it is read again.
	mainlib.Wrote("", d.ID, false)
	c.builtAt = time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	return c
}

// ---- the choice ----

// writeCheck is what Add a library says of writing in a folder: whether it
// may be chosen, and why not.
type writeCheck struct {
	Offered bool   `json:"offered"`
	Why     string `json:"why,omitempty"`
}

// overlap is a library here whose folder holds the folder, or is inside it.
type overlap = libraries.Overlap

// withPlace is v, for a copy library, with which place its location is where
// another has its name too.
func (s *Service) withPlace(ctx context.Context, v libraries.SettingsLibrary) libraries.SettingsLibrary {
	if v.CopyOf == nil || v.CopyOf.Label == "" {
		return v
	}
	xs := transfers.Of(s.a)
	if o, ok := xs.OwnerViewer(); ok {
		v.CopyOf.Which = xs.Named(ctx, o).Which(v.CopyOf.Location, v.CopyOf.Label)
	}
	return v
}

// withOverlap is v with the other libraries here its folder is in or
// holds, for a library built here of a folder on this computer: its card
// says them as Add a library did.
func (s *Service) withOverlap(v libraries.SettingsLibrary) libraries.SettingsLibrary {
	if v.Build == nil || v.Site != nil || v.SourceRoot == nil || *v.SourceRoot == "" || v.Bucket != nil || v.CopyOf != nil {
		return v
	}
	for _, o := range s.overlaps(*v.SourceRoot) {
		if o.Library != v.ID {
			v.Overlap = append(v.Overlap, o)
		}
	}
	return v
}

func (s *Service) checkWrite(src string, made bool) writeCheck {
	c := writeCheck{Offered: true}
	switch {
	case appstore.Store(src) != "":
		c.Why = appstore.Store(src)
	case !made:
		c.Why = libraries.FolderWriteWhy(src)
	default:
		// A folder made when it is added is the account's.
		c.Why = libraries.FolderWriteWhy(existingAncestor(src))
	}
	c.Offered = c.Why == ""
	return c
}

// overlaps are the libraries here whose folder holds src, is inside it, or
// is it, whatever may be written: Add says so.
func (s *Service) overlaps(src string) []overlap {
	out := []overlap{}
	real := realOr(src)
	check := func(id, label, root string, writable bool) {
		root = realOr(root)
		change := ""
		if writable {
			change = ", where you can change its files"
		}
		if rel, ok := heldIn(real, root); ok && rel == "" {
			out = append(out, overlap{Library: id, Label: label, Path: "", In: true, Text: "This folder is " + label + " already" + change + "."})
		} else if ok {
			out = append(out, overlap{Library: id, Label: label, Path: rel, In: true, Text: "This folder is in " + label + " already" + change + "."})
		} else if rel, ok := heldIn(root, real); ok {
			out = append(out, overlap{Library: id, Label: label, Path: rel, Text: "This folder holds " + label + ", which is indexed already."})
		}
	}
	check(libraries.PrimaryID, s.kbLabel(), s.a.Cfg.KBRoot, true)
	for _, l := range s.Reg.List(s.kbLabel(), libraries.ViewerOf("")) {
		if l.Primary || l.SourceRoot == "" || l.Site != "" || l.Bucket != nil {
			continue
		}
		check(l.ID, l.Label, l.SourceRoot, l.Local)
	}
	return out
}

// setWrite is PUT /api/libraries/{id}/write {write}: Read and write, or
// Read only, for a library built here of a folder on this computer, on a
// Studio nobody signs in to.
func (s *Service) setWrite(w http.ResponseWriter, r *http.Request) error {
	if s.otherSite(r) {
		return apierr.New(403, "A page of another site cannot change your libraries."+sessions.OtherSiteRemedy)
	}
	if !s.localBuildOffered(r) || s.a.Cfg.AuthEnabled() {
		return apierr.New(403, "Only a library of a folder on this computer, on a Studio nobody signs in to, can be changed here.")
	}
	body, err := reqbody.Read(r)
	if err != nil {
		return err
	}
	on, ok := body.Get("write").(bool)
	if !ok {
		return apierr.New(400, "write: true or false")
	}
	id := r.PathValue("id")
	d := s.Reg.AddedDef(id)
	if d == nil || !libraries.LocalWriteOffered(*d, false, false) {
		return apierr.New(404, "%s is not a library the Studio built of a folder on this computer", id)
	}
	if on {
		if why := libraries.FolderWriteWhy(*d.SourceRoot); why != "" {
			return apierr.New(409, "%s", why)
		}
	}
	s.Reg.ModifyAdded(id, func(d *libraries.Def) { d.Write = on })
	lib, err := s.settingsLibrary(r.Context(), id)
	if err != nil {
		return err
	}
	apierr.JSON(w, 200, struct {
		Library libraries.SettingsLibrary `json:"library"`
	}{lib})
	return nil
}
