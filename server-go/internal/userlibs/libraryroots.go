package userlibs

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// Root is kb.FolderRoots': the folder of one of the viewer's own libraries
// on their systems, from its definition, without opening a session.
func (s spaceFiles) Root(r *http.Request, lib kb.Library) (kb.LibraryRoot, bool) {
	m := s.m
	w, err := m.whoOf(r)
	if err != nil {
		return kb.LibraryRoot{}, false
	}
	o, d, err := m.Users.FindRoot(lib.IndexRoot)
	if err != nil || d == nil || o == "" || o != w.owner() || d.ReadThrough != nil {
		return kb.LibraryRoot{}, false
	}
	root := spaceRoot(d)
	if !strings.HasPrefix(root, "/") || (d.OS != nil && strings.EqualFold(*d.OS, "windows")) {
		return kb.LibraryRoot{}, false
	}
	if d.IsSSH() {
		site := sshSiteOf(d)
		if site == "" || !w.sshAllowed() || d.Shared != nil {
			return kb.LibraryRoot{}, false
		}
		return kb.LibraryRoot{Lib: lib, Site: site, Root: root, SSH: true}, true
	}
	if d.Site == "" {
		return kb.LibraryRoot{}, false
	}
	return kb.LibraryRoot{Lib: lib, Site: d.Site, Root: root}, true
}

// daemonSeen is what a host's pw code said it was, kept a little while so
// a picker opened again does not ask the host again.
type daemonSeen struct {
	id string
	at time.Time
}

var (
	daemonsMu sync.Mutex
	daemons   = map[string]daemonSeen{}
)

// daemonFresh is how long what a host's pw code said is kept.
const daemonFresh = 2 * time.Minute

// daemonWait is how long the Studio waits for a host's pw code to say.
const daemonWait = 15 * time.Second

// Daemon is kb.FolderRoots': the pw code that runs for the viewer on the
// host of an ssh library, as it says itself.
func (s spaceFiles) Daemon(r *http.Request, root kb.LibraryRoot) string {
	if !root.SSH || root.Site == "" {
		return ""
	}
	daemonsMu.Lock()
	seen, ok := daemons[root.Site]
	daemonsMu.Unlock()
	if ok && time.Since(seen.at) < daemonFresh {
		return seen.id
	}
	res, err := s.m.Pool.Run(r.Context(), root.Site, "", []string{"sh", "-c", pwcodeWho}, daemonWait)
	if err != nil {
		return ""
	}
	id := ""
	if got := machineID.FindStringSubmatch(res.Stdout); got != nil {
		id = got[1]
	}
	daemonsMu.Lock()
	daemons[root.Site] = daemonSeen{id, time.Now()}
	daemonsMu.Unlock()
	return id
}
