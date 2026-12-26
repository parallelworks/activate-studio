package userlibs

import (
	"context"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// Move to /shared (docs/MULTI-USER.md, Home folders on cloud clusters): a
// library whose index, or whose folder too, is under a home that can be lost
// is copied, over its owner's session, to where the Studio would put it now
// (indexplace.go). move_run.sh copies and checks; the library is searched
// where it was until that is done, and stays there where any of it fails.
// The index it had is deleted then; the folder it had, which holds the
// person's own files, is left for them to delete.

// notMoved starts the error of a library whose move did not finish.
const notMoved = "Not moved: "

// movePlan is where a library would move to.
type movePlan struct {
	// Index is the folder its index goes in, and Folder the one its files
	// go in, "" where they stay.
	Index, Folder string
	// Why is why it cannot be moved now.
	Why string
}

// freeSh prints to=, $1 or the first of $1-2, $1-3 and so on that is not
// there, and index=1 where $2 holds an index, and folder=1 where $3 is a
// folder of the person's own.
const freeSh = `f=$1 n=2
while [ -e "$f" ] || [ -L "$f" ]; do f="$1-$n"; n=$((n+1)); [ "$n" -gt 200 ] && exit 1; done
printf 'to=%s\n' "$f"
[ -f "$2/.studio-index.json" ] && echo index=1
[ -n "$3" ] && [ -d "$3" ] && [ ! -L "$3" ] && [ -O "$3" ] && echo folder=1
exit 0`

// atHome is the session of a library, and home there.
func (m *Module) atHome(ctx context.Context, w who, owner string, d *libraries.UserDef) (site, key, home string, run runFn, err error) {
	if site, key, err = m.sessionOf(w, owner, d); err != nil {
		return
	}
	h := probeHost{Site: site, Key: key, Name: remote.ShortName(site)}
	run = m.runner(ctx, h)
	hi := run([]string{"sh", "-c", hello}, 45*time.Second)
	_, home = splitHello(hi.Stdout)
	if home = strings.TrimRight(home, "/"); hi.Code != 0 || !strings.HasPrefix(home, "/") {
		err = apierr.New(502, "%s could not be reached: %s", h.Name, lastOrExit(hi.Stderr, hi.Code))
	}
	return
}

// studios is whether dir is an index folder in the Studio's own folder in
// one of tops; any other is one the person placed.
func studios(dir string, tops ...string) bool {
	for _, t := range tops {
		if at := t + "/" + ownDir + "/indexes"; dir != at && inside(dir, at) {
			return true
		}
	}
	return false
}

// planMove is where a library of owner's would move to, off a home that
// can be lost; nil where it stays as it is: nothing of it is there, there is
// no /shared of theirs there, or the person placed its index themselves.
func (m *Module) planMove(ctx context.Context, w who, owner string, d *libraries.UserDef) (*movePlan, error) {
	if d.Build == nil || d.IsSSH() || deref(d.IndexRoot) == "" {
		return nil, nil
	}
	site, key, err := m.sessionOf(w, owner, d)
	if err != nil {
		return nil, err
	}
	where := m.CloudWhere(ctx, site, key)
	src := path.Clean(spaceRoot(d))
	// A folder someone shared is theirs to move; one around the Studio's
	// own, as home is, stays.
	folder := d.Shared == nil && where.AtRisk(src) && !inside(where.Home, src)
	if !folder && !where.AtRisk(d.Build.IndexDir) {
		return nil, nil
	}
	_, _, home, run, err := m.atHome(ctx, w, owner, d)
	if err != nil {
		return nil, err
	}
	folder = folder && !inside(home, src) && !inside(src, home+"/"+ownDir)
	p := placesFor(run, d.Build.GufiBin, home, src)
	if p.Dir == home || !studios(d.Build.IndexDir, home, p.Dir) {
		return nil, nil
	}
	to := &movePlan{}
	if folder {
		r := run([]string{"sh", "-c", freeSh, "_", p.Dir + "/" + basename(src), d.Build.IndexDir, src}, 0)
		kv := keyValues(r.Stdout)
		if r.Code == 0 && kv["folder"] == "1" && strings.HasPrefix(kv["to"], "/") {
			to.Folder = kv["to"]
			src = to.Folder
		} else if !where.AtRisk(d.Build.IndexDir) {
			return nil, nil
		}
	}
	r := run([]string{"sh", "-c", freeSh, "_", defaultIndexDir(p.Dir, src), d.Build.IndexDir, ""}, 0)
	kv := keyValues(r.Stdout)
	if r.Code != 0 || kv["index"] != "1" || !strings.HasPrefix(kv["to"], "/") {
		return nil, nil
	}
	to.Index = kv["to"]
	if to.Folder != "" {
		shares, err := m.sharesForChange()
		if err != nil {
			to.Why = err.Error()
		}
		for _, s := range shares {
			if s.Owner == owner && s.Space == d.ID {
				to.Why = "It is shared with others, who would be left with the folder it is in now. Stop sharing it, move it, then share it again."
				break
			}
		}
	}
	return to, nil
}

// placeOfLost is where the index of a library is built when it was under a
// home that was lost with it: where a new one goes now. "" where it is
// still there, or goes where it was.
func (m *Module) placeOfLost(ctx context.Context, w who, owner string, d *libraries.UserDef) string {
	if d.Build == nil || d.IsSSH() {
		return ""
	}
	site, key, err := m.sessionOf(w, owner, d)
	if err != nil || !m.CloudWhere(ctx, site, key).AtRisk(d.Build.IndexDir) {
		return ""
	}
	_, _, home, run, err := m.atHome(ctx, w, owner, d)
	if err != nil || !studios(d.Build.IndexDir, home) {
		return ""
	}
	if r := run([]string{"sh", "-c", `[ -d "$1" ] || echo lost=1`, "_", d.Build.IndexDir}, 0); keyValues(r.Stdout)["lost"] != "1" {
		return ""
	}
	p := placesFor(run, d.Build.GufiBin, home, d.Build.SourceRoot)
	if p.Dir == home {
		return ""
	}
	r := run([]string{"sh", "-c", freeSh, "_", defaultIndexDir(p.Dir, d.Build.SourceRoot), "", ""}, 0)
	return keyValues(r.Stdout)["to"]
}

// builtLibrary is the viewer's library id, one the Studio built there.
func (m *Module) builtLibrary(w who, id string) (string, *libraries.UserDef, error) {
	owner := w.owner()
	if owner != "" {
		if d := find(m.load(owner), id); d != nil && d.Build != nil {
			return owner, d, nil
		}
	}
	return "", nil, apierr.New(404, "no such library")
}

// movePlace answers GET /api/user-libraries/{id}/move: where the library
// would move to; index null where it stays.
func (m *Module) movePlace(r *http.Request, w who, _ *jsonv.Object) (any, error) {
	owner, d, err := m.builtLibrary(w, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	p, err := m.planMove(r.Context(), w, owner, d)
	if err != nil {
		return nil, err
	}
	if p == nil {
		p = &movePlan{}
	}
	return jsonv.NewObject("index", orNil(p.Index), "folder", orNil(p.Folder), "why", orNil(p.Why)), nil
}

// moveLibrary answers POST /api/user-libraries/{id}/move: moves it there.
func (m *Module) moveLibrary(r *http.Request, w who, _ *jsonv.Object) (any, error) {
	ctx := context.WithoutCancel(r.Context())
	owner, d, err := m.builtLibrary(w, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	busy := func(d *libraries.UserDef) error {
		if d.Build.Move {
			return apierr.New(409, "%s is being moved already.", d.ShownLabel(m.Users.AuthEnabled))
		}
		return apierr.New(409, "%s is being built. Wait for the build to finish, then move it.", d.ShownLabel(m.Users.AuthEnabled))
	}
	if _, on := m.starting.LoadOrStore(owner+"\x00"+d.ID, true); on || d.State == "building" || d.State == "updating" {
		if !on {
			m.starting.Delete(owner + "\x00" + d.ID)
		}
		return nil, busy(d)
	}
	defer m.starting.Delete(owner + "\x00" + d.ID)
	p, err := m.planMove(ctx, w, owner, d)
	if err != nil {
		return nil, err
	}
	switch {
	case p == nil:
		return nil, apierr.New(409, "%s cannot be moved now. Reload the page to see where it is.", d.ShownLabel(m.Users.AuthEnabled))
	case p.Why != "":
		return nil, apierr.New(409, "%s", p.Why)
	}
	site, key, err := m.sessionOf(w, owner, d)
	if err != nil {
		return nil, err
	}
	was := *d.Build
	build := was
	if build.GufiBin, err = m.gufiFor(ctx, site, key, build.GufiBin, d.Space != nil); err != nil {
		return nil, err
	}
	build.ID, build.StartedAt, build.Progress = newBuildID(d.ID), isoNow(), preparing()
	build.Move, build.MovedFrom, build.IndexDir, build.Convert = true, was.IndexDir, p.Index, false
	src := spaceRoot(d)
	if p.Folder != "" {
		build.FolderFrom, build.SourceRoot = src, p.Folder
	}
	res, err := m.Pool.Run(ctx, site, key, []string{"bash", "-c", buildStart, "_", build.ID, moveRun, "", "",
		build.GufiBin, was.IndexDir, p.Index, deref(d.IndexRoot), src, p.Folder}, 60*time.Second)
	if err == nil && (res.Code != 0 || !strings.Contains(res.Stdout, "started")) {
		err = apierr.New(502, "The move could not be started on %s: %s", remote.SiteName(site), lastOrExit(res.Stderr, res.Code))
	}
	if err != nil {
		return nil, err
	}
	next := m.update(owner, d.ID, func(x *libraries.UserDef) { x.State, x.Error, x.Build = "updating", nil, &build })
	if next == nil {
		return nil, apierr.New(404, "no such library")
	}
	m.follow(w, owner, d.ID)
	return m.public(owner, next, 0), nil
}

// afterMove deletes the index a library had before its build put it
// elsewhere, as Remove and delete index would (one that cannot be deleted
// stays, unused), and reads what the folder it moved to is.
func (m *Module) afterMove(ctx context.Context, w who, owner string, d *libraries.UserDef) {
	site, key, err := m.sessionOf(m.pollKey(w, owner), owner, d)
	if err != nil {
		return
	}
	src := d.Build.SourceRoot
	if from := d.Build.FolderFrom; from != "" {
		src = from
		m.lists.changed(site, from)
		m.lists.changed(site, d.Build.SourceRoot)
		m.lookAgain(owner, d.ID)
		found := m.foundAt(ctx, probeHost{Site: site, Key: key, Name: remote.SiteName(site)}, d.Build.SourceRoot, nil, "")
		if found != nil {
			m.update(owner, d.ID, func(x *libraries.UserDef) {
				if x.Space != nil && x.Space.UID == found.Info.UID {
					info := found.Info
					x.Space = &info
				}
				found.keep(x)
			})
		}
	}
	m.Pool.Run(ctx, site, key, []string{"sh", "-c", indexDeleteSh, "_", d.Build.MovedFrom, src}, 5*time.Minute)
}

// moving is why a library's files are not changed now: they are being
// copied, and what is written would be left behind.
func moving(d *libraries.UserDef) error {
	if d != nil && d.State == "updating" && d.Build != nil && d.Build.FolderFrom != "" {
		return apierr.New(409, "%s is being moved to %s. Try again when it is done.", d.Label, d.Build.SourceRoot)
	}
	return nil
}

// forgetOldFolder answers POST /api/user-libraries/{id}/old-folder: the
// person has seen that the folder it moved from can be deleted.
func (m *Module) forgetOldFolder(r *http.Request, w who, _ *jsonv.Object) (any, error) {
	owner, d, err := m.builtLibrary(w, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	next := m.update(owner, d.ID, func(x *libraries.UserDef) { x.OldFolder = "" })
	if next == nil {
		return nil, apierr.New(404, "no such library")
	}
	return m.public(owner, next, 0), nil
}
