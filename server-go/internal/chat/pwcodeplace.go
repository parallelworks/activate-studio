package chat

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/codesessions"
	"github.com/parallelworks/activate-studio/server-go/internal/folders"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
	"github.com/parallelworks/activate-studio/server-go/internal/userlibs"
)

// New pw code chat here, in the Library: a chat whose session works in a
// library's folder, on the machine that holds it. The folder is found in
// the viewer's own libraries and looked at as them on its machine, when the
// Library offers it and again when the first message starts the session;
// what the page says of the machine and the folder is only compared. There
// is no other machine or folder it starts on instead.

// libraryStart is where a session started from the Library works.
type libraryStart struct {
	// machine is "" for the one the Studio drives for the viewer.
	machine, name, folder string
	// rel is the folder in its library, file the file asked for, if one.
	library, rel, file string
	claudeAllowed      any
	claudeInstalled    any
}

// placeFresh is how old a look at the viewer's pw code New pw code chat
// here takes: pw code that stopped answering shows in the menu within it,
// and a menu opened again and again asks pw code once.
const placeFresh = 5 * time.Second

// forgetRefusalAfter drops a refusal of pw code kept for r's viewer longer
// than keep (pwcodeAvailability keeps a failed start up to minutes), so pw
// code that answers again is offered as soon as one that stops is refused.
// A viewer barred from pw code stays barred.
func (m *Module) forgetRefusalAfter(r *http.Request, keep time.Duration) {
	who := userID(r)
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	if a, ok := m.pw.avail[who]; ok && a.why != "" && !a.barred && m.pwNowLocked().Sub(a.at) >= keep {
		delete(m.pw.avail, who)
	}
}

// libraryStart is where a session in the folder at path of the viewer's
// library named library starts, or why none does.
func (m *Module) libraryStart(r *http.Request, library, at string) (*libraryStart, error) {
	ctx := r.Context()
	m.forgetRefusalAfter(r, placeFresh)
	if why := m.pwcodeUnavailable(ctx, r); why != "" {
		return nil, pwErr(409, why)
	}
	if kb.Default == nil {
		return nil, kb.ErrFolderNone()
	}
	f, err := kb.Default.FolderFor(r, library, at)
	if err != nil {
		return nil, err
	}
	out := &libraryStart{folder: f.Dir, library: f.Lib.ID, rel: f.Rel, file: f.File}
	home := userlibs.HomeCluster()
	switch {
	case f.Site == "" && !m.A.Cfg.AuthEnabled():
		return out, m.ownStart(r, out)
	case f.Site == "":
		if err := m.sameFolderThere(r, home, f); err != nil {
			return nil, err
		}
		return out, m.ownStart(r, out)
	// Named another way than the cluster the viewer's pw code runs on, it is
	// that cluster when the folder there is this one.
	case m.A.Cfg.AuthEnabled() && (f.Site == home || sameName(f.Site, home) && m.sameFolderThere(r, home, f) == nil):
		return out, m.ownStart(r, out)
	}
	return out, m.machineStart(r, f, out)
}

// ownStart: the session starts on the machine the Studio drives for the
// viewer, whose pw code answers.
func (m *Module) ownStart(r *http.Request, out *libraryStart) error {
	here, err := m.pwcodeHereWithin(r.Context(), r, placeFresh)
	if err != nil {
		var ae *apierr.Error
		if errors.As(err, &ae) && ae.Status != 502 {
			// Said plainly already: a sign-in, a setting.
			return pwErr(409, ae.Message)
		}
		m.A.Log.Warn("piko chat here: piko did not answer", "err", err.Error())
		if _, ok := unreached(err); ok {
			return pwErr(409, m.unreachedWords("", err))
		}
		return pwErr(409, m.notAnswering(""))
	}
	if st := jsonv.Obj(here.status); st != nil {
		if why := pwcode.UnusableReason(st); why != "" {
			return pwErr(409, why)
		}
	}
	mach := m.startMachine(r, here)
	out.machine, out.name = "", jsonv.String(jsonv.Path(mach, "name"))
	out.claudeAllowed, out.claudeInstalled = jsonv.Path(mach, "claudeCodeAllowed"), jsonv.Path(mach, "claudeInstalled")
	return nil
}

