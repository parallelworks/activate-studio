package chat

import (
	"net/http"
	"strings"
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/codesessions"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
	"github.com/parallelworks/activate-studio/server-go/internal/userlibs"
)

// Shortcuts in a new pw code chat's folder picker: the folders of the
// viewer's libraries on the machine the chat is set to start on, so a
// session can start in one without the path being typed. Only libraries
// the viewer sees are offered, and only where the Studio can tell, from
// what it keeps of each library, that its folder is on that machine.
// Picking one only fills in the folder: the session's start checks it as
// for any folder typed.

// shortcutMachine is a machine as the shortcuts tell machines apart.
type shortcutMachine struct {
	// own: the machine the Studio drives for the viewer.
	own bool
	// kind, name and owner as ACTIVATE lists the machine; owner is "" where
	// the listing names none, which is the viewer's own.
	kind, name, owner string
	// daemon is the id of its pw code, "" where not known.
	daemon string
}

// clusterOf is the owner and name of the cluster site names: pw://<owner>/
// <name>, or a bare name, which is the Studio's own cluster when it has
// that name (#1017) and the viewer's own otherwise. viewer is the viewer's
// ACTIVATE account, "" when not known.
func clusterOf(site, home, viewer string) (owner, name string) {
	owner, name = siteParts(site)
	if owner != "" || name == "" {
		return owner, name
	}
	if ho, hn := siteParts(home); hn == name && ho != "" {
		return ho, name
	}
	return viewer, name
}

// onCluster: a and b name one cluster. A full name and a bare one are one
// only when the full name's owner is the viewer.
func onCluster(a, b, home, viewer string) bool {
	ao, an := clusterOf(a, home, viewer)
	bo, bn := clusterOf(b, home, viewer)
	return an != "" && an == bn && ao == bo
}

// shortcutOn: the folder of the library at root is on mach. daemon is the
// pw code that runs on the host of an ssh library, "" where none answered;
// home is the cluster the Studio runs beside, "" for none.
func shortcutOn(root kb.LibraryRoot, daemon string, mach shortcutMachine, home, viewer string) bool {
	if root.SSH {
		// A host reached over ssh has no name a machine is listed by: its
		// own pw code says which it is.
		return daemon != "" && daemon == mach.daemon
	}
	site := root.Site
	if site == "" {
		// A folder on the host the Studio runs on: on the machine the
		// Studio drives, and on the Studio's cluster as listed.
		if mach.own {
			return true
		}
		if site = home; site == "" {
			return false
		}
	}
	if mach.own {
		return home != "" && onCluster(site, home, home, viewer)
	}
	// A computer that connected itself is not told by its name.
	if mach.kind == "local" || mach.name == "" {
		return false
	}
	listed := mach.name
	if mach.owner != "" {
		listed = "pw://" + mach.owner + "/" + mach.name
	}
	return onCluster(site, listed, home, viewer)
}

// shortcutRank orders the shortcuts: the main library, then My library,
// then the rest as the Library lists them.
func shortcutRank(l kb.Library) int {
	switch {
	case l.Primary:
		return 0
	case l.Space && l.SharedFrom == "":
		return 1
	}
	return 2
}

// startShortcuts is GET /api/chat/pwcode/start/machines/{machine}/
// shortcuts: the folders of the viewer's libraries on that machine, each
// with its library's id and name.
func (m *Module) startShortcuts(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	if why := m.pwcodeUnavailable(ctx, r); why != "" {
		return writeProblem(w, http.StatusConflict, why)
	}
	id := r.PathValue("machine")
	none := func() error { return reqbody.OK(w, reqbody.O("shortcuts", []any{})) }
	if kb.Default == nil {
		return none()
	}
	roots, err := kb.Default.LibraryRoots(r)
	if err != nil && len(roots) == 0 {
		return m.writeErr(w, err)
	}
	if len(roots) == 0 {
		return none()
	}
	ssh := false
	for _, root := range roots {
		ssh = ssh || root.SSH
	}
	mach := shortcutMachine{own: id == directMachine}
	if mach.own {
		if ssh {
			if here, err := m.pwcodeHereWithin(ctx, r, placeFresh); err == nil {
				mach.daemon = here.daemonID
			}
		}
	} else {
		if why := m.relayUnavailable(r); why != "" {
			return none()
		}
		o, err := codesessions.PlatformMachine(r, m.pf, id)
		if err != nil {
			return m.writeErr(w, err)
		}
		b := machOf(o)
		mach.kind, mach.name, mach.owner, mach.daemon = b.Kind, b.Name, b.Owner, jsonv.String(jsonv.Path(o, "daemonId"))
	}
	viewer := ""
	if key := m.viewerKeyFor(r); key != "" {
		if a := m.viewerAccount(ctx, key); a != nil {
			viewer = a.Username
		}
	}
	home := userlibs.HomeCluster()
	// What each ssh host's pw code says, asked of them all at once.
	daemons := make([]string, len(roots))
	if mach.daemon != "" {
		var wg sync.WaitGroup
		for i, root := range roots {
			if root.SSH && kb.LibraryFolders != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					daemons[i] = kb.LibraryFolders.Daemon(r, root)
				}()
			}
		}
		wg.Wait()
	}
	var picked [3][]any
	seen := map[string]bool{}
	for i, root := range roots {
		path := strings.TrimRight(root.Root, "/")
		if path == "" {
			path = "/"
		}
		if !shortcutOn(root, daemons[i], mach, home, viewer) || seen[root.Lib.ID] {
			continue
		}
		seen[root.Lib.ID] = true
		rank := shortcutRank(root.Lib)
		picked[rank] = append(picked[rank], reqbody.O("library", root.Lib.ID, "label", root.Lib.Label, "path", path))
	}
	out := append(append(picked[0], picked[1]...), picked[2]...)
	if out == nil {
		out = []any{}
	}
	res := reqbody.O("shortcuts", out)
	if mach.own && ssh && mach.daemon == "" && m.accountSilent() {
		// The folders over ssh need piko on this computer, which is kept
		// as not answering now: they are left out, and the page says why.
		res.SetValue("notAnswering", true)
	}
	return reqbody.OK(w, res)
}

// viewerKeyFor is the viewer's ACTIVATE credential, "" where they have none.
func (m *Module) viewerKeyFor(r *http.Request) string {
	if key := m.viewerPlatformKey(r); key != "" {
		return key
	}
	if m.pf == nil {
		return ""
	}
	key, _ := codesessions.ViewerKey(r, m.pf)
	return key
}
