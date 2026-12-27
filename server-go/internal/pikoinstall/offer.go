package pikoinstall

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/sessions"
)

// Oldest is the oldest release that piko in a Studio chat works with: pw
// v8.3.0 carries piko 0.9.0, which a chat from an endpoint, the Studio's
// tools, approvals, Stop and Send now were run against.
var Oldest = struct{ PW, Piko string }{PW: "v8.3.0", Piko: "0.9.0"}

// Offer states, the same in every place that shows piko.
const (
	StateHidden  = "hidden"
	StateMissing = "missing"
	StateNoModel = "no-model"
	// StateEndpoint: piko is here, nothing answers it yet, and the Studio
	// has an endpoint of its own to give it.
	StateEndpoint = "endpoint"
	StateReady    = "ready"
)

// Offer is GET /api/piko/offer: whether piko is here, and its next step.
type Offer struct {
	State     string    `json:"state"`
	Installed *Found    `json:"installed,omitempty"`
	Install   *Release  `json:"install,omitempty"`
	ByHand    *ByHand   `json:"byHand,omitempty"`
	Path      *PathLine `json:"path,omitempty"`
	OtherPiko string    `json:"otherPiko,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	// Again: Reason is the platform not read now (not reached, say), which
	// a second look may find otherwise, so the dialog offers Try again.
	Again bool `json:"again,omitempty"`
	// Detail is what the network said, where Reason says it in a sentence:
	// for the dialog's Details.
	Detail string `json:"detail,omitempty"`
	// SignIn is how piko answers once ready: "pw" (the pw CLI's ACTIVATE
	// sign-in) or "endpoint" (an entry of its own list).
	SignIn string `json:"signIn,omitempty"`
	// Endpoint is the Studio's own endpoint, by its host, where piko could
	// take it.
	Endpoint *studioOffered `json:"endpoint,omitempty"`
	// Ours: the pw in use is the one the Studio installed, which Remove may
	// take away.
	Ours bool `json:"ours,omitempty"`
	// Removal is what Remove would take with it (?look=1, ours only).
	Removal *Removal `json:"removal,omitempty"`
	// Update is a newer pw on this Studio's platform, looked for only where
	// asked (?look=1: Settings' piko page or the chat's menu is open).
	Update *Update `json:"update,omitempty"`
	// ActivateOnly: on this computer only an ACTIVATE sign-in lets piko
	// answer for now (Windows), so nothing else is offered.
	ActivateOnly bool `json:"activateOnly,omitempty"`
	// NotUsed: Installed is a pw.exe the Studio does not run (in the
	// platform's documented folder, not on its PATH) until the person
	// chooses it in Settings, Accounts, pw CLI.
	NotUsed bool `json:"notUsed,omitempty"`
	// NotStarted is why piko for endpoints cannot start here, where pw is
	// installed (EndpointNotStarted): Settings, piko says it.
	NotStarted string `json:"notStarted,omitempty"`
}

// Found is a pw the Studio uses.
type Found struct {
	Path    string `json:"path"`
	Kind    string `json:"kind"`
	Version string `json:"version,omitempty"`
	// PikoVersion is the piko it carries, where its program says.
	PikoVersion string `json:"pikoVersion,omitempty"`
	// CannotRun is why it does not run, from the same run of pw as
	// Version: "" where it runs or did not answer in time.
	CannotRun string `json:"-"`
}

// Release is what Install would put here.
type Release struct {
	Version string `json:"version"`
	Size    int64  `json:"size"`
	From    string `json:"from"`
	To      string `json:"to"`
	Kind    string `json:"kind"`
	SHA256  string `json:"sha256"`
}

// ByHand is the one command to install it in a terminal instead.
type ByHand struct {
	Command string `json:"command"`
	// Official is a command that runs the platform's own installer for
	// Windows (install.ps1), not the Studio's checked against the signed
	// list (WindowsByHand).
	Official bool `json:"official,omitempty"`
}

// Module is the offer of one Studio.
type Module struct {
	A *app.App
	// Home and Getenv stand in for the account's in tests.
	Home   string
	Getenv func(string) string
	// Base stands in for INDEX_BASE in tests.
	Base string
	// keychainHere: tests take the macOS way on any system.
	keychainHere bool
	// StartEndpoint starts the daemon that answers chats on an endpoint of
	// piko's list, and waits for it to answer: the chat module gives it.
	StartEndpoint func(ctx context.Context) error
	// EndpointIdle is whether no session of the endpoint daemon is running,
	// which the chat module gives: piko's entry changes address only then.
	EndpointIdle func(ctx context.Context) bool
	// EndpointNotStarted is why the endpoint daemon cannot answer, as its
	// last start said, "" where nothing stops it: the chat module gives it,
	// and the offer carries it (NotStarted).
	EndpointNotStarted func() string
	// EndpointWindows is the context size the Studio's endpoint gives each
	// of its models in its own list (/models), by model id, as the chat
	// module's list of models last read it (an error where it has not):
	// the Studio's entry in piko's list is given them (SyncSizes).
	EndpointWindows func(ctx context.Context) (map[string]int64, error)

	// The background changes to piko's entry of the Studio's endpoint.
	followMu   sync.Mutex
	following  bool
	followNext func(context.Context) error
	// followRemoving: the change waiting is the person's removal.
	followRemoving bool
	followIdle     chan struct{}
	followErr      string
	// changes counts the Studio's changes to piko's list (Changes).
	changes       atomic.Int64
	followWaiting string
	sums          map[string]string
	// receiptMu holds the receipt (endpoints.json) while it is read and
	// written again (editHanded): briefly, never over a piko command, so a
	// save that notes its change does not wait for one. Where listMu, which
	// a change holds while piko runs, is held too, it is taken first.
	receiptMu sync.Mutex
	// pendingGen counts the changes noted as pending, under receiptMu: a
	// change takes the note away only where none was noted since it read
	// the endpoint (reading).
	pendingGen uint64
	// out: a change has the Studio's entry out of the receipt (made again
	// at a new address, or made the first time), under receiptMu. What is
	// noted meanwhile waits here and goes into the entry it writes.
	out                   bool
	outPending, outRemove bool

	// Shown, FindPW and Connected read the Studio; tests replace them.
	Shown  func(r *http.Request) bool
	FindPW func() string
	// WindowsPW is a pw.exe where a person put it on Windows, and whether
	// the Studio runs it by name (platform.WindowsCLI).
	WindowsPW func() (string, bool)
	Connected func(r *http.Request) bool
	// StudioEndpoint is the Studio's own endpoint as piko can take it, nil
	// for none.
	StudioEndpoint func() *StudioEndpoint
	// Choose keeps where the pw CLI is, as Settings, Accounts, pw CLI does.
	Choose func(path string) error
	Log    func(msg string, args ...any)
	// LoginPath is the PATH of the person's login shell; tests replace it.
	LoginPath func() string
	// GOOS stands in for runtime.GOOS in tests.
	GOOS string
	// ReceiptFile, Daemons, Upgrade and Processes stand in for the
	// install's record, the piko daemons the Studio runs turns in, `pw
	// upgrade` and the programs running, in tests.
	ReceiptFile string
	Daemons     func() []Daemon
	// CLIs stands in for where platform looks for pw, in tests.
	CLIs      cliPlaces
	Upgrade   func(ctx context.Context, pw, host string) (string, error)
	Processes func() []Proc
	// StudioCLI is the pw this Studio runs for clusters and its sign-in.
	StudioCLI func() string
	// ThroughPW is whether this Studio has something that goes through
	// that pw: an ACTIVATE sign-in, or a library on a cluster. nil: taken
	// as so.
	ThroughPW func() bool
	// HandedName and ForgetHanded stand in, in tests, for the endpoint the
	// Studio handed to piko: the name of its entry in piko's list, and its
	// removal (the entry and its key, in the Keychain or a file), which
	// says where the key is left where it fails. Unset: Handed and
	// RemoveHanded (endpoints.go).
	HandedName   func() string
	ForgetHanded func(ctx context.Context) (left string, err error)

	loginMu      sync.Mutex
	loginAt      time.Time
	loginSeen    string
	loginReading bool
	chosen       string

	// handed is the models piko found for the entry the Studio handed it,
	// where the entry names none (HandedModel), and chatModel the model the
	// Studio's assistant uses as Install and use said it, which the entry
	// that install makes keeps (SetChatModel).
	handedMu      sync.Mutex
	handed        handedSeen
	handedReading bool
	chatModel     string

	// sourceFor stands in for the platform in tests.
	sourceFor func() (*Source, error)

	mu       sync.Mutex
	progress Progress
	// onProgress is told each progress as it is set (tests), with mu held.
	onProgress func(Progress)
	cancel     context.CancelFunc
	release    *cachedRelease
	// removing is a removal that runs (remove.go): an install, Use piko
	// and an update wait for it.
	removing bool

	updMu       sync.Mutex
	looked      looked
	upd         UpdateProgress
	updCancel   context.CancelFunc
	loginPath   string
	loginPathAt time.Time

	// moves is each piko started again on the program now in use once
	// nothing runs in it (program.go), by its name.
	movesMu sync.Mutex
	moves   map[string]*move
}

