package libapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// kbResolver answers internal/kb for the libraries a request can read:
// the viewer's own on their systems, and the files of a library on another
// system or read through another host.
type kbResolver struct{ s *Service }

// ToKB is a registry library as internal/kb takes it. A folder a sync
// holds gives its reason as the library's ReadOnlyWhy, as kb's own do
// (kb.LocalHooks.Held), so every write refused there says it.
func ToKB(l libraries.Library) kb.Library {
	why := l.ReadOnlyWhy
	if l.HeldWhy != "" {
		why = l.HeldWhy
	}
	return kb.Library{
		ID: l.ID, Label: l.Label, IndexRoot: l.IndexRoot, SourceRoot: l.SourceRoot, CacheRoot: l.CacheRoot,
		Writable: l.Writable, Primary: l.Primary, Pinned: l.Pinned, Indexed: l.Caps.Index,
		ReadThrough: l.ReadThrough != nil, Site: l.Site, SSHSite: l.SSHSite, Space: l.Space, Mine: l.Mine, SharedFrom: l.SharedFrom, Bucket: l.Bucket != nil, Personal: l.Personal(), ReadOnlyWhy: why, Local: l.Local,
		Held: l.HeldWhy != "",
	}
}

// full is the registry's library a kb library stands for.
func (k kbResolver) full(r *http.Request, lib kb.Library) (libraries.Library, libraries.Viewer, error) {
	viewer, err := k.s.viewer(r)
	if err != nil {
		return libraries.Library{}, nil, err
	}
	l, err := k.s.Reg.Get(r.Context(), lib.ID, k.s.kbLabel(), viewer)
	return l, viewer, err
}

func (k kbResolver) Library(r *http.Request, id string) (kb.Library, error) {
	viewer, err := k.s.viewer(r)
	if err != nil {
		return kb.Library{}, err
	}
	l, err := k.s.Reg.Get(r.Context(), id, k.s.kbLabel(), viewer)
	if err != nil {
		return kb.Library{}, err
	}
	return ToKB(l), nil
}

func (k kbResolver) All(r *http.Request) ([]kb.Library, error) {
	viewer, err := k.s.viewer(r)
	if err != nil {
		return nil, err
	}
	libs, _, err := k.s.Reg.Scope(r.Context(), []string{"all"}, viewer, k.s.kbLabel())
	if err != nil {
		return nil, err
	}
	out := make([]kb.Library, len(libs))
	for i, l := range libs {
		out[i] = ToKB(l)
	}
	return out, nil
}

func (k kbResolver) Tree(r *http.Request, lib kb.Library, rel string) ([]kb.Entry, error) {
	if lib.AsPerson {
		es, err := k.s.Engine.RemoteTree(r.Context(), lib.IndexRoot, rel)
		return es, k.s.asPersonErr(r, lib, err)
	}
	if lib.Bucket {
		return k.s.Engine.LocalTree(r.Context(), lib.IndexRoot, rel)
	}
	es, err := k.s.Engine.RemoteTree(r.Context(), lib.IndexRoot, rel)
	// Its computer refused the sign-in or did not answer: the tree says
	// so as the library's card does.
	if err != nil && remote.UnreachedText(err.Error()) {
		if l, _, e := k.full(r, lib); e == nil {
			return nil, apierr.New(502, "%s", strings.Replace(libraries.FailureReason(l, err), " on "+libraries.Possessive(l.Label)+" card", " on its card", 1))
		}
	}
	return es, err
}

