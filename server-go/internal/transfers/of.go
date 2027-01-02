package transfers

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/appstore"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/mcpclient"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

var (
	ofMu sync.Mutex
	ofs  = map[*app.App]*Service{}
)

// Of is a's one transfer service, made on first use, for the routes and
// for the chat tools (Locations, Browse, Plan, Hold, Approve, Deny, Start,
// Get, List, Cancel, OnEnd).
func Of(a *app.App) *Service {
	ofMu.Lock()
	defer ofMu.Unlock()
	if s := ofs[a]; s != nil {
		return s
	}
	pool, _ := libraries.SharedRemote(a)
	p := platform.Of(a)
	mcp := mcpclient.New(func() []json.RawMessage { return a.Settings.Effective().McpServers })
	runner := PoolRunner{pool}
	s := New(Deps{
		IndexBase: a.Cfg.IndexBase, Getenv: os.Getenv, Log: a.Log,
		Runner:        runner,
		Shell:         runner.RemoteShell,
		Libraries:     func(ctx context.Context, v Viewer) []LibraryLoc { return libraryLocs(a, runner, v) },
		LibrariesRead: func(v Viewer) bool { return libraries.Of(a).ListRead(libViewer(v)) },
		Machine: func(site string) string {
			if !remote.IsSSH(site) {
				return ""
			}
			if h := pool.ReachedHost(site); h != nil {
				return h.Label
			}
			return ""
		},
		Clusters: func(ctx context.Context, v Viewer) ([]string, error) {
			sites, err := (&agentsites.Sites{P: p}).ListSites(ctx, v.Key, v.AuthOn)
			if err != nil {
				return nil, err
			}
			var out []string
			for _, o := range sites {
				if k, _ := o.Get("kind"); k == "cluster" {
					if n, ok := o.Get("name"); ok {
						out = append(out, jsonv.String(n))
					}
				}
			}
			return out, nil
		},
		Settings: FileSettings{a.Settings},
		Index:    kbIndex{a},
		// Read at call time: the libraries track sets them after this.
		SpaceChanged: func(v Viewer, root string) {
			if f := a.Providers.SpaceChanged; f != nil {
				f(v.ID, v.AuthOn, v.Key, root)
			}
		},
		SpaceAccount: func(ctx context.Context, v Viewer, root string) error {
			if f := a.Providers.SpaceAccount; f != nil {
				return f(ctx, v.ID, v.AuthOn, v.Key, root)
			}
			return nil
		},
		Conduit: MCPConduit{mcp},
		Home:    homeDir(),
	})
	s.viewerFor = func(owner string) Viewer {
		auth := a.Cfg.AuthEnabled()
		key := ""
		if !auth {
			key = (&agentsites.Sites{P: p}).AgentKey("", false)
		} else {
			if f := a.Providers.SignInKey; f != nil {
				key = f(owner)
			}
			if key == "" && a.Providers.PersonalCred != nil {
				if k, base, ok := a.Providers.PersonalCred(owner, ""); ok && base == "" {
					key = k
				}
			}
		}
		return Viewer{ID: owner, AuthOn: auth, Key: key}
	}
	s.FoldersOn = a.FolderGateOn
	ofs[a] = s
	return s
}

// ViewerOf is the request's viewer: the signed-in user (401 when sign-in
// is on and nobody is), with the platform key their clusters are reached
// with.
func ViewerOf(a *app.App, r *http.Request) (Viewer, error) {
	p := platform.Of(a)
	v, err := p.ViewerOf(r)
	if err != nil {
		var ne *app.NodeError
		if errors.As(err, &ne) && ne.Status == http.StatusUnauthorized {
			return Viewer{}, apierr.New(401, "authentication required")
		}
		return Viewer{}, err
	}
	if v.AuthEnabled && v.UserID() == "" {
		return Viewer{}, apierr.New(401, "authentication required")
	}
	own := ""
	if v.UserID() != "" || !v.AuthEnabled {
		own = v.PlatformKey()
	}
	out := Viewer{ID: v.UserID(), Account: mainlib.Account(r), AuthOn: v.AuthEnabled, Key: (&agentsites.Sites{P: p}).AgentKey(own, v.AuthEnabled)}
	if u := auth.UserOf(r); u != nil && u.ID == out.ID {
		out.User = u
	}
	if write, add, why := mainlib.Access(a, r); !write {
		out.MainReadOnly, out.MainAddOnly = why, add
	}
	return out, nil
}