type cachedRelease struct {
	at   time.Time
	host string
	m    *Manifest
	wire int64
}

var (
	instMu sync.Mutex
	inst   = map[*app.App]*Module{}
)

// Of is a's module.
func Of(a *app.App) *Module {
	instMu.Lock()
	defer instMu.Unlock()
	if m := inst[a]; m != nil {
		return m
	}
	home, _ := os.UserHomeDir()
	m := &Module{A: a, Home: home, Getenv: os.Getenv, progress: Progress{Phase: "idle"}}
	m.Shown = func(*http.Request) bool {
		e := a.Settings.Effective()
		return !a.Cfg.AuthEnabled() && e.AiEnabled && e.ChatEngine != "studio"
	}
	m.FindPW = func() string { f, _ := platform.Of(a).FindCLI(); return f }
	m.WindowsPW = platform.Of(a).WindowsCLI
	m.Connected = func(r *http.Request) bool {
		return (a.Providers.PlatformAvailable != nil && a.Providers.PlatformAvailable(r, "")) ||
			(a.Providers.LocalCode != nil && a.Providers.LocalCode(r))
	}
	m.Log = a.Log.Info
	m.StudioCLI = func() string { return platform.Of(a).CLI() }
	m.ThroughPW = func() bool {
		if platform.Of(a).HasActivate() {
			return true
		}
		u := libraries.Of(a).Users()
		for _, d := range u.Load(u.OwnerOf("")) {
			if d.Site != "" {
				return true
			}
		}
		return false
	}
	m.Choose = func(path string) error { _, _, err := platform.Of(a).ChooseCLI(path); return err }
	inst[a] = m
	return m
}