func (k kbResolver) File(r *http.Request, lib kb.Library, rel string) (*kb.Obj, error) {
	if lib.AsPerson {
		o, err := k.s.Engine.RemoteFile(r.Context(), lib.IndexRoot, rel)
		if search.NoSourceRoot(err) {
			// The shared library: whoever runs the Studio names its folder.
			return o, folderUnknownFor(err, lib.ID, false, false)
		}
		return o, k.s.asPersonErr(r, lib, err)
	}
	l, viewer, err := k.full(r, lib)
	if err != nil {
		return nil, err
	}
	if l.Bucket != nil {
		if err := k.s.openVisit(r, l); err != nil {
			return nil, err
		}
		return k.s.bucketFile(r.Context(), l, rel)
	}
	if l.ReadThrough != nil {
		o, err := k.s.OpenOriginal(r.Context(), l, rel, viewer)
		if err != nil {
			return nil, err
		}
		// Read through another host, a PDF or Office file comes with no
		// text; its Indexed text is what the library's index holds.
		return k.s.Engine.WithIndexedText(r.Context(), l.IndexRoot, rel, o.File), nil
	}
	if l.Site == "" {
		return nil, apierr.New(409, "%s has no files on this host; it can be searched and described but not opened", l.Label)
	}
	o, err := k.s.Engine.RemoteFile(r.Context(), l.IndexRoot, rel)
	return o, k.s.folderUnknown(err, l, viewer)
}

func (k kbResolver) Download(r *http.Request, lib kb.Library, rel string) (string, []byte, error) {
	if lib.AsPerson {
		name, b, err := k.s.Engine.RemoteDownload(r.Context(), lib.IndexRoot, rel)
		if search.NoSourceRoot(err) {
			return name, b, folderUnknownFor(err, lib.ID, false, false)
		}
		return name, b, k.s.asPersonErr(r, lib, err)
	}
	l, viewer, err := k.full(r, lib)
	if err != nil {
		return "", nil, err
	}
	if l.Bucket != nil {
		if err := k.s.openVisit(r, l); err != nil {
			return "", nil, err
		}
		return k.s.bucketDownload(r.Context(), l, rel)
	}
	if l.ReadThrough != nil {
		return k.s.DownloadOriginal(r.Context(), l, rel, viewer)
	}
	name, b, err := k.s.Engine.RemoteDownload(r.Context(), l.IndexRoot, rel)
	return name, b, k.s.folderUnknown(err, l, viewer)
}

// Stat is a file's size and time on the system a viewer's own library is
// on, read with their key in one round trip; -1 for every other library.
func (k kbResolver) Stat(r *http.Request, lib kb.Library, rel string) (int64, int64, error) {
	if lib.Site == "" || lib.Bucket || lib.ReadThrough {
		return -1, 0, nil
	}
	t, err := k.s.Engine.Target(lib.IndexRoot)
	if err != nil {
		return 0, 0, k.s.asPersonErr(r, lib, err)
	}
	if t == nil || t.SourceRoot == "" || !t.AsPerson && k.s.Engine.Pool.IsDirect(t.Site, t.Key) {
		return -1, 0, nil
	}
	o, err := k.s.Engine.StatRemoteFile(r.Context(), t.Site, t.Key, t.SourceRoot, rel, 60*time.Second, lib.AsPerson)
	if err != nil {
		return 0, 0, k.s.asPersonErr(r, lib, err)
	}
	return o.Size, o.Mtime, nil
}

func (k kbResolver) Aggregate(ctx context.Context, indexRoot string, stages []string) (string, error) {
	args := append([]string{"-n", strconv.Itoa(search.LocalThreads()), "-d", search.Delim, "-a", "1"}, stages...)
	out, err := k.s.Engine.RemoteQuery(ctx, indexRoot, args, "")
	if err != nil {
		// Read as the person, said in a sentence here too; the stats
		// route, which knows who asks, adds what the system said for an
		// administrator.
		if t, terr := k.s.Engine.Target(indexRoot); terr == nil && t != nil && t.AsPerson {
			return "", k.s.asPersonErrFor(kb.Library{AsPerson: true, Site: t.Site, Label: t.Def.Label}, err, false)
		}
		if k.s.Engine.AsPersonRoot(indexRoot) {
			return "", k.s.asPersonErrFor(kb.Library{AsPerson: true, Site: libraries.HomeCluster(), Label: k.s.kbLabel()}, err, false)
		}
	}
	return out, err
}

func (k kbResolver) BuiltAt(indexRoot string) string {
	t, err := k.s.Engine.Target(indexRoot)
	if err != nil || t == nil {
		return ""
	}
	return t.BuiltAt
}