// sameFolderThere: the folder f is the one at its path on the cluster home,
// and the viewer's to write in there.
func (m *Module) sameFolderThere(r *http.Request, home string, f kb.FolderAt) error {
	key, name := m.viewerPlatformKey(r), agentSiteName(home)
	if key == "" {
		var err error
		if key, err = codesessions.ViewerKey(r, m.pf); err != nil {
			return err
		}
	}
	res, err := m.bridgeRun()(r.Context(), home, key, []string{"sh", "-c", folders.AccessScript, "studio-access", f.Root, f.Rel}, 30*time.Second)
	if err != nil {
		return pwErr(502, "The Studio could not reach "+name+" as you: "+firstLine(apiMessage(err), 300))
	}
	a, ok := folders.ParseAccess(res.Stdout)
	switch {
	case !ok || a.File:
		return pwErr(409, cannotOpenFolder(name, f.Lib.Label))
	case f.Ino == "" || a.Ino != f.Ino:
		return pwErr(409, "The folder of "+libInSentence(f.Lib.Label)+" on this Studio is not the one at that path on "+name+".")
	case !a.Write:
		return kb.ErrFolderReadOnly("Your account on " + name + " cannot write in this folder")
	}
	return nil
}

// cannotOpenFolder says that the viewer's account on the cluster named
// cannot open a library's folder, and where a piko chat can start instead.
func cannotOpenFolder(name, label string) string {
	instead := "Start the chat in My library, or in a folder you can open."
	if label == "My library" {
		instead = "Start the chat in a folder you can open."
	}
	return "Your account on " + name + " cannot open the folder of " + libInSentence(label) + ". " + instead
}

// libInSentence is a library's name inside a sentence: a name that ends in
// "library", such as Shared library, takes "the"; My library and other names
// stand as they are.
func libInSentence(label string) string {
	if strings.HasSuffix(strings.ToLower(label), "library") && !strings.HasPrefix(label, "My ") {
		return "the " + label
	}
	return label
}

// sameName: a and b may name one system. pw://<owner>/<name> names one
// person's, so two of one name and two owners do not.
func sameName(a, b string) bool {
	ao, an := siteParts(a)
	bo, bn := siteParts(b)
	return an != "" && an == bn && (ao == "" || bo == "" || ao == bo)
}

func siteParts(site string) (owner, name string) {
	site = strings.TrimSuffix(strings.TrimPrefix(site, "pw://"), "/")
	if i := strings.LastIndex(site, "/"); i >= 0 {
		return site[:i], site[i+1:]
	}
	return "", site
}

// machineStart: the session starts on the viewer's pw code machine that is
// the system f is on, through ACTIVATE.
func (m *Module) machineStart(r *http.Request, f kb.FolderAt, out *libraryStart) error {
	name := remote.ShortName(f.Site)
	if f.SSH {
		if f.Daemon == "" {
			return pwErr(409, name+" runs no piko for your account now. Start it there (pw code, then /rc), then try again.")
		}
		if here, err := m.pwcodeHereWithin(r.Context(), r, placeFresh); err == nil && here.daemonID == f.Daemon {
			return m.ownStart(r, out)
		}
	}
	if why := m.relayUnavailable(r); why != "" {
		return pwErr(409, why)
	}
	ms, _, err := codesessions.PlatformListing(r, m.pf)
	if err != nil {
		return pwErr(502, "ACTIVATE did not list your piko machines: "+firstLine(apiMessage(err), 300))
	}
	var on []*jsonv.Object
	for _, mach := range ms {
		if is, err := m.machineIs(r, mach, f); err != nil {
			return err
		} else if is {
			on = append(on, mach)
		}
	}
	// One cluster may be listed by more than one daemon: the connected one.
	if len(on) > 1 {
		var up []*jsonv.Object
		for _, mach := range on {
			if jsonv.String(jsonv.Path(mach, "status")) == "connected" {
				up = append(up, mach)
			}
		}
		if len(up) > 0 {
			on = up
		}
	}
	switch {
	case len(on) == 0:
		return pwErr(409, name+" has no piko connected to ACTIVATE as you. Start it there (pw code, then /rc), then try again.")
	case len(on) > 1:
		return pwErr(409, "ACTIVATE lists more than one piko machine named "+name+" to you, and the Studio does not guess which one this library is on.")
	}
	mach := on[0]
	if here, err := m.pwcodeHereWithin(r.Context(), r, placeFresh); err == nil && m.startIsOwn(mach, here) {
		return m.ownStart(r, out)
	}
	if started, _ := jsonv.Path(mach, "remoteStart").(bool); jsonv.String(jsonv.Path(mach, "status")) != "connected" || !started {
		return pwErr(409, name+" does not take new sessions from ACTIVATE now. Start piko there, then try again.")
	}
	shown := codesessions.ClaudeCodeShown(r, mach)
	out.machine, out.name = jsonv.String(jsonv.Path(mach, "id")), firstNonEmpty(jsonv.String(jsonv.Path(mach, "name")), name)
	out.claudeAllowed, out.claudeInstalled = jsonv.Path(shown, "claudeCodeAllowed"), jsonv.Path(shown, "claudeInstalled")
	if !pwcode.IsRouteID(out.machine) {
		return pwErr(409, "The Studio cannot name the piko machine on "+name+".")
	}
	return nil
}