// On is whether the install offer is on here: by default on a Studio of
// one person run as their own account (platform.PikoOff says where not).
func (m *Module) On() bool {
	return platform.PikoOff(m.Getenv, m.A != nil && m.A.Cfg.AuthEnabled()) == ""
}

// TurnedOff is whether an administrator turned piko's offer off here
// (STUDIO_PIKO_OFFER=off or STUDIO_PIKO_SETUP=off), as Getting started
// says it.
func (m *Module) TurnedOff() bool {
	return platform.PikoOff(m.Getenv, m.A != nil && m.A.Cfg.AuthEnabled()) == platform.PikoOffAdministrator
}

// Dir is where the Studio puts pw: $XDG_BIN_HOME, else ~/.local/bin, as
// install.sh does.
func (m *Module) Dir() string {
	if d := m.Getenv("XDG_BIN_HOME"); filepath.IsAbs(d) {
		return d
	}
	return filepath.Join(m.Home, ".local", "bin")
}

// Host is the platform pw comes from: this Studio's, else ACTIVATE's own.
func (m *Module) Host() string {
	if u := m.Getenv("STUDIO_PIKO_PLATFORM_URL"); u != "" {
		if p, err := url.Parse(u); err == nil && p.Scheme == "https" && p.Host != "" {
			return p.Host
		}
	}
	if m.A != nil {
		if h := platform.Of(m.A).StudioHost(); h != "" {
			return h
		}
	}
	return DefaultPlatform
}

// State is the offer for r without asking the platform anything.
func (m *Module) State(r *http.Request) Offer {
	if !m.On() || !m.ShownTo(r) {
		return Offer{State: StateHidden}
	}
	return m.offer(r, true)
}

// ShownTo is whether r's viewer is offered piko: the Studio answers chats
// with piko by choice or by default (not set to the Studio itself).
func (m *Module) ShownTo(r *http.Request) bool { return m.Shown != nil && m.Shown(r) }

// Look is piko's state here for r whether or not piko is offered to them
// (ShownTo): what the chat says of piko where a chat of piko's goes on, and
// nothing in it is offered. It changes nothing: a pw only a login shell
// finds is not taken up, as the offer does. Hidden where the install is off.
func (m *Module) Look(r *http.Request) Offer {
	if !m.On() {
		return Offer{State: StateHidden}
	}
	return m.offer(r, false)
}

