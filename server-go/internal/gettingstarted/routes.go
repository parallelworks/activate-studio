package gettingstarted

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/chat"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/pikoinstall"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
	"github.com/parallelworks/activate-studio/server-go/internal/transfers"
)

// Module is the checklist of one server.
type Module struct {
	A     *app.App
	Marks *Marks
	// Chats is every conversation; Transfers a person's finished ones.
	// Set at Register, replaced in tests.
	Chats     func() []*conversations.Conversation
	Transfers func(owner string, authOn bool) []transfers.Transfer
}

var (
	instMu sync.Mutex
	inst   = map[*app.App]*Module{}
)

// Of is a's module, made on first use.
func Of(a *app.App) *Module {
	instMu.Lock()
	defer instMu.Unlock()
	if m := inst[a]; m != nil {
		return m
	}
	m := &Module{A: a, Marks: &Marks{IndexBase: a.Cfg.IndexBase}}
	m.Chats = func() []*conversations.Conversation {
		if chat.Default == nil || chat.Default.Conv == nil {
			return nil
		}
		return chat.Default.Conv.List()
	}
	m.Transfers = func(owner string, authOn bool) []transfers.Transfer {
		p, err := transfers.Of(a).List(transfers.Viewer{ID: owner, AuthOn: authOn}, transfers.ListQuery{State: "done", Outcome: transfers.StateSucceeded, Limit: 200})
		if err != nil {
			return nil
		}
		return p.Transfers
	}
	inst[a] = m
	return m
}

// Register serves GET /api/me/getting-started and records, from the file
// routes, each person's first added file.
func Register(mux *http.ServeMux, a *app.App) {
	m := Of(a)
	kb.Added = func(r *http.Request) {
		if owner := m.owner(r); owner != "" {
			if err := m.Marks.MarkAdded(owner); err != nil {
				a.Log.Warn("getting started: the added-file mark was not kept", "err", err.Error())
			}
		}
	}
	mux.HandleFunc("GET /api/me/getting-started", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		apierr.JSON(w, http.StatusOK, Decide(m.FactsOf(r)))
	})
}

// owner is the person a request is from as per-person records key them:
// their id, "single" with sign-in off, "" signed out.
func (m *Module) owner(r *http.Request) string {
	id := ""
	if u := auth.UserOf(r); u != nil {
		id = u.ID
	}
	return libraries.Of(m.A).Users().OwnerOf(id)
}

// FactsOf is what the Studio keeps about the request's person.
func (m *Module) FactsOf(r *http.Request) Facts {
	a := m.A
	authOn := a.Cfg.AuthEnabled()
	f := Facts{Single: !authOn}
	u := auth.UserOf(r)
	f.SignedIn = authOn && u != nil && u.ID != ""
	if authOn && !f.SignedIn {
		return f
	}
	owner := m.owner(r)
	p := platform.Of(a)
	f.PWCodeOff = a.Settings.Effective().ChatEngine == "studio"
	f.PikoOffered, f.PikoReady = pikoinstall.Of(a).Offered(r), pikoinstall.Of(a).ReadyHere(r)
	f.PikoTurnedOff = pikoinstall.Of(a).TurnedOff()
	localCode := a.Providers.LocalCode != nil && a.Providers.LocalCode(r)
	if f.Single {
		f.Platform = (a.Providers.PlatformAvailable != nil && a.Providers.PlatformAvailable(r, "")) || localCode
		// pw signed in to another platform is not a sign-in here.
		f.Activate = a.Providers.PlatformAvailable != nil && a.Providers.PlatformAvailable(r, "")
	} else {
		f.Platform = p.Origin() != "" || localCode
		f.PersonalOffered = os.Getenv("DISABLE_PERSONAL_KEYS") != "1"
		if v, err := p.ViewerOf(r); err == nil && v != nil {
			f.Activate = v.SignIn != "" || v.KeyCred() != nil
		}
	}

	f.AddedFile = m.Marks.AddedFile(owner)
	id := ""
	if u != nil {
		id = u.ID
	}
	for _, t := range m.Transfers(id, authOn) {
		if strings.HasPrefix(t.Destination.Location, transfers.KindLibrary+":") && t.Files.Done > 0 {
			f.TransferredIn = true
			break
		}
	}

	reg := libraries.Of(a)
	defs := reg.Users().Load(owner)
	for _, d := range defs {
		if d.Space != nil && d.Files != nil && *d.Files > 0 {
			f.SpaceFiles = true
		}
	}
	if f.Single {
		// Whether the shared library holds a file: not looked at while it
		// follows its folders' permissions.
		f.MainFiles = !a.FolderGateOn() && hasFile(a.Cfg.KBRoot)
		for _, l := range reg.List(a.Settings.Effective().KbLabel, libraries.ViewerOf("")) {
			if !l.Primary {
				f.Libraries++
			}
		}
	} else {
		f.Libraries = len(defs) + len(reg.Owned(owner))
	}

	username := ""
	if u != nil {
		username = u.Username
	}
	f.PWCodeChats = countPWCode(m.Chats(), authOn, username)
	return f
}

// countPWCode is how many of the person's chats have a pw code session:
// every chat on a Studio of one, those they own (by user name, as chats
// keep their owner) where people sign in.
func countPWCode(convs []*conversations.Conversation, authOn bool, username string) int {
	n := 0
	for _, c := range convs {
		if c.PWCode == nil || c.PWCode.Session == "" {
			continue
		}
		if authOn && (username == "" || c.OwnerName() != username) {
			continue
		}
		n++
	}
	return n
}

// errFound ends a walk at the first file.
var errFound = errors.New("found")

// hasFile is whether dir holds a regular file, looking at no more than a
// few thousand entries and skipping hidden ones.
func hasFile(dir string) bool {
	if dir == "" {
		return false
	}
	seen := 0
	err := reach.WalkDir(dir, dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == dir {
				return err
			}
			return nil
		}
		if seen++; seen > 5000 {
			return fs.SkipAll
		}
		if path != dir && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			return errFound
		}
		return nil
	})
	return errors.Is(err, errFound)
}