// libViewer is the viewer as the library registry takes it.
func libViewer(v Viewer) libraries.Viewer {
	if v.AuthOn && v.ID == "" {
		return libraries.Deployment
	}
	return libraries.ViewerOf(v.ID)
}

type viewerKeys struct{ key string }

func (k viewerKeys) KeyOf(string) string { return k.key }

// readThroughOff is why a library's originals host is not used with
// sign-in on (libapi's ReadThroughSingleUser, in this page's words).
const readThroughOff = "its files are read through another host with the ssh keys of the account the Studio runs as, which a Studio with sign-in on does not lend"

// libraryLocs is each library the viewer can read, with where its files
// are: the main folder and folders on this computer, a library on another
// system at its own host, else the host named for reading its originals.
func libraryLocs(a *app.App, run Runner, v Viewer) []LibraryLoc {
	reg := libraries.Of(a)
	var out []LibraryLoc
	for _, l := range reg.List(a.Settings.Effective().KbLabel, libViewer(v)) {
		x := LibraryLoc{ID: l.ID, Label: l.Label, Indexed: l.Primary || l.Caps.Index, Reindexed: l.Primary || l.Local, Personal: l.Personal(), Refresh: libraryRefresh(l)}
		by := AccessNone
		switch {
		case l.SourceRoot != "" && l.Local:
			// A library built here that is written here: never in an app's
			// store, nor taking away one or another library's folder.
			id, root := l.ID, l.SourceRoot
			x.FS, by = &LocalFS{Dir: root, Refuse: appstore.Store}, AccessHere
			x.Keep = kb.LocalKeeper(id, root, v.who())
		case l.SourceRoot != "" && l.Primary:
			// The main library: never taking away an app's store, or a
			// folder that is or holds another library's.
			root := l.SourceRoot
			x.FS, by = &LocalFS{Dir: root}, AccessHere
			x.Keep = kb.LocalKeeper(libraries.PrimaryID, root, v.who())
		case l.SourceRoot != "":
			// Any other folder here, which follows its card
			// (LibraryWritable).
			x.FS, by = &LocalFS{Dir: l.SourceRoot}, AccessHere
		case l.Site != "":
			t, err := reg.Users().Target(l.IndexRoot, viewerKeys{v.Key}, remote.SSHSite)
			x.Site = sshOnly(l.Site)
			if t != nil {
				x.Site, x.Folder = sshOnly(t.Site), t.SourceRoot
			}
			switch {
			case err != nil:
				x.Why = messageOf(err)
			case t == nil || t.SourceRoot == "":
				x.Why = "the library's folder on its host is not known"
			case t.Def.Shell != nil && !*t.Def.Shell:
				x.Why = remote.NoShell(t.Site)
			default:
				x.FS = userFS(run, t, l, a.Providers)
				if l.Space || l.Mine {
					x.Space = l.IndexRoot
				}
				// A library over ssh is reached with the server account's
				// keys (sign-in off only); any other with the viewer's key.
				by = AccessServer
				if t.Key != "" {
					by = AccessViewer
				}
			}
		}
		if x.FS == nil && l.ReadThrough != nil {
			rt := l.ReadThrough
			root := ""
			if rt.Root != nil {
				root = *rt.Root
			}
			port := 0
			if rt.Port != nil {
				port = *rt.Port
			}
			site, err := remote.SSHSite(rt.Destination, port, rt.SSHOptions)
			// The originals host stands in when the library's own host or
			// folder is not known.
			if err == nil && (x.Site == "" || (x.Folder == "" && root != "")) {
				x.Site, x.Folder = site, root
			}
			switch {
			case v.AuthOn:
				x.Why = readThroughOff
			case err != nil:
				x.Why = messageOf(err)
			case root == "":
				x.Why = "the library's folder on its originals host is not known: name it in Settings, Indexing, Libraries"
			default:
				// The server account's ssh keys, lent only with sign-in off.
				x.FS, by = &RemoteFS{R: run, SiteID: site, Dir: root, Name: remote.SiteName(site)}, AccessServer
			}
		}
		x.Writable, x.ReadOnly = LibraryWritable(l.Writable, by, v.AuthOn)
		if x.ReadOnly == HereReadOnly {
			x.ReadOnly = hereReadOnly(l)
		}
		if why := libraryReadOnly(l, v); why != "" {
			x.Writable, x.ReadOnly = false, why
		} else if l.Primary && v.MainAddOnly {
			x.AddOnly = x.Writable
		}
		// A folder found empty that is not the one indexed, or the main
		// folder not there: nothing lands in it (libraries.Registry.HeldWhy).
		if why := reg.HeldWhy(l.ID); why != "" && l.Site == "" {
			x.Writable, x.AddOnly, x.ReadOnly = false, false, said(why)
		}
		// A folder in it kept the same way takes nothing either; the rest
		// of the library does (libraries.Registry.HeldWhyAt).
		if l.Site == "" && l.SourceRoot != "" {
			id := l.ID
			x.Lands = func(rel string) string { return reg.HeldWhyAt(id, rel) }
		}
		if l.CopyOf != nil {
			// Studio's next look at its location would remove what lands here.
			x.Writable, x.ReadOnly = false, copyReadOnly(l.CopyOf)
		}
		if l.Bucket != nil {
			// Its objects are in the remote, which Transfers lists itself.
			x.Writable, x.ReadOnly = false, bucketReadOnly(l.Bucket)
			if x.FS == nil {
				x.Why = bucketReadOnly(l.Bucket)
			}
		}
		if x.FS == nil && x.Why == "" {
			x.Why = "Studio has only its index, not its files"
		}
		out = append(out, x)
	}
	return out
}