// offer is State past its gate; adopt takes up a pw only a login shell
// finds.
func (m *Module) offer(r *http.Request, adopt bool) (o Offer) {
	defer func() {
		if o.State != StateHidden && o.State != StateMissing && !o.ActivateOnly && m.EndpointNotStarted != nil {
			o.NotStarted = m.EndpointNotStarted()
		}
	}()
	found := m.FindPW()
	if m.goos() == "windows" {
		return m.windowsOffer(r, found)
	}
	if found == "" && adopt {
		// One the person installed where only a login shell looks, as a
		// line in ~/.profile puts it: the Studio uses it, as if chosen in
		// Settings, Accounts, pw CLI, and offers no second one.
		if f := m.loginShellPW(); f != "" && m.Choose != nil && m.chooseOnce(f) {
			m.log("piko: using the pw a login shell finds", "pw", f)
			found = m.FindPW()
		}
	}
	if found == "" {
		o := Offer{State: StateMissing}
		pl := m.pathLine()
		o.Path = &pl
		o.ByHand = &ByHand{Command: "curl -fsSL https://" + m.Host() + "/cli/install.sh | bash"}
		o.OtherPiko = tilde(m.Home, otherPikoFirst(m.Getenv("PATH"), m.Dir()))
		// The Studio's endpoint, for Install and use: where chats on an
		// endpoint have a piko of their own (not on Windows).
		if runtime.GOOS != "windows" {
			o.Endpoint = m.studioOffered()
		}
		return o
	}
	v, why := runPW(found)
	o = Offer{State: StateNoModel, Installed: &Found{Path: found, Kind: "pw", Version: v, CannotRun: why}}
	_, o.Ours = m.ours(found)
	// Whether a new terminal finds it: the line for its folder, and whether
	// the Studio's line is in that file already.
	// A program of another name (a development build, say) is not what a
	// terminal's pw or piko runs, whatever folder is on its PATH: no line.
	if filepath.Base(found) == "pw" {
		pl := PathFor(Shells{Home: m.Home, Shell: m.Getenv("SHELL"), ZDotDir: m.Getenv("ZDOTDIR"), PathEnv: m.Getenv("PATH")}, filepath.Dir(found))
		pl.Added = pl.has()
		o.Path = &pl
	}
	if m.Connected(r) {
		// Signed in as today: the Studio's chat is piko's, and nothing here
		// changes it.
		o.State, o.SignIn = StateReady, "pw"
		return o
	}
	if list, _ := m.Endpoints(); len(list) > 0 {
		// An entry of piko's own list answers, with no sign-in.
		o.State, o.SignIn = StateReady, "endpoint"
	} else if so := m.studioOffered(); so != nil {
		o.State, o.Endpoint = StateEndpoint, so
	}
	if v := o.Installed.Version; v != "" && OlderThan(v, Oldest.PW) {
		o.Reason = "This Studio needs pw " + Oldest.PW + " or newer for piko; " + found + " is " + v + "."
	}
	return o
}

// windowsOffer is the offer on Windows, where the Studio installs nothing
// and runs no piko of its own for an endpoint yet: only an ACTIVATE sign-in
// lets piko answer, through the pw the Studio runs. found is the one it
// runs (FindPW); else a pw.exe on its PATH, which it runs by name, or one
// in the platform's documented folder that it does not run until the
// person chooses it (NotUsed).
func (m *Module) windowsOffer(r *http.Request, found string) Offer {
	o := Offer{State: StateMissing, ActivateOnly: true}
	runs := found != ""
	if !runs && m.WindowsPW != nil {
		found, runs = m.WindowsPW()
	}
	if found == "" {
		return o
	}
	o.State, o.Installed = StateNoModel, &Found{Path: found, Kind: "pw"}
	if !runs {
		o.NotUsed = true
		return o
	}
	o.Installed.Version, o.Installed.CannotRun = runPW(found)
	if m.Connected(r) {
		o.State, o.SignIn = StateReady, "pw"
		return o
	}
	if v := o.Installed.Version; v != "" && OlderThan(v, Oldest.PW) {
		o.Reason = "This Studio needs pw " + Oldest.PW + " or newer for piko; " + found + " is " + v + "."
	}
	return o
}

// goos is GOOS, else runtime.GOOS.
func (m *Module) goos() string {
	if m.GOOS != "" {
		return m.GOOS
	}
	return runtime.GOOS
}

// Offered is whether r is shown piko's next step: the offer is on and piko
// cannot answer yet.
func (m *Module) Offered(r *http.Request) bool {
	s := m.State(r).State
	return s == StateMissing || s == StateNoModel || s == StateEndpoint
}

// ReadyHere reports whether piko answers here with an endpoint of its own
// list, signed in to nothing.
func (m *Module) ReadyHere(r *http.Request) bool {
	o := m.State(r)
	return o.State == StateReady && o.SignIn == "endpoint"
}

// loginShellPW is a pw on the login shell's PATH, read at most every five
// minutes, and only while the Studio finds none.
// While the shell runs, another read answers with what is known.
func (m *Module) loginShellPW() string {
	m.loginMu.Lock()
	if m.loginReading || time.Since(m.loginAt) < 5*time.Minute {
		defer m.loginMu.Unlock()
		return m.loginSeen
	}
	m.loginReading = true
	m.loginMu.Unlock()
	read := m.LoginPath
	if read == nil {
		read = func() string { return LoginShellPath(m.Getenv("SHELL"), m.Home) }
	}
	seen := ""
	for _, d := range filepath.SplitList(read()) {
		if f := filepath.Join(d, "pw"); d != "" && filepath.IsAbs(d) && runnable(f) {
			seen = f
			break
		}
	}
	m.loginMu.Lock()
	defer m.loginMu.Unlock()
	m.loginAt, m.loginSeen, m.loginReading = time.Now(), seen, false
	return seen
}