// machineIs: the platform's machine is the system f is on. A computer that
// connected itself has no address to tell it by, whatever its name, unless
// the host itself said which daemon runs there.
func (m *Module) machineIs(r *http.Request, mach *jsonv.Object, f kb.FolderAt) (bool, error) {
	if f.SSH {
		return jsonv.String(jsonv.Path(mach, "daemonId")) == f.Daemon, nil
	}
	b := machOf(mach)
	owner, name := siteParts(f.Site)
	if b.Kind == "local" || b.Name == "" || b.Name != name {
		return false, nil
	}
	// The listing names no owner for a cluster that is not of the platform's
	// making: the viewer's own cluster listing does.
	if b.Owner == "" {
		key, err := codesessions.ViewerKey(r, m.pf)
		if err != nil {
			return false, err
		}
		cs, err := m.bridgeClusters()(r, key)
		if err != nil {
			return false, pwErr(502, firstLine(apiMessage(err), 300)+", so the Studio cannot tell which piko machine this library is on.")
		}
		owners := map[string]bool{}
		for _, c := range cs {
			if c.Name != name {
				continue
			}
			o := c.User
			if o == "" {
				o, _ = siteParts(c.URI)
			}
			b.Owner = o
			owners[o] = true
		}
		if len(owners) != 1 || b.Owner == "" {
			return false, nil
		}
	}
	if owner != "" {
		return b.Owner == owner, nil
	}
	// Reached by its name alone, it is this machine when the folder is there.
	return m.sameFolderThere(r, "pw://"+b.Owner+"/"+name, f) == nil, nil
}

// pickInLibrary is p for a chat started from the Library: the machine and
// folder found now, as the viewer, which must be the ones the page showed.
func (m *Module) pickInLibrary(r *http.Request, p startPick, library, at string) (startPick, error) {
	s, err := m.libraryStart(r, library, at)
	if err != nil {
		return startPick{}, err
	}
	if p.machine != s.machine || p.folder != s.folder {
		return startPick{}, pwErr(409, "This folder is on "+firstNonEmpty(s.name, "another machine")+" at "+s.folder+", which is not where the chat was set to start. Start it again from the Library.")
	}
	return p, nil
}

// startInLibrary is GET /api/chat/pwcode/start/library?library=&path=: where
// a chat started at a folder of the Library works, or why it cannot.
func (m *Module) startInLibrary(w http.ResponseWriter, r *http.Request) error {
	w.Header().Set("Cache-Control", "no-store")
	q := r.URL.Query()
	if !q.Has("path") {
		return writeProblem(w, http.StatusBadRequest, "path: a file or folder in the library")
	}
	s, err := m.libraryStart(r, strings.TrimSpace(firstNonEmpty(q.Get("library"), libraries.PrimaryID)), q.Get("path"))
	if err != nil {
		return m.writeErr(w, err)
	}
	return reqbody.OK(w, reqbody.O("machine", firstNonEmpty(s.machine, directMachine), "machineName", s.name, "folder", s.folder,
		"library", s.library, "path", s.rel, "file", s.file,
		"claudeCodeAllowed", s.claudeAllowed, "claudeInstalled", s.claudeInstalled))
}