// userFS is a person's library on one of their systems, written as in the
// Library: in a space, what lands is closed to other accounts unless its
// folder is open to them, and no write goes through a link. A library the
// viewer built is written as them the same way, without the space's
// closing. Every write runs through the write helper there; where it cannot
// run, the folder is checked at each write, apart from those its owner
// shared it with.
func userFS(run Runner, t *libraries.Target, l libraries.Library, p app.Providers) *RemoteFS {
	fs := &RemoteFS{R: run, SiteID: t.Site, KeyText: t.Key, Dir: t.SourceRoot, Name: remote.SiteName(t.Site), Private: l.Space, NoLinks: l.Mine, Own: l.Own}
	if t.Def.Writes() && p.LibraryWriter != nil {
		fs.Writer = func(ctx context.Context) WriteTool { return p.LibraryWriter(ctx, l.IndexRoot, t.Site, t.Key) }
		if p.WriteShares != nil {
			fs.Shared = p.WriteShares(l.IndexRoot)
		}
	}
	return fs
}

// hereReadOnly is why a folder library on this computer is read only for
// transfers with sign-in off, as its card says it.
func hereReadOnly(l libraries.Library) string {
	switch c := l.WriteChoice; {
	case c != nil && c.Why != "":
		// An app's store, or a folder the account cannot write.
		return said(c.Why)
	case c != nil:
		return ChosenReadOnly
	case l.Build == nil:
		return "it is an index connected as it is, which Studio searches and never writes in"
	case l.Pinned:
		return "it is set by the deployment, which keeps it Read only"
	}
	return HereReadOnly
}