// chooseOnce keeps f as the pw CLI, once for each f found.
func (m *Module) chooseOnce(f string) bool {
	m.loginMu.Lock()
	if m.chosen == f {
		m.loginMu.Unlock()
		return false
	}
	m.chosen = f
	m.loginMu.Unlock()
	return m.Choose(f) == nil
}

// pathLine is the PATH line for the folder pw goes in.
func (m *Module) pathLine() PathLine {
	return PathFor(Shells{Home: m.Home, Shell: m.Getenv("SHELL"), ZDotDir: m.Getenv("ZDOTDIR"), PathEnv: m.Getenv("PATH"), GOOS: m.GOOS}, m.Dir())
}

// withRelease adds what Install would put here, from the platform's
// verified manifest: kept an hour for the dialog, read again where fresh.
func (m *Module) withRelease(ctx context.Context, o *Offer, fresh bool) *Manifest {
	if o.State != StateMissing {
		return nil
	}
	host := m.Host()
	m.mu.Lock()
	c := m.release
	m.mu.Unlock()
	if fresh || c == nil || c.host != host || time.Since(c.at) > time.Hour {
		src, err := m.source()
		if err != nil {
			o.Reason = err.Error()
			return nil
		}
		man, err := src.Manifest(ctx)
		if err != nil {
			var u *Unreachable
			if errors.As(err, &u) {
				o.Reason, o.Detail = u.Error(), withoutCredentials(u.Err.Error())
			} else {
				o.Reason = "pw could not be read from " + host + ": " + withoutCredentials(err.Error())
			}
			o.Again = true
			return nil
		}
		c = &cachedRelease{at: time.Now(), host: host, m: man, wire: src.WireSize(ctx, BinaryName(runtime.GOOS, runtime.GOARCH))}
		m.mu.Lock()
		m.release = c
		m.mu.Unlock()
	}
	if o.ActivateOnly {
		// Windows: the person installs pw, with the platform's installer or,
		// on a platform before it, the command that checks it against the
		// signed list; the Studio installs nothing.
		if OlderThan(c.m.ReleaseVersion, Oldest.PW) {
			o.Reason = host + " has pw " + c.m.ReleaseVersion + ", and piko in this Studio needs pw " + Oldest.PW + " or newer."
		} else if by, err := WindowsByHand("https://"+host+"/cli", c.m); err != nil {
			o.Reason = err.Error()
		} else {
			o.ByHand = &by
		}
		return nil
	}
	b, err := c.m.For(BinaryName(runtime.GOOS, runtime.GOARCH))
	if err != nil {
		o.Reason = err.Error()
		return nil
	}
	if OlderThan(c.m.ReleaseVersion, Oldest.PW) {
		o.Reason = host + " has pw " + c.m.ReleaseVersion + ", and piko in this Studio needs pw " + Oldest.PW + " or newer."
		return nil
	}
	size := c.wire
	if size <= 0 {
		size = b.Size
	}
	o.Install = &Release{Version: c.m.ReleaseVersion, Size: size, From: host, To: tilde(m.Home, m.Dir()), Kind: "pw", SHA256: b.SHA256}
	return c.m
}

func (m *Module) source() (*Source, error) {
	if m.sourceFor != nil {
		return m.sourceFor()
	}
	if u := m.Getenv("STUDIO_PIKO_PLATFORM_URL"); u != "" {
		p, err := url.Parse(u)
		if err != nil || p.Scheme != "https" || p.Host == "" {
			return nil, errors.New("STUDIO_PIKO_PLATFORM_URL must be an https address")
		}
		return PlatformSource(p.Host)
	}
	return PlatformSource(m.Host())
}

func tilde(home, p string) string {
	if r, err := filepath.Rel(home, p); err == nil && !strings.HasPrefix(r, "..") {
		return "~/" + filepath.ToSlash(r)
	}
	return p
}

// installBody is POST /api/piko/install's.
type installBody struct {
	Install bool `json:"install"`
	AddPath bool `json:"addPath"`
	// UseEndpoint: give piko the Studio's endpoint after the install, or
	// alone where piko is here, and start what answers chats on it.
	UseEndpoint bool `json:"useEndpoint"`
	// ChatModel is the model the Studio's assistant uses, which a piko chat
	// on the endpoint starts on where piko finds it there (HandedModel).
	ChatModel string `json:"chatModel,omitempty"`
}

// ErrBusy is a second install while one runs.
var ErrBusy = errors.New("piko is being installed already")

// Start begins an install in the background: the person pressed Install.
// The manifest is read again then, so a release made since the dialog
// opened is the one installed.
func (m *Module) Start(r *http.Request, addPath bool) error {
	return m.StartWith(r, true, addPath, false)
}

