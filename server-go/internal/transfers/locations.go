package transfers

import (
	"context"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// loc is a location with what reaches it.
type loc struct {
	Location
	fs    FS
	libID string
	// readOnly is why a reachable library is read only; refresh is when
	// its index shows a transfer's change (LibraryLoc).
	readOnly, refresh string
	// reindexed: Studio updates this library's index after a transfer
	// (LibraryLoc.Reindexed).
	reindexed bool
	// space is the index root of a person's space (LibraryLoc.Space).
	space string
	// personal is LibraryLoc.Personal.
	personal bool
	// keep is LibraryLoc.Keep.
	keep func(rel string, own bool) string
	// lands is LibraryLoc.Lands.
	lands   func(rel string) string
	conduit *ConduitServer
	// home is the folder browsing starts in, relative to the root (a
	// cluster's home folder); "" for the root.
	home    string
	cluster string
	// ask is how a location on another computer is asked whether it is
	// there (a saved location's folder listed, a library host's home folder
	// found), nil for one with nothing to ask; askKey is what it asks, so an
	// answer kept for it is not taken for a location changed since.
	ask    func(ctx context.Context) answer
	askKey string
	// askName is its computer as messages name it.
	askName string
	// forget drops what the ask keeps of its computer beyond s.asks (a
	// library host's home folder), nil for nothing.
	forget func()
	// shown is a library host's detail before its home folder is known.
	shown string
}

// own is whether l is a library in nobody else's list.
func (l *loc) own() bool { return l.personal || l.space != "" }

// answer is what asking a location on another computer was told: nil, or
// why it cannot be used; home is a library host's home folder.
type answer struct {
	err  error
	home string
	// quiet: the computer said nothing before probeWait ran out, which the
	// pool's gate does not keep (ssh's own wait is longer).
	quiet bool
}

// took is l as its computer answered a.
func (l *loc) took(a answer) {
	l.Unasked = false
	switch l.Kind {
	case KindSaved:
		l.Available, l.Why, l.quiet, l.Todo = a.err == nil, "", a.err != nil && a.quiet, ""
		if a.err != nil {
			l.Why = messageOf(a.err)
			l.Todo = savedTodo(l.Location, AgainTry)
		}
	case KindHost:
		if a.err != nil {
			l.Why, l.fs = messageOf(a.err), nil
			l.Detail = l.shown + ", home folder"
			return
		}
		l.fs.(*RemoteFS).Dir = a.home
		l.Detail = l.shown + ", " + a.home
		l.Available, l.Browsable, l.Writable = true, true, true
	}
}

// notAsked is l with no answer from its computer yet: neither reachable
// nor gone.
func (l *loc) notAsked() {
	l.Available, l.Why, l.Unasked = false, "", true
}

// asking is the list's ask of one location: the one under way (done
// closes as it ends; nil for none), and the last answer it had, from the
// list or from a press that named it.
type asking struct {
	key  string
	done chan struct{}
	last *answer
	at   time.Time
	// heard counts the answers a press (or a Test) brought: an ask the list
	// began before the last of them does not write over it.
	heard int
}

// askOnce asks l's computer with ctx for up to wait. An answer that is
// silence says so with the computer's name, in the words a library's card
// uses for a host that did not answer (userlibs), rather than as the
// deadline that ended it.
func askOnce(ctx context.Context, l *loc, wait time.Duration) answer {
	c, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	a := l.ask(c)
	// An answer that came in as the time ran out is still an answer.
	if a.err != nil && c.Err() == context.DeadlineExceeded && ctx.Err() == nil {
		a.quiet = true
		a.err = apierr.New(502, "%s did not answer in %s. Check the address, and that this machine can reach it (a VPN, for example).", l.askName, secondsText(wait))
	}
	return a
}

// secondsText is d as "10 seconds", or "1 second".
func secondsText(d time.Duration) string {
	n := int(d / time.Second)
	if n == 1 {
		return "1 second"
	}
	return itoa(n) + " seconds"
}

// quietRest is how long the list goes by a quiet answer before it asks
// that computer again.
const quietRest = time.Minute

const (
	clusterTTL = 30 * time.Second
	homeTTL    = 10 * time.Minute
	probeWait  = 10 * time.Second
	// listWait is how long the list waits for the locations on other
	// computers to answer. One slower is shown from its last answer, or as
	// not asked yet, and its answer is kept for the next list.
	listWait = 2 * time.Second
)

// Locations is every location the viewer may use, in kind order. The
// locations on other computers are asked as the Studio asks by itself
// (listAsk), whoever asks for the list: a computer that refused the
// sign-in is asked again only by a press that names one of its locations.
func (s *Service) Locations(ctx context.Context, v Viewer) []Location {
	ls := s.all(ctx, v, "")
	s.listAsk(ctx, ls)
	out := make([]Location, len(ls))
	for i, l := range ls {
		out[i] = l.Location
	}
	return out
}

// Location is one location by id, as a press that names it finds it: its
// computer, if it is on another, asked with ctx (resolve).
func (s *Service) Location(ctx context.Context, v Viewer, id string) (Location, error) {
	l, err := s.resolve(ctx, v, id)
	if err != nil {
		return Location{}, err
	}
	return l.Location, nil
}

// resolve is one location by id, for the viewer; 404 for an id the viewer
// has no location by. Of the locations on other computers only this one is
// asked, with ctx: a press about one location tries no other computer.
func (s *Service) resolve(ctx context.Context, v Viewer, id string) (*loc, error) {
	kind, _, ok := strings.Cut(id, ":")
	if !ok {
		return nil, apierr.New(400, "%q is not a location id", short(id))
	}
	for _, l := range s.all(ctx, v, kind) {
		if l.ID == id {
			s.askNamed(ctx, l)
			if l.libID == libraries.PrimaryID {
				// Where the request may not reach the shared library
				// (foldergate), this is where it would.
				if err := foldergate.Require(ctx, s.FoldersOn != nil && s.FoldersOn()); err != nil {
					return nil, err
				}
			}
			return l, nil
		}
	}
	return nil, apierr.New(404, "no location %q", short(id))
}

// all builds the viewer's locations; only of one kind when kind is set.
func (s *Service) all(ctx context.Context, v Viewer, kind string) []*loc {
	var out []*loc
	want := func(k string) bool { return kind == "" || kind == k }
	if want(KindLibrary) && s.d.Libraries != nil {
		for _, l := range s.d.Libraries(ctx, v) {
			x := &loc{Location: Location{ID: KindLibrary + ":" + l.ID, Kind: KindLibrary, Label: l.Label,
				Writable: l.Writable && l.FS != nil, AddOnly: l.AddOnly && l.Writable && l.FS != nil, Indexed: l.Indexed || l.Reindexed, Browsable: l.FS != nil, Available: l.FS != nil, Why: l.Why},
				fs: l.FS, libID: l.ID, refresh: l.Refresh, reindexed: l.Reindexed, space: l.Space, personal: l.Personal, keep: l.Keep, lands: l.Lands}
			if l.FS != nil {
				// A host is named as the library was added, as its card names it.
				where := l.FS.Where()
				if r, ok := l.FS.(*RemoteFS); ok {
					where = remote.SiteName(r.SiteID)
				}
				x.Detail = where + ", " + l.FS.Root()
				if !x.Writable {
					x.readOnly = l.ReadOnly
					x.ReadOnly = l.ReadOnly
					if x.readOnly != "" {
						x.Detail += "; " + x.readOnly
					}
				}
			} else {
				x.Detail = "files not reachable from Studio"
			}
			if !x.Writable {
				if _, here := l.FS.(*LocalFS); v.AuthOn {
					x.Hint = signedInHint(v)
				} else if !here {
					// A folder on this computer is read only by its card;
					// another location for the same files is no answer.
					x.Suggest = suggestFor(l)
				}
			}
			out = append(out, x)
		}
	}
	if want(KindComputer) {
		out = append(out, s.computer(v)...)
	}
	if want(KindCluster) {
		out = append(out, s.clusterLocs(ctx, v)...)
	}
	set := s.settingsFor(v)
	if want(KindSaved) && !v.AuthOn {
		var saved []*loc
		for _, sl := range set.SavedLocations {
			x := &loc{Location: Location{ID: KindSaved + ":" + sl.ID, Kind: KindSaved, Label: sl.Label, Browsable: true, Writable: true}}
			if site, err := sl.site(); err != nil {
				x.Why = messageOf(err)
				x.Browsable, x.Writable = false, false
			} else {
				x.Detail = remote.SiteName(site) + ", " + sl.Root
				x.site = site
				fs := &RemoteFS{R: s.d.Runner, SiteID: site, Dir: sl.Root, Name: remote.SiteName(site), RsyncPath: sl.RsyncPath}
				x.fs = fs
				x.Available = true
				// The ask lists a copy of its own, read by no one else.
				lister := *fs
				x.ask = func(c context.Context) answer {
					_, _, err := lister.List(c, "", 1)
					if statusOf(err) == 403 {
						// Its computer answered, and the account may not
						// list the location's own folder: the location is
						// usable, its pane says so where the files would
						// be, and a folder inside it that may be listed is
						// gone to by its path.
						err = nil
					}
					return answer{err: err}
				}
				x.askKey = site + "\x00" + sl.Root + "\x00" + sl.RsyncPath
				x.askName = remote.SiteName(site)
			}
			saved = append(saved, x)
		}
		out = append(out, saved...)
	}
	if want(KindHost) && !v.AuthOn && set.HostLocations.Enabled {
		out = append(out, s.hostLocs(ctx, v, set)...)
	}
	if want(KindRclone) && !v.AuthOn {
		out = append(out, s.rcloneLocs(ctx, v, set)...)
	}
	if cs, on := set.conduit(); want(KindConduit) && !v.AuthOn && s.d.Conduit != nil && on {
		x := &loc{Location: Location{ID: KindConduit + ":" + cs.Server, Kind: KindConduit, Label: cs.Label,
			Detail: "paths in the service's namespace, typed by hand", Writable: true}, conduit: &cs}
		if ok, why := s.d.Conduit.Ready(ctx, cs.Server); ok {
			x.Available = true
		} else {
			x.Why = why
		}
		out = append(out, x)
	}
	return out
}

// suggestFor is a saved location for a library's files, with what Studio
// knows of their host and folder; nothing is filled in that it does not
// know.
func suggestFor(l LibraryLoc) *Suggest {
	out := &Suggest{Label: l.Label + " files", Root: l.Folder}
	if h, err := remote.ParseSSHSite(l.Site); err == nil && h != nil {
		out.Host, out.Port, out.SSHOptions = h.Destination, h.Port, strings.Join(h.Options, " ")
	}
	return out
}

// signedInHint is what can be written with sign-in on, where saved
// locations are off: the viewer's clusters, reached with their own key.
func signedInHint(v Viewer) string {
	if v.Key == "" {
		return "With sign-in on, saved locations are off. Your clusters can be written once you add your own platform key in Settings, Accounts."
	}
	return "With sign-in on, saved locations are off. Your clusters, reached with your own key, can be written."
}

// libHost is one machine libraries' files are on: how it is reached, its
// key (user@host as ssh reaches it), and each site that reaches it.
type libHost struct {
	fs    *RemoteFS
	name  string
	sites []string
}

// libraryHosts is each host a library's files are reached on (its own
// host, or the host its originals are read through), once each, with the
// key that reaches it. Sites that land on one account at one host (host,
// user@host and an ssh config alias, as ssh -G resolves them) are one
// host, whose key is the user@host the library lists have as the machine.
func (s *Service) libraryHosts(ctx context.Context, v Viewer) []*libHost {
	if s.d.Libraries == nil {
		return nil
	}
	var out []*libHost
	byName := map[string]*libHost{}
	for _, l := range s.d.Libraries(ctx, v) {
		r, ok := l.FS.(*RemoteFS)
		if !ok {
			continue
		}
		name := s.machineName(r.SiteID)
		if h := byName[name]; h != nil {
			if !slices.Contains(h.sites, r.SiteID) {
				h.sites = append(h.sites, r.SiteID)
			}
			continue
		}
		h := &libHost{fs: r, name: name, sites: []string{r.SiteID}}
		byName[name] = h
		out = append(out, h)
	}
	return out
}

// machineName is the machine a site reaches, as the library lists name
// it: the user@host ssh lands on, else the site's own name.
func (s *Service) machineName(site string) string {
	if s.d.Machine != nil {
		if m := s.d.Machine(site); m != "" {
			return m
		}
	}
	return remote.SiteName(site)
}

// shown is the host as its libraries were added: each site's name as typed,
// with its port, where name is the address ssh reaches.
func (h *libHost) shown() string {
	var names []string
	for _, site := range h.sites {
		if n := remote.SiteName(site); !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	return strings.Join(names, ", ")
}

// asAdded is one name for the host, that of the first library on it as it
// was added, where a list of them all does not fit.
func (h *libHost) asAdded() string { return remote.SiteName(h.sites[0]) }

// hidden is whether the settings hide a host, by its name or by the
// name one of its sites had before sites were joined by machine.
func (h *libHost) hidden(hidden map[string]bool) bool {
	if hidden[h.name] {
		return true
	}
	for _, site := range h.sites {
		if hidden[remote.SiteName(site)] {
			return true
		}
	}
	return false
}

// hostLocs is the home folder of each library host, not hidden in the
// settings, browsable and writable as the account that reaches it.
func (s *Service) hostLocs(ctx context.Context, v Viewer, set Settings) []*loc {
	hidden := map[string]bool{}
	for _, h := range set.HostLocations.Hidden {
		hidden[h] = true
	}
	var out []*loc
	used := map[string]bool{}
	// Two machines added by one name (another account through an ssh
	// option) are told apart by the address ssh reaches.
	hosts, named := s.libraryHosts(ctx, v), map[string]int{}
	for _, h := range hosts {
		named[h.asAdded()]++
	}
	for _, h := range hosts {
		if h.hidden(hidden) {
			continue
		}
		r, name, all := h.fs, h.asAdded(), h.shown()
		if named[name] > 1 {
			name += " (" + h.name + ")"
			all = name
		}
		// Its id is from the first site's name, as it was before sites
		// were joined by machine, so a saved or past transfer still finds it.
		base := slugID(remote.SiteName(r.SiteID))
		id := base
		for n := 2; used[id]; n++ {
			id = base + "-" + itoa(n)
		}
		used[id] = true
		x := &loc{Location: Location{ID: KindHost + ":" + id, Kind: KindHost, Label: name + " home", Detail: all + ", home folder"}, shown: all}
		x.fs = &RemoteFS{R: s.d.Runner, SiteID: r.SiteID, KeyText: r.KeyText, Name: name}
		site, key := r.SiteID, r.KeyText
		x.ask = func(c context.Context) answer {
			h, err := s.homeAbs(c, site, key)
			return answer{err: err, home: h}
		}
		x.askKey = site + "\x00" + keyTag(key)
		x.askName = remote.SiteName(site)
		x.forget = func() {
			s.mu.Lock()
			delete(s.homes, site+"|"+keyTag(key))
			s.mu.Unlock()
		}
		out = append(out, x)
	}
	return out
}

// awayErr is a browse's answer for a location whose computer refused or
// did not answer when the browse asked it: 502 with away set, so the page
// marks the location unavailable on that and nothing else.
func awayErr(why, todo string) error {
	f := map[string]any{"away": true}
	if todo != "" {
		f["todo"] = todo
	}
	return &apierr.Error{Status: 502, Message: why, Fields: f}
}

// askNamed asks l's computer, for a press that names l, with ctx, for up
// to askWait, and keeps the answer for the list.
func (s *Service) askNamed(ctx context.Context, l *loc) {
	if l.ask == nil {
		return
	}
	a := askOnce(ctx, l, s.askWait)
	l.took(a)
	// A request that went away was told nothing of the computer.
	if ctx.Err() != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.asks[l.ID]
	if e == nil || e.key != l.askKey {
		e = &asking{key: l.askKey}
		s.asks[l.ID] = e
	}
	e.last, e.at = &a, s.now()
	e.heard++
}

// heardAway keeps err, the computer's refusal or silence that a press
// met after l's ask, as l's answer for the list, newer than any ask under
// way.
func (s *Service) heardAway(ctx context.Context, l *loc, err error) {
	if ctx.Err() != nil || l.ask == nil {
		return
	}
	if l.forget != nil {
		l.forget()
	}
	a := answer{err: err}
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.asks[l.ID]
	if e == nil || e.key != l.askKey {
		e = &asking{key: l.askKey}
		s.asks[l.ID] = e
	}
	e.last, e.at = &a, s.now()
	e.heard++
}

// tested keeps what a Test of the saved location at site and root (with
// rsyncPath) found, for the list: for the saved locations it describes,
// as their answer; for any other location on site, only as an answer newer
// than the list's asks under way, which then write nothing.
func (s *Service) tested(site, root, rsyncPath string, err error) {
	key := site + "\x00" + root + "\x00" + rsyncPath
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.asks {
		if e.key == key {
			a := answer{err: err}
			e.last, e.at = &a, s.now()
			e.heard++
		} else if strings.HasPrefix(e.key, site+"\x00") {
			e.heard++
		}
	}
}

// listAsk asks the computers of the locations in ls, all at once, as a
// call the Studio makes by itself (remote.Auto): one that refused the
// sign-in is not asked and is told at once what it said, and one that did
// not answer is asked again at most once a rest (the pool's gate). The
// list waits no longer than listWait, and only for the asks it started of
// locations that said something last time or were never asked (a refusal
// the gate keeps is told at once; one a press cleared is asked afresh). A
// location still asked then shows its last answer, or none yet
// (notAsked), and its ask goes on, one at a time for each location. Its
// answer is kept for the next list, unless a press or a Test brought one
// since the ask began. One that said nothing before probeWait is not asked
// again by the list for quietRest.
func (s *Service) listAsk(ctx context.Context, ls []*loc) {
	type pending struct {
		l    *loc
		e    *asking
		done chan struct{}
		wait bool
	}
	var ps []pending
	// An ask outlives the request: it starts from no request's context,
	// reads only what it was made with (a copy of the location's lister, or
	// its host and key, and its computer's name, in a loc of its own), and
	// writes only its entry, under s.mu.
	bg := remote.Auto(context.Background())
	s.mu.Lock()
	for _, l := range ls {
		if l.ask == nil {
			continue
		}
		e := s.asks[l.ID]
		if e == nil || e.key != l.askKey {
			e = &asking{key: l.askKey}
			s.asks[l.ID] = e
		}
		wait := false
		if e.done == nil && e.last != nil && e.last.quiet && s.now().Sub(e.at) < quietRest {
			// Asked a moment ago and said nothing: it is not asked again
			// yet.
		} else if e.done == nil {
			wait = e.last == nil || !e.last.quiet
			done := make(chan struct{})
			e.done = done
			go func(l *loc, heard int, wait time.Duration) {
				a := askOnce(bg, l, wait)
				s.mu.Lock()
				e.done = nil
				if e.heard == heard {
					e.last, e.at = &a, s.now()
				}
				s.mu.Unlock()
				close(done)
			}(&loc{ask: l.ask, askName: l.askName}, e.heard, s.askWait)
		}
		ps = append(ps, pending{l, e, e.done, wait})
	}
	s.mu.Unlock()
	wait, cancel := context.WithTimeout(ctx, listWait)
	defer cancel()
	for _, p := range ps {
		if !p.wait {
			continue
		}
		select {
		case <-p.done:
		case <-wait.Done():
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range ps {
		if p.e.last == nil {
			p.l.notAsked()
		} else {
			p.l.took(*p.e.last)
		}
	}
}

// computer is the folders on this computer the viewer may use: with
// sign-in off Downloads, Desktop and Documents (those there and switched
// on), STUDIO_TRANSFER_FOLDERS and the folders added in the settings
// (switched on); with it on, STUDIO_TRANSFER_FOLDERS only.
func (s *Service) computer(v Viewer) []*loc {
	set := s.settingsFor(v)
	type folder struct {
		path, label string
		builtIn     bool
	}
	var dirs []folder
	if !v.AuthOn {
		if h := s.d.Home; h != "" {
			for _, n := range BuiltInFolders {
				if set.builtInOn(n) {
					dirs = append(dirs, folder{filepath.Join(h, n), n, true})
				}
			}
		}
		for _, d := range envFolders(s.d.Getenv("STUDIO_TRANSFER_FOLDERS")) {
			dirs = append(dirs, folder{d, filepath.Base(d), false})
		}
	}
	for _, f := range set.ComputerFolders {
		if !f.BuiltIn && f.Enabled {
			dirs = append(dirs, folder{f.Path, f.Label, false})
		}
	}
	var out []*loc
	used := map[string]bool{}
	seen := map[string]bool{}
	for _, d := range dirs {
		if seen[d.path] {
			continue
		}
		seen[d.path] = true
		name := filepath.Base(d.path)
		id := name
		for n := 2; used[id]; n++ {
			id = name + "-" + itoa(n)
		}
		used[id] = true
		label := d.label
		if label == "" {
			label = name
		}
		x := &loc{Location: Location{ID: KindComputer + ":" + id, Kind: KindComputer, Label: label, Detail: "on this computer, " + d.path}}
		if why := s.refusedFolder(d.path); why != "" {
			x.Why = why
		} else if fi, err := os.Stat(d.path); err != nil || !fi.IsDir() {
			x.Why = "the folder is not there"
		} else {
			x.Available, x.Browsable, x.Writable = true, true, true
			x.fs = &LocalFS{Dir: d.path}
		}
		// Built-in folders that do not exist are left out.
		if d.builtIn && !x.Available && x.Why == "the folder is not there" {
			continue
		}
		out = append(out, x)
	}
	return out
}

// refusedFolder is why a folder may not be a computer location: the whole
// file system, the home folder itself, or a folder holding the Studio's
// own data.
func (s *Service) refusedFolder(d string) string {
	c := filepath.Clean(d)
	if c == string(filepath.Separator) || filepath.Dir(c) == c {
		return "the whole file system is not offered; name a folder"
	}
	if h := homeDir(); h != "" && filepath.Clean(h) == c {
		return "the home folder itself is not offered; name a folder in it"
	}
	if s.d.IndexBase != "" {
		ib := filepath.Clean(s.d.IndexBase)
		if ib == c || strings.HasPrefix(ib, c+string(filepath.Separator)) {
			return "it holds the Studio's own data"
		}
	}
	return ""
}

// clusterLocs is the viewer's active clusters, rooted at / with browsing
// starting in the home folder.
func (s *Service) clusterLocs(ctx context.Context, v Viewer) []*loc {
	if s.d.Clusters == nil {
		return nil
	}
	if v.Key == "" {
		return nil
	}
	names, err := s.clusterNames(ctx, v)
	if err != nil {
		s.d.Log.Warn("transfers: listing clusters", "error", messageOf(err))
		return nil
	}
	var out []*loc
	for _, n := range names {
		x := &loc{Location: Location{ID: KindCluster + ":" + n, Kind: KindCluster, Label: n, Detail: n + " over pw ssh, as your account",
			Writable: true, Browsable: true, Available: true}, cluster: n}
		x.fs = &RemoteFS{R: s.d.Runner, SiteID: n, KeyText: v.Key, Dir: "/", Name: n}
		out = append(out, x)
	}
	return out
}

func (s *Service) clusterNames(ctx context.Context, v Viewer) ([]string, error) {
	k := keyTag(v.Key)
	s.mu.Lock()
	e, ok := s.clusters[k]
	s.mu.Unlock()
	if ok && s.now().Sub(e.at) < clusterTTL {
		return e.names, e.err
	}
	names, err := s.d.Clusters(ctx, v)
	s.mu.Lock()
	s.clusters[k] = clusterEntry{s.now(), names, err}
	s.mu.Unlock()
	return names, err
}

// keyTag tells keys apart in a cache without keeping the key itself: a
// hash of the whole key (remote.KeyID), so keys that end alike never share
// an entry.
func keyTag(key string) string { return remote.KeyID(key) }

// homeOf is a cluster location's home folder relative to /.
func (s *Service) homeOf(ctx context.Context, l *loc) (string, error) {
	r, ok := l.fs.(*RemoteFS)
	if !ok {
		return "", nil
	}
	h, err := s.homeAbs(ctx, r.SiteID, r.KeyText)
	return strings.Trim(h, "/"), err
}

// homeAbs is a host's home folder, kept 10 minutes once found.
func (s *Service) homeAbs(ctx context.Context, site, key string) (string, error) {
	k := site + "|" + keyTag(key)
	s.mu.Lock()
	e, hit := s.homes[k]
	s.mu.Unlock()
	if hit && e.err == nil && s.now().Sub(e.at) < homeTTL {
		return e.home, nil
	}
	h, err := Home(ctx, s.d.Runner, site, key)
	s.mu.Lock()
	s.homes[k] = homeEntry{s.now(), h, err}
	s.mu.Unlock()
	return h, err
}

// Browse lists a folder of a location. path nil starts where the location
// starts: the root, or a cluster's home folder.
func (s *Service) Browse(ctx context.Context, v Viewer, id string, path *string) (*Listing, error) {
	l, err := s.resolve(ctx, v, id)
	if err != nil {
		return nil, err
	}
	if !l.Available && (l.Kind == KindSaved || l.Kind == KindHost) {
		// Its computer was just asked (resolve) and did not answer or
		// refused: that is the answer, with no second try. away says it is
		// the computer's answer, for a saved and a host location alike;
		// any other failure of a browse is about the folder asked for.
		return nil, awayErr(l.Why, l.Todo)
	}
	if !l.Browsable || l.fs == nil {
		why := l.Why
		if why == "" {
			why = "this location cannot be browsed; type the paths"
		}
		return nil, apierr.New(400, "%s", why)
	}
	var rel string
	if path == nil && l.Kind == KindCluster {
		if rel, err = s.homeOf(ctx, l); err != nil {
			return nil, apierr.New(502, "%s", messageOf(err))
		}
	} else if path != nil {
		if rel, err = CleanRel(*path); err != nil {
			return nil, err
		}
	}
	es, more, err := l.fs.List(ctx, rel, MaxBrowse)
	if err != nil {
		if (l.Kind == KindSaved || l.Kind == KindHost) && statusOf(err) == 502 && remote.UnreachedText(messageOf(err)) {
			// The listing itself was refused, or not answered, by the
			// computer: its ask may not have reached it (a host's home
			// folder is kept a while), or it changed since. That is the
			// computer's answer too, for the list as well.
			s.heardAway(ctx, l, err)
			t := l.Location
			t.Why, t.quiet = messageOf(err), false
			return nil, awayErr(t.Why, savedTodo(t, AgainTry))
		}
		return nil, err
	}
	out := &Listing{Location: id, Path: rel, Entries: es, Truncated: more}
	if rel != "" {
		p := parentOf(rel)
		out.Parent = &p
	}
	// A contact that went through: staging folders transfers left there
	// are tried (left.go).
	s.contactLeft(ctx, id)
	return out, nil
}