// said is a sentence as words that follow "is read only: ".
func said(s string) string {
	s = strings.TrimSuffix(strings.TrimSpace(s), ".")
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// libraryReadOnly is why the viewer writes nothing in a library they reach: the
// main library of a Studio others administer, or a folder where another
// account could send what lands elsewhere. "" where neither holds.
func libraryReadOnly(l libraries.Library, v Viewer) string {
	if l.Primary {
		if v.MainAddOnly {
			// It takes new files: plan refuses the rest (AddOnly).
			return ""
		}
		return v.MainReadOnly
	}
	return l.ReadOnlyWhy
}

// bucketReadOnly is why a bucket library is not a place for transfers: its
// objects are in an rclone remote, which is a location of its own.
func bucketReadOnly(b *libraries.BucketOf) string {
	where := strings.TrimPrefix(b.Location, KindRclone+":")
	if b.Label != "" {
		where = b.Label
	}
	if b.Path != "" {
		where += ", " + b.Path
	}
	if b.PW() {
		return "it is an index of the ACTIVATE bucket " + where + "; copy to and from it with pw buckets cp, or from ACTIVATE"
	}
	return "it is an index of " + where + "; transfer to and from that rclone remote instead"
}

// copyReadOnly is why a copy library takes no transfers: it names where
// files go instead, and what that is, as a library may have the same name.
func copyReadOnly(c *libraries.CopyOf) string {
	where := c.Label
	if where == "" {
		where = c.Location
	} else {
		where += " (" + which(c.Location, "") + ")"
	}
	if c.Path != "" {
		where += ", " + c.Path
	}
	return "it is a copy of " + where + " that Studio keeps in step, so put files there instead"
}

// sshOnly is site when it is reached over plain ssh, which a saved
// location can name; "" for a platform cluster or anything else.
func sshOnly(site string) string {
	if remote.IsSSH(site) {
		return site
	}
	return ""
}

// libraryRefresh is when the index of a library other than the main one
// shows a transfer's change (LibraryLoc.Refresh): Studio re-indexes the
// main library's changed folders after a transfer, and queues the build of
// a person's space (Deps.SpaceChanged). Another library Studio builds,
// here or on another system, catches up when it is rebuilt; an index
// connected as it is, when it is rebuilt where it is built.
func libraryRefresh(l libraries.Library) string {
	switch {
	case l.Primary, l.Local:
		// A library built here that the person writes in follows each
		// change by itself, as the main library does.
		return ""
	case l.Space || l.Mine:
		return "when Studio builds it again, shortly after the transfer ends"
	case l.Build != nil || l.Site != "":
		return "after its next rebuild in Settings, Indexing, Libraries"
	}
	return "after the index is rebuilt where it is built"
}

// kbIndex is the index work for the main library, through the files
// track's indexer: the subtrees a landing touched are re-indexed, and the
// originals a move removed leave the index and the caches built from them.
type kbIndex struct{ a *app.App }

func (k kbIndex) module() *kb.Module {
	if kb.Default == nil || kb.Default.A != k.a {
		return nil
	}
	return kb.Default
}

// touched is the top-level subtrees of paths, and whether any is at the top.
func touched(paths []string) ([]string, bool) {
	var roots []string
	seen := map[string]bool{}
	top := false
	for _, p := range paths {
		if i := strings.IndexByte(p, '/'); i >= 0 {
			if r := p[:i]; !seen[r] {
				seen[r] = true
				roots = append(roots, r)
			}
		} else {
			top = true
		}
	}
	return roots, top
}

func (k kbIndex) Landed(ctx context.Context, libID string, files []string) {
	m := k.module()
	if m != nil && libID != libraries.PrimaryID {
		// A library built here that the person writes in follows by itself.
		kb.LocalLanded(libID, files)
		return
	}
	if m == nil || libID != libraries.PrimaryID {
		return
	}
	roots, top := touched(files)
	if _, err := kb.ReindexRoots(context.WithoutCancel(ctx), m.Files.Indexer, roots, top); err != nil {
		k.a.Log.Warn("transfers: re-indexing after a landing", "error", err)
	}
}

func (k kbIndex) Removed(ctx context.Context, libID string, files, dirs []string) {
	m := k.module()
	if m != nil && libID != libraries.PrimaryID {
		kb.LocalLanded(libID, append(append([]string{}, files...), dirs...))
		return
	}
	if m == nil || libID != libraries.PrimaryID {
		return
	}
	for _, f := range files {
		m.Roots.DropExtract(f)
		m.Previews.RemovePreview(f)
		os.Remove(m.Roots.ModelCachePath("", f))
	}
	var gone []string
	for _, d := range dirs {
		if d == "" {
			continue
		}
		if _, err := os.Lstat(filepath.Join(m.Roots.KBRoot, filepath.FromSlash(d))); err == nil {
			continue
		}
		gone = append(gone, d)
		os.RemoveAll(filepath.Join(m.Roots.IndexBase, "extract", d))
		m.Roots.RemoveFolderRenderings(d)
		os.RemoveAll(filepath.Join(m.Roots.GufiIndex, filepath.FromSlash(d)))
	}
	ctx = context.WithoutCancel(ctx)
	if len(gone) > 0 {
		m.Files.Indexer.Changed(ctx, "dbList", "context")
	}
	roots, top := touched(append(append([]string{}, files...), dirs...))
	var live []string
	for _, r := range roots {
		if _, err := os.Lstat(filepath.Join(m.Roots.KBRoot, r)); err == nil {
			live = append(live, r)
		} else {
			top = true
		}
	}
	if _, err := kb.ReindexRoots(ctx, m.Files.Indexer, live, top); err != nil {
		k.a.Log.Warn("transfers: re-indexing after a move", "error", err)
	}
}