// StartWith is Start, with the Studio's endpoint given to piko after it
// (useEndpoint), or that alone where piko is here (install false).
func (m *Module) StartWith(r *http.Request, install, addPath, useEndpoint bool) error {
	// One that runs is said first, whatever it has done so far. An update
	// replaces pw and starts its daemons again, and a removal takes it
	// away: piko is not given the endpoint or started from that pw.
	if err := m.otherRuns(); err != nil {
		return err
	}
	o := m.State(r)
	if o.ActivateOnly {
		return errors.New("Installing piko from the Studio is not on Windows yet.")
	}
	if install && o.State != StateMissing {
		return errors.New("piko is on this computer already")
	}
	if !install && o.State == StateMissing {
		return errors.New("piko is not on this computer yet")
	}
	var e *StudioEndpoint
	if useEndpoint {
		if m.StudioEndpoint != nil {
			e = m.StudioEndpoint()
		}
		switch {
		case e == nil:
			return errors.New("this Studio has no endpoint to give piko")
		case e.Why != "":
			return fmt.Errorf("piko cannot take this endpoint: %s", e.Why)
		}
	}
	if !install {
		return m.startEndpointOnly()
	}
	m.mu.Lock()
	if err := m.otherRunsLocked(); err != nil {
		m.mu.Unlock()
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	m.cancel = cancel
	m.setProgress(Progress{Phase: PhaseDownload})
	m.mu.Unlock()
	man := m.withRelease(r.Context(), &o, true)
	if man == nil {
		m.mu.Lock()
		m.cancel = nil
		m.setProgress(Progress{Phase: "idle"})
		m.mu.Unlock()
		cancel()
		return errors.New(firstNonEmpty(o.Reason, "pw could not be read from the platform"))
	}
	m.mu.Lock()
	m.setProgress(Progress{Phase: PhaseDownload, Total: o.Install.Size, Version: man.ReleaseVersion})
	m.mu.Unlock()
	var pl *PathLine
	if addPath && o.Path != nil && !o.Path.OnPath && !o.Path.Copy {
		pl = o.Path
	}
	go func() {
		defer cancel()
		notes, login, err := m.run(ctx, man, pl)
		m.mu.Lock()
		// The install is not over until the endpoint's steps are: a second
		// press meanwhile is told so.
		defer func() { m.cancel = nil; m.mu.Unlock() }()
		if err != nil {
			// Install keeps nothing that failed; only a pw in place stays.
			m.setProgress(Progress{Phase: PhaseFailed, Error: err.Error(), Step: m.progress.Phase, Clean: true, Version: man.ReleaseVersion})
			// A manifest an install failed on is not kept: the next one reads
			// the platform again.
			m.release = nil
			m.log("piko: the install failed", "err", err.Error())
			return
		}
		model := ""
		if useEndpoint {
			m.setProgress(Progress{Phase: PhaseEndpoint, Version: man.ReleaseVersion, Notes: notes, LoginFile: login})
			m.mu.Unlock()
			step, err := m.useEndpoint(ctx)
			var said *EndpointError
			if err == nil {
				model, said = m.learnHanded(ctx)
			}
			m.mu.Lock()
			if err != nil {
				// piko stays installed: what failed is said, by its step.
				m.setProgress(Progress{Phase: PhaseFailed, Error: err.Error(), Step: step, Same: sameAgain(err), Version: man.ReleaseVersion, Notes: notes, LoginFile: login})
				m.log("piko: installed, and the endpoint not given", "err", err.Error())
				return
			}
			if why := noModel(said); why != "" {
				m.setProgress(Progress{Phase: PhaseFailed, Error: why, Step: PhaseEndpoint, Accounts: true, Version: man.ReleaseVersion, Notes: notes, LoginFile: login})
				m.log("piko: installed, and its endpoint answers with no model", "err", why)
				return
			}
		}
		m.setProgress(Progress{Phase: PhaseDone, Version: man.ReleaseVersion, Notes: notes, LoginFile: login, Model: model})
	}()
	return nil
}

// noModel is why an install that gave piko the Studio's endpoint does not
// end as done: piko's list gave none of its models, and said (its words of
// the entry) why; "" where it gave one, or the entry has fixed models.
// The way out is the endpoint's settings, in Settings, Accounts.
func noModel(said *EndpointError) string {
	switch {
	case said == nil:
		return ""
	case ListRefused(*said):
		return RefusedAtInstall(said.Host)
	}
	return strings.TrimSuffix(said.Error, ".") + ". Check the endpoint in Settings, Accounts: piko is given what you save there."
}

// sameAgain is whether a failed step meets the same however often it is
// tried: no folder has room for the endpoint daemon's socket.
func sameAgain(err error) bool {
	pe := (*pwcode.EndpointPathError)(nil)
	return errors.As(err, &pe)
}

// startEndpointOnly gives piko, which is here, the Studio's endpoint, in the
// background as an install runs.
func (m *Module) startEndpointOnly() error {
	m.mu.Lock()
	if err := m.otherRunsLocked(); err != nil {
		m.mu.Unlock()
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	m.cancel = cancel
	m.setProgress(Progress{Phase: PhaseEndpoint})
	m.mu.Unlock()
	go func() {
		defer cancel()
		step, err := m.useEndpoint(ctx)
		model := ""
		var said *EndpointError
		if err == nil {
			model, said = m.learnHanded(ctx)
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.cancel = nil
		if err != nil {
			m.setProgress(Progress{Phase: PhaseFailed, Error: err.Error(), Step: step, Same: sameAgain(err)})
			return
		}
		if why := noModel(said); why != "" {
			m.setProgress(Progress{Phase: PhaseFailed, Error: why, Step: PhaseEndpoint, Accounts: true})
			return
		}
		m.setProgress(Progress{Phase: PhaseDone, Model: model})
	}()
	return nil
}

// useEndpoint hands the Studio's endpoint to piko, then starts what
// answers chats on it; the step it failed in, and why. The endpoint is
// read when its step comes, not at the press: a key changed in Settings
// during the download is the one piko gets.
func (m *Module) useEndpoint(ctx context.Context) (string, error) {
	r := m.studioReading()
	e := r.e
	switch {
	case e == nil:
		return PhaseEndpoint, errors.New("this Studio has no endpoint to give piko now")
	case e.Why != "":
		return PhaseEndpoint, fmt.Errorf("piko cannot take this endpoint: %s", e.Why)
	}
	if _, err := m.hand(ctx, r, ""); err != nil {
		return PhaseEndpoint, err
	}
	m.mu.Lock()
	p := m.progress
	p.Phase = PhaseStart
	m.setProgress(p)
	m.mu.Unlock()
	if m.StartEndpoint != nil {
		if err := m.StartEndpoint(ctx); err != nil {
			// A folder with too long a path is said as it is: the start
			// had nothing to try.
			if pe := (*pwcode.EndpointPathError)(nil); errors.As(err, &pe) {
				return PhaseStart, err
			}
			return PhaseStart, fmt.Errorf("piko has your endpoint, and did not start: %w", err)
		}
	}
	return "", nil
}

// Stop ends a running install, until its file is put in place.
func (m *Module) Stop() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel == nil || (m.progress.Phase != PhaseDownload && m.progress.Phase != PhaseVerify) {
		return false
	}
	m.cancel()
	return true
}

func (m *Module) run(ctx context.Context, man *Manifest, pl *PathLine) ([]Note, string, error) {
	src, err := m.source()
	if err != nil {
		return nil, "", err
	}
	report := func(p Progress) {
		m.mu.Lock()
		p.Version = man.ReleaseVersion
		m.setProgress(p)
		m.mu.Unlock()
	}
	in, err := Install(ctx, src, man, m.Dir(), report)
	if err != nil {
		return nil, "", err
	}
	m.log("piko: installed", "pw", in.PW, "version", in.Version, "piko", in.Piko)
	if m.FindPW != nil {
		// The Studio looks again, so it uses this pw with no restart.
		m.FindPW()
	}
	var notes []Note
	if in.PikoNote != "" {
		notes = append(notes, Note{Phase: PhaseInstall, Text: in.PikoNote})
	}
	login := ""
	added := pl
	if pl != nil {
		report(Progress{Phase: PhasePath})
		if err := pl.Add(); err != nil {
			// pw is in place: a PATH line that could not be added does not
			// undo it, and the dialog says so and gives the line.
			m.log("piko: the PATH line was not added", "file", pl.File, "err", err.Error())
			notes = append(notes, Note{Phase: PhasePath, Text: "The line was not added to " + pl.File + ": " + err.Error() + "."})
			added = nil
		} else {
			login = m.loginMisses(pl)
		}
	}
	// What was put where, so that Remove takes away that and nothing else.
	m.keepInstall(in, added)
	return notes, login, nil
}

// loginMisses is, for bash outside macOS, the start file a login shell
// reads where that shell does not find the folder with the line in
// ~/.bashrc: the first of ~/.bash_profile, ~/.bash_login and ~/.profile
// that is there, else ~/.profile. The login shell is asked once, as a
// person's over ssh starts (login and interactive). One that cannot be
// asked is not said to miss it, and no second file is written.
func (m *Module) loginMisses(pl *PathLine) string {
	goos := m.goos()
	if pl.Shell != "bash" || goos == "darwin" {
		return ""
	}
	read := m.LoginPath
	if read == nil {
		read = func() string { return loginShellPath(m.Getenv("SHELL"), m.Home, true) }
	}
	if p := read(); p == "" || onPath(m.Dir(), p) {
		return ""
	}
	for _, f := range []string{".bash_profile", ".bash_login", ".profile"} {
		if _, err := os.Lstat(filepath.Join(m.Home, f)); err == nil {
			return "~/" + f
		}
	}
	return "~/.profile"
}

// setProgress is p the install's progress now, with m.mu held.
func (m *Module) setProgress(p Progress) {
	m.progress = p
	if m.onProgress != nil {
		m.onProgress(p)
	}
}

// Progress is the install's progress.
func (m *Module) Progress() Progress {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.progress
}

func (m *Module) log(msg string, args ...any) {
	if m.Log != nil {
		m.Log(msg, args...)
	}
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

// otherSite is whether a page of another site sent r: it may not start an
// install, nor make the Studio ask the platform.
func (m *Module) otherSite(r *http.Request) bool {
	redirect := ""
	if m.A != nil {
		redirect = m.A.Cfg.OIDC.RedirectURI
	}
	return sessions.OtherSite(r, m.Getenv("STUDIO_SELF_URL"), redirect)
}

func refuseOtherSite(w http.ResponseWriter) {
	apierr.JSON(w, http.StatusForbidden, map[string]string{"error": "A page of another site cannot install piko." + sessions.OtherSiteRemedy})
}

// Register serves GET /api/piko/offer, POST and GET /api/piko/install, and
// POST /api/piko/install/stop.
func Register(mux *http.ServeMux, a *app.App) {
	m := Of(a)
	m.Routes(mux)
}

// Routes serves m's routes on mux.
func (m *Module) Routes(mux *http.ServeMux) {
	m.endpointRoutes(mux)
	m.programRoutes(mux)
	mux.HandleFunc("GET /api/piko/offer", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		o := m.State(r)
		// The platform is asked what it would install only for the dialog,
		// after a person's click, and for a newer pw only while Settings'
		// piko page or the chat's menu is open, at most every six hours.
		q := r.URL.Query()
		// refresh=1 looks again now, past the six hours.
		look, fresh := q.Get("look") == "1" || q.Get("refresh") == "1", q.Get("refresh") == "1"
		if q.Get("install") == "1" || look {
			if m.otherSite(r) {
				refuseOtherSite(w)
				return
			}
		}
		if q.Get("install") == "1" {
			m.withRelease(r.Context(), &o, false)
		}
		if look {
			m.withUpdate(r.Context(), &o, fresh)
			m.withLoginPath(&o)
			if o.Installed != nil {
				o.Installed.PikoVersion = pikoVersionOf(o.Installed.Path)
				if o.Ours {
					o.Removal = m.removal(o.Installed.Path)
				}
			}
		}
		apierr.JSON(w, http.StatusOK, o)
	})
	mux.HandleFunc("POST /api/piko/install", func(w http.ResponseWriter, r *http.Request) {
		if m.otherSite(r) {
			refuseOtherSite(w)
			return
		}
		var b installBody
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&b); err != nil || !b.Install && !b.UseEndpoint {
			apierr.JSON(w, http.StatusBadRequest, map[string]string{"error": `Nothing was asked for: send {"install": true} or {"useEndpoint": true}.`})
			return
		}
		if m.State(r).State == StateHidden {
			apierr.JSON(w, http.StatusNotFound, map[string]string{"error": "piko is not offered on this Studio."})
			return
		}
		if b.UseEndpoint {
			m.SetChatModel(b.ChatModel)
		}
		if err := m.StartWith(r, b.Install, b.AddPath, b.UseEndpoint); err != nil {
			status := http.StatusConflict
			if !errors.Is(err, ErrBusy) && !errors.Is(err, ErrUpdating) && !errors.Is(err, ErrRemoving) {
				status = http.StatusUnprocessableEntity
			}
			apierr.JSON(w, status, map[string]any{"error": err.Error(), "phase": m.Progress().Phase})
			return
		}
		apierr.JSON(w, http.StatusAccepted, m.Progress())
	})
	mux.HandleFunc("POST /api/piko/install/stop", func(w http.ResponseWriter, r *http.Request) {
		if m.otherSite(r) {
			refuseOtherSite(w)
			return
		}
		if !m.Stop() {
			apierr.JSON(w, http.StatusConflict, map[string]any{"error": "Nothing is being downloaded now.", "phase": m.Progress().Phase})
			return
		}
		apierr.JSON(w, http.StatusAccepted, m.Progress())
	})
	mux.HandleFunc("GET /api/piko/install", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		apierr.JSON(w, http.StatusOK, m.Progress())
	})
	m.updateRoutes(mux)
}
