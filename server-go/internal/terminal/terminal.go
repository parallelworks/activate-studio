// Package terminal serves the Studio's terminal: a PTY over a WebSocket on
// this computer, on a host over ssh, or on a cluster over pw ssh.
//
// The page sends binary frames, one byte of type and the rest its payload:
//
//	0x01 resize  {"cols":N,"rows":N}
//	0x02 input   the bytes typed
//	0x06 notice  bytes no key made (mode 2031's light or dark report)
//
// and the server sends:
//
//	0x03 output  the PTY's bytes
//	0x04 exit    {"code":N}
//	0x05 error   text for a session that could not start
//
// The component that draws a terminal is the shared one proposed for
// @parallelworks/ui (foundation#859); its connection object is the page's
// side of this wire, so a different host can replace the transport without
// touching the view.
//
// Who runs it: a plain ssh site or this computer runs as the Studio's own
// POSIX user, with that user's keys and ~/.ssh/config. Both are offered
// only when sign-in is off: with sign-in on they would act as the Studio's
// account, which no person may borrow. A cluster's login
// over pw ssh runs with the viewer's own platform key in PW_API_KEY, never
// the deployment's, so people sharing a Studio act as themselves there.
package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/websocket"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/memlimit"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/sessions"
)

// The frame types on the terminal's WebSocket, in both directions. Each is
// the first byte of a binary frame; the rest is the payload.
const (
	frameResize byte = 0x01
	frameInput  byte = 0x02
	frameOutput byte = 0x03
	frameExit   byte = 0x04
	frameError  byte = 0x05
	// frameNotice is a report a program asked for by setting a mode (2031,
	// a switch between light and dark), not a key. A shell on this computer
	// gets it only while another program is in front: one killed with the
	// mode on leaves it on in the page, and its reports would be typed at
	// the shell's prompt.
	frameNotice byte = 0x06
)

const (
	defaultCols = 80
	defaultRows = 24
	maxCols     = 500
	maxRows     = 300
	// A cluster's site, or one of its own pw://owner/name addresses, with
	// no shell metacharacter; pw ssh receives it as one argument.
	pwSite = `^(?:pw://[A-Za-z0-9_.@-]{1,120}/)?[A-Za-z0-9][A-Za-z0-9_.-]{0,119}$`
)

var pwSiteRe = regexp.MustCompile(pwSite)

// winsize is a PTY's columns and rows.
type winsize struct{ Cols, Rows uint16 }

// ptyProc is a program started on a pseudo-terminal: the terminal's bytes,
// its size, and the program's end. A PTY on Linux and macOS (pty_unix.go),
// a pseudo console on Windows (pty_windows.go).
type ptyProc interface {
	io.ReadWriteCloser
	// Resize tells the program its viewport changed.
	Resize(winsize) error
	// Wait waits for the program to end and is its exit status, -1 when
	// that is not known.
	Wait() int
	// Kill ends the program.
	Kill()
}

// shellInFront is whether the program the PTY started is its foreground
// process group, so no program it started is in front; false where the
// PTY cannot say (Windows).
func shellInFront(p ptyProc) bool {
	f, ok := p.(interface{ ForegroundIsOwn() bool })
	return ok && f.ForegroundIsOwn()
}

// canTell is whether the PTY can say who is in front (shellInFront): not
// on Windows.
func canTell(p ptyProc) bool {
	_, ok := p.(interface{ ForegroundIsOwn() bool })
	return ok
}

// Routes serves the terminal's routes.
type Routes struct {
	p    *platform.Platform
	a    *app.App
	pool *remote.Pool

	viewer     func(*http.Request) (*platform.Viewer, error)
	key        func(*platform.Viewer) (string, error)
	sameOrigin func(*http.Request) bool
	// sections is the deployment's sidebar pages (settings' sections); an
	// empty list is every page.
	sections func() []string
	// closed: the Studio could not read its settings file, so the terminal
	// is off whatever the pages say (settings.Effective's TerminalClosed).
	closed func() bool
	// roots is each library the viewer sees with its folder and the system
	// it is on (kb.LibraryRoots), for a shell opened in a library.
	roots func(*http.Request) ([]kb.LibraryRoot, error)
	// wake starts the viewer's user workspace and returns once it runs:
	// pw ssh connects only to a running one, and an idle workspace is
	// scaled down, so it is usually off when a shell is asked for.
	wake func(ctx context.Context, key string) error
	// started is when a person's workspace was last asked to start ahead
	// of time (startWorkspace), by key, so a page reloaded in a loop asks
	// once every few minutes.
	mu      sync.Mutex
	started map[string]time.Time
	// startAhead requests a start without waiting; nil is the pw CLI's.
	startAhead func(key string)
	// piko is the Studio's piko service (piko.go), nil for its one;
	// pikoOff is platform.PikoOff's answer, nil for its own; os is the
	// system, "" for this one's. Tests set them.
	piko    func() pikoSide
	pikoOff func() string
	os      string
	// live is the open terminals (live.go); pingEvery is how often a page
	// is asked whether it is still there, pingEvery's constant where 0.
	live      terminals
	pingEvery time.Duration
}

// Register registers the terminal's WebSocket route.
func Register(mux *http.ServeMux, a *app.App, p *platform.Platform) {
	pool, _ := libraries.SharedRemote(a)
	r := &Routes{p: p, a: a, pool: pool, viewer: p.ViewerOf, sameOrigin: sessions.SameOrigin,
		sections: func() []string { return a.Settings.Effective().Sections },
		closed:   func() bool { return a.Settings.Effective().TerminalClosed },
		roots: func(r *http.Request) ([]kb.LibraryRoot, error) {
			if kb.Default == nil {
				return nil, nil
			}
			return kb.Default.LibraryRoots(r)
		}}
	r.key = r.terminalKey
	r.attach(a)
	r.startAhead = func(key string) {
		go func() {
			_, _ = p.Exec(context.Background(), []string{"workspace", "start"}, platform.ExecOptions{Timeout: 2 * time.Minute, Env: map[string]string{"PW_API_KEY": key}})
		}()
	}
	r.wake = func(ctx context.Context, key string) error {
		// Left as it is when already running; --wait returns once it is up.
		_, err := p.Exec(ctx, []string{"workspace", "start", "--wait"}, platform.ExecOptions{Timeout: 5 * time.Minute, Env: map[string]string{"PW_API_KEY": key}})
		return err
	}
	mux.HandleFunc("GET /api/terminal/ready", platform.Handler(a.Log, r.ready))
	mux.HandleFunc("GET /api/terminal/socket", r.socket)
	mux.HandleFunc("GET /api/terminal/libraries", platform.Handler(a.Log, r.libraries))
	mux.HandleFunc("POST /api/terminal/workspace/start", platform.Handler(a.Log, r.startWorkspace))
}

// ClosedWhileUnread is the refusal of a terminal while the Studio cannot
// read its settings file, which may have turned the terminal off.
const ClosedWhileUnread = "The terminal is off until the Studio can read its settings file again (an administrator sees which file in Settings)."

// on is whether the terminal is among the Studio's sidebar pages: an empty
// list is every page.
func (s *Routes) on() bool {
	if s.closed != nil && s.closed() {
		return false
	}
	if s.sections == nil {
		return true
	}
	l := s.sections()
	return len(l) == 0 || slices.Contains(l, "terminal")
}

// prepare runs the checks a terminal and a readiness look share: who asks,
// their credential, and the target.
func (s *Routes) prepare(r *http.Request) (target, string, error) {
	if s.closed != nil && s.closed() {
		return target{}, "", platform.KbError(403, ClosedWhileUnread)
	}
	if !s.on() {
		return target{}, "", platform.KbError(403, "The terminal is switched off on this Studio (Settings, General, sidebar pages).")
	}
	v, err := s.viewer(r)
	if err != nil {
		return target{}, "", err
	}
	// A request the server answered only in warn mode (sessions.Own) is
	// held to the terminal's rule before that check.
	if !v.AuthEnabled && !sessions.WarnedAtOwnHost(r) {
		return target{}, "", platform.KbError(403, "With sign-in off, a terminal opens only from this computer's own address (localhost or an IP address).")
	}
	key, err := s.key(v)
	if err != nil {
		return target{}, "", err
	}
	t, err := parseTarget(r.URL.Query())
	if err != nil {
		return target{}, "", err
	}
	if t.library != "" {
		if t, err = s.libraryTarget(r, t.library); err != nil {
			return target{}, "", err
		}
	}
	if t.piko != "" {
		if t, err = s.pikoPlace(r, t); err != nil {
			return target{}, "", err
		}
		allowed := s.pikoAllowed
		if t.pikoThere {
			allowed = s.pikoThereAllowed
		}
		if err := allowed(v); err != nil {
			return target{}, "", err
		}
	}
	// Agentsites.LocalSiteAllowed, for the same reason: the shell runs as
	// the Studio's account, so with sign-in on no person may have it.
	if t.local && v.AuthEnabled {
		return target{}, "", platform.KbError(409, "A shell on this computer runs as the Studio's own account, so with sign-in on it is not offered. Open a cluster instead, where your own ACTIVATE sign-in logs you in as yourself.")
	}
	// A plain ssh host logs in with that same account's ssh keys, so it is
	// the Studio's identity too, whoever asks: offered only with sign-in
	// off, as libraries over ssh are (libraries.SSHSingleUser).
	if v.AuthEnabled && !t.local && remote.IsSSH(t.site) {
		return target{}, "", platform.KbError(409, "A shell on an ssh host logs in with the ssh keys of the account the Studio runs as, so with sign-in on it is not offered. Open your workspace or a cluster instead, where your own ACTIVATE sign-in logs you in as yourself.")
	}
	if !t.local && !remote.IsSSH(t.site) && key == "" {
		where := "a cluster"
		if t.workspace {
			where = "your workspace"
		}
		return target{}, "", platform.KbError(409, "A terminal on "+where+" opens with your own ACTIVATE sign-in. Sign in with ACTIVATE under Settings, Accounts, then try again.")
	}
	return t, key, nil
}

// libraryTarget is a shell in a library's folder, on the system that holds
// it: this computer, a host over ssh, or a cluster over pw ssh. Only a
// library the viewer sees, as the Library and pw code's chat here name its
// folder, without going there.
func (s *Routes) libraryTarget(r *http.Request, id string) (target, error) {
	roots, err := s.roots(r)
	if err != nil {
		return target{}, err
	}
	for _, at := range roots {
		if at.Lib.ID != id {
			continue
		}
		t := target{label: at.Lib.Label, dir: at.Root}
		switch {
		case at.Site == "":
			t.local = true
		case at.SSH || remote.IsSSH(at.Site):
			t.site = at.Site
		case pwSiteRe.MatchString(at.Site):
			t.site = at.Site
		default:
			return target{}, platform.KbError(409, "The terminal cannot open the system "+at.Lib.Label+" is on.")
		}
		return t, nil
	}
	return target{}, platform.KbError(404, "That library has no folder a terminal can open: a bucket, an index connected on its own, or one read through another host.")
}

// startAheadEvery is how often a person's workspace is asked to start
// ahead of time at most.
const startAheadEvery = 3 * time.Minute

// startWorkspace is POST /api/terminal/workspace/start, sent when the
// Studio's page loads. Where people sign in, + opens the viewer's own
// workspace, which the platform scales down when idle; asking for it to
// start as the page loads, as ACTIVATE does at sign-in, has it up by the
// time a shell is opened. Elsewhere + is this computer and the workspace
// starts only when its shell is picked, so nothing is asked.
func (s *Routes) startWorkspace(w http.ResponseWriter, r *http.Request) (any, error) {
	if s.sameOrigin != nil && !s.sameOrigin(r) {
		return nil, platform.KbError(403, "Only the Studio's own pages start a workspace.")
	}
	v, err := s.viewer(r)
	if err != nil {
		return nil, err
	}
	if !v.AuthEnabled || !s.on() {
		return jsonv.NewObject("started", false), nil
	}
	key, err := s.key(v)
	if err != nil || key == "" {
		return jsonv.NewObject("started", false), nil
	}
	s.mu.Lock()
	if s.started == nil {
		s.started = map[string]time.Time{}
	}
	for k, at := range s.started {
		if time.Since(at) > startAheadEvery {
			delete(s.started, k)
		}
	}
	due := time.Since(s.started[key]) > startAheadEvery
	if due {
		s.started[key] = time.Now()
	}
	s.mu.Unlock()
	if due && s.startAhead != nil {
		s.startAhead(key)
	}
	return jsonv.NewObject("started", due), nil
}

// libraries is GET /api/terminal/libraries: the libraries a shell can open
// in, for the menu beside +. A library on this computer or on an ssh host
// is left out where sign-in is on, as those shells are. piko says whether
// the menu offers piko's list of chats: false where it never opens here
// (sign-in on, Windows, piko off for this account), as pikoAllowed says.
func (s *Routes) libraries(w http.ResponseWriter, r *http.Request) (any, error) {
	v, err := s.viewer(r)
	if err != nil {
		return nil, err
	}
	roots, err := s.roots(r)
	if err != nil {
		return nil, err
	}
	out := []any{}
	for _, at := range roots {
		if v.AuthEnabled && (at.Site == "" || at.SSH || remote.IsSSH(at.Site)) {
			continue
		}
		where := "This computer"
		if at.Site != "" {
			where = remote.ShortName(at.Site)
			if at.SSH || remote.IsSSH(at.Site) {
				where = remote.SiteName(at.Site)
			}
		}
		out = append(out, jsonv.NewObject("id", at.Lib.ID, "label", at.Lib.Label, "where", where, "folder", at.Root))
	}
	return jsonv.NewObject("libraries", out, "piko", s.pikoAllowed(v) == nil), nil
}

// ready is GET /api/terminal/ready: the checks the socket makes, as JSON,
// so a page can say why a terminal would be refused before opening one.
func (s *Routes) ready(w http.ResponseWriter, r *http.Request) (any, error) {
	t, key, err := s.prepare(r)
	if err == nil {
		switch {
		case t.pikoThere:
			// Built, not started.
			_, err = s.pikoThereCommand(t, key)
		case t.piko != "":
			// What the socket would check, starting no daemon.
			err = s.pikoCheck(r, t)
		default:
			_, err = s.command(t, key)
		}
	}
	if err != nil {
		var kb *apierr.Error
		if r.URL.Query().Get("kind") == "piko" && errors.As(err, &kb) {
			// For piko, whether the refusal stands whatever the person
			// does in the chat: the page then offers no button.
			apierr.JSON(w, kb.Status, map[string]any{"error": kb.Message, "standing": isStanding(err)})
			return nil, nil
		}
		return nil, err
	}
	return jsonv.NewObject("label", t.label, "local", t.local), nil
}

// target is where a terminal opens: this computer, or a site the Studio
// already knows how to reach.
type target struct {
	local bool
	site  string // "" for this computer
	label string
	// dir is the folder the shell starts in, "" for the login's own home.
	dir string
	// library is the library asked for, before it is resolved to the
	// system and folder it is on.
	library string
	// workspace is the viewer's own user workspace (pw ssh workspace),
	// which is started before its shell opens.
	workspace bool
	// piko is piko on a chat (piko.go): a chat's session ID, or
	// pwcode.ResumePick for piko's list of chats; "" for a shell.
	piko string
	// pikoThere: the chat runs on a cluster or the viewer's workspace, at
	// site, which the terminal reaches as the viewer (pikoThereCommand);
	// otherwise piko opens on this computer.
	pikoThere bool
}

// parseTarget reads the request's connection: kind=local (the default),
// kind=ssh with destination/port/sshOptions, kind=pw with site, kind=library
// with library, or kind=piko with session (none for piko's list of chats).
func parseTarget(q url.Values) (target, error) {
	switch kind := q.Get("kind"); kind {
	case "", "local":
		return target{local: true, label: "This computer"}, nil
	case "ssh":
		dest, port, opts, err := remote.SSHDest(q.Get("destination"), q.Get("port"), q.Get("sshOptions"))
		if err != nil {
			return target{}, err
		}
		p := 0
		if port != nil {
			p = *port
		}
		site, err := remote.SSHSite(dest, p, opts)
		if err != nil {
			return target{}, err
		}
		return target{site: site, label: remote.SiteName(site)}, nil
	case "library":
		id := strings.TrimSpace(q.Get("library"))
		if id == "" || len(id) > 200 {
			return target{}, platform.KbError(400, "library: a library's id.")
		}
		return target{library: id}, nil
	case "pw":
		site := strings.TrimSpace(q.Get("site"))
		if !pwSiteRe.MatchString(site) {
			return target{}, platform.KbError(400, "site: a cluster's name, or pw://owner/name.")
		}
		// pw ssh reads "workspace" as the viewer's user workspace.
		return target{site: site, label: remote.ShortName(site), workspace: site == "workspace"}, nil
	case "piko":
		id := strings.TrimSpace(q.Get("session"))
		if id == "" {
			return target{local: true, label: "piko", piko: pwcode.ResumePick}, nil
		}
		if !pwcode.IsRouteID(id) {
			return target{}, platform.KbError(400, "session: a piko chat's id.")
		}
		return target{local: true, label: "piko", piko: id}, nil
	default:
		return target{}, platform.KbError(400, "kind: local, ssh, pw, library or piko.")
	}
}

// terminalKey is the credential a site's login runs with. With sign-in on
// the viewer must be signed in; a cluster needs their own platform key, and
// the deployment's is never used for them. This computer and a plain ssh
// site need no platform key (the latter uses the Studio user's own ssh).
func (s *Routes) terminalKey(v *platform.Viewer) (string, error) {
	if v == nil {
		return "", platform.KbError(401, "Sign in to the Studio to open a terminal.")
	}
	if v.AuthEnabled || v.User != nil {
		if v.UserID() == "" {
			return "", platform.KbError(401, "Sign in to the Studio to open a terminal.")
		}
	}
	key, _ := s.p.KeyFor(v)
	return key, nil
}

// command is the process the PTY runs: the user's login shell here
// (localShell), or the ssh / pw ssh login on a site.
func (s *Routes) command(t target, key string) (*exec.Cmd, error) {
	if t.local {
		cmd := localShell()
		// Not the deployment's secrets: this shell is for a person, and
		// PW_API_KEY, model keys and cloud tokens are not theirs to read.
		cmd.Env = platform.WithoutSecrets(os.Environ())
		if t.dir != "" {
			if st, err := os.Stat(t.dir); err != nil || !st.IsDir() {
				return nil, platform.KbError(409, "The folder of "+t.label+" is not on this computer any more.")
			}
			cmd.Dir = t.dir
		} else if home, err := os.UserHomeDir(); err == nil {
			cmd.Dir = home
		}
		return withTerm(cmd), nil
	}
	if !remote.IsSSH(t.site) && key == "" {
		return nil, platform.KbError(409, "A terminal on a cluster opens with your own ACTIVATE sign-in. Sign in with ACTIVATE under Settings, Accounts, then try again.")
	}
	cmd, err := s.pool.InteractiveCommand(t.site, key, t.dir)
	if err != nil {
		return nil, platform.KbError(400, err.Error())
	}
	return withTerm(cmd), nil
}

// movedOn is what a shell on t calls as its output comes and as its input
// goes through, where both go over the pool's shared connection: a login
// shell on a plain ssh site (InteractiveCommand), whose bytes show the
// connection works (remote.Pool.Heard). A paste that holds a slow link's
// queue then keeps a query beside it from being taken for dead
// (remote/answer.go). nil for any other.
func (s *Routes) movedOn(t target) func() {
	if !s.overShared(t) {
		return nil
	}
	return s.pool.Heard(t.site)
}

// overShared is whether a shell on t is a login shell on a plain ssh site,
// which signs in over the pool's shared connection.
func (s *Routes) overShared(t target) bool {
	return !t.local && t.piko == "" && !t.pikoThere && remote.IsSSH(t.site) && s.pool != nil
}

// termValue is the terminal the page draws with: xterm.js, which speaks
// xterm-256color.
const termValue = "xterm-256color"

// colorValue is the color the page draws: xterm.js draws 24-bit color, and
// a program not told so (by COLORTERM, since TERM cannot say it) falls back
// to the 256-color palette. piko's band behind a message is then a fixed
// grey instead of a step off the terminal's own background.
const colorValue = "truecolor"

// withTerm tells the shell what terminal draws it, replacing any TERM and
// COLORTERM it would inherit. The app starts from the desktop, which has
// no TERM, and zsh's line editor then stops moving the cursor: Backspace
// writes a bare space and a shorter history line is appended after the
// longer one. A Studio started from a terminal of its own would pass on
// that terminal's COLORTERM. ssh and pw ssh forward TERM from their own
// environment, so the remote login gets it too; COLORTERM reaches a remote
// shell only where the ssh client sends it (SendEnv) and the server takes
// it (AcceptEnv), and the usual defaults do neither.
func withTerm(cmd *exec.Cmd) *exec.Cmd {
	env := cmd.Env
	if env == nil {
		env = os.Environ()
	}
	out := make([]string, 0, len(env)+2)
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); k == "TERM" || k == "COLORTERM" {
			continue
		}
		out = append(out, kv)
	}
	cmd.Env = append(out, "TERM="+termValue, "COLORTERM="+colorValue)
	return cmd
}

// socket is GET /api/terminal/socket: a WebSocket whose binary frames are
// the terminal's input and output.
func (s *Routes) socket(w http.ResponseWriter, r *http.Request) {
	if !isWebSocket(r) {
		apierr.Write(w, s.a.Log, platform.KbError(400, "This address takes a WebSocket from the Studio's terminal."))
		return
	}
	if !s.sameOrigin(r) {
		apierr.Write(w, s.a.Log, platform.KbError(403, "A terminal opens only from the Studio's own pages."))
		return
	}
	t, key, err := s.prepare(r)
	if err != nil {
		apierr.Write(w, s.a.Log, err)
		return
	}
	var cmd *exec.Cmd
	switch {
	case t.pikoThere:
		cmd, err = s.pikoThereCommand(t, key)
	case t.piko != "":
		cmd, err = s.pikoCommand(r.Context(), r, t)
	default:
		cmd, err = s.command(t, key)
	}
	if err != nil {
		apierr.Write(w, s.a.Log, err)
		return
	}
	size := winsize{Cols: sizeOf(r, "cols", defaultCols, maxCols), Rows: sizeOf(r, "rows", defaultRows, maxRows)}
	moved := s.movedOn(t)
	heard := new(atomic.Int64)
	heard.Store(time.Now().UnixNano())
	// A login shell on this computer, whose PTY says who is in front.
	shellHere := t.local && t.piko == "" && !t.pikoThere
	// open starts the shell, tied to the request: a page that goes away
	// takes the shell with it.
	open := func() (ptyProc, error) {
		ptmx, err := startPTY(cmd, size)
		if err != nil {
			return nil, err
		}
		// A cluster's shell starts in its home (pw ssh gives a command no
		// tty), so the cd is typed for it; the login reads it once it is up.
		if t.dir != "" && !t.local && !remote.IsSSH(t.site) {
			_, _ = ptmx.Write(remote.TypeCd(t.dir))
		}
		context.AfterFunc(r.Context(), func() {
			_ = ptmx.Close()
			ptmx.Kill()
		})
		if s.overShared(t) {
			// A sign-in the person makes here that goes through clears a
			// refusal the Studio kept for the computer (WatchSignIn).
			go s.pool.WatchSignIn(r.Context(), t.site)
		}
		return ptmx, nil
	}
	var handler func(ws *websocket.Conn)
	if t.workspace && s.wake != nil {
		// The start can take minutes, so the socket opens first and the
		// pane says what it waits for, instead of hanging on "connecting".
		handler = func(ws *websocket.Conn) {
			ws.PayloadType = websocket.BinaryFrame
			in, gone := readFrames(ws)
			_, _ = ws.Write(append([]byte{frameOutput}, "Starting your workspace if it is off…\r\n"...))
			// The request's context ends only after this handler returns
			// (the connection is hijacked), so a page closed during the
			// start ends it here, not after its 5-minute limit.
			ctx, cancel := context.WithCancel(r.Context())
			done := make(chan error, 1)
			go func() { done <- s.wake(ctx, key) }()
			select {
			case err := <-done:
				cancel()
				if err != nil {
					s.a.Log.Warn("terminal: workspace start", "err", err)
					_, _ = ws.Write(append([]byte{frameOutput}, "The workspace did not report running; trying anyway.\r\n"...))
				}
			case <-gone:
				cancel()
				<-done
				return
			}
			ptmx, err := open()
			if err != nil {
				_, _ = ws.Write(append([]byte{frameError}, "The terminal could not start: "+err.Error()...))
				return
			}
			s.serve(ws, in, ptmx, shellHere, heard, moved)
		}
	} else {
		ptmx, err := open()
		if err != nil {
			apierr.Write(w, s.a.Log, platform.KbError(502, "The terminal could not start: "+err.Error()))
			return
		}
		handler = func(ws *websocket.Conn) {
			in, _ := readFrames(ws)
			s.serve(ws, in, ptmx, shellHere, heard, moved)
		}
	}
	srv := websocket.Server{
		Handshake: func(*websocket.Config, *http.Request) error { return nil },
		Handler:   handler,
	}
	srv.ServeHTTP(hijacker{w, heard}, r)
}

func sizeOf(r *http.Request, name string, def, max int) uint16 {
	n := def
	if v := r.URL.Query().Get(name); v != "" {
		if p, err := parseUint(v); err == nil && p > 0 && p <= max {
			n = p
		}
	}
	return uint16(n)
}

func parseUint(s string) (int, error) {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' || n > 1_000_000 {
			return 0, errors.New("not a number")
		}
		n = n*10 + int(c-'0')
	}
	if len(s) == 0 {
		return 0, errors.New("not a number")
	}
	return n, nil
}

// serve moves bytes between the WebSocket and the PTY until either side
// ends.
// readFrames reads the page's frames for the socket's whole life: in
// carries them, and is closed, with gone, when the page goes away. Frames
// typed while a workspace starts wait in it for the shell.
func readFrames(ws *websocket.Conn) (in <-chan []byte, gone <-chan struct{}) {
	ws.MaxPayloadBytes = 1 << 20
	c := make(chan []byte, 64)
	g := make(chan struct{})
	go func() {
		defer close(c)
		for {
			var b []byte
			if err := websocket.Message.Receive(ws, &b); err != nil {
				close(g)
				return
			}
			select {
			case c <- b:
			case <-g:
			}
		}
	}()
	return c, g
}

// serve runs the socket over ptmx. shellHere is a login shell on this
// computer, which a notice reaches only while another program is in front.
// heard is when the page last sent anything (hijacker); the shell counts
// among the open terminals while this runs (live.go). moved, where set, is
// called as the shell's output comes and its input goes through (movedOn).
func (s *Routes) serve(ws *websocket.Conn, in <-chan []byte, ptmx ptyProc, shellHere bool, heard *atomic.Int64, moved func()) {
	ws.PayloadType = websocket.BinaryFrame
	var wmu sync.Mutex
	sentExit := false
	send := func(kind byte, payload []byte) {
		wmu.Lock()
		defer wmu.Unlock()
		if sentExit {
			return
		}
		sentExit = kind == frameExit
		b := make([]byte, 1+len(payload))
		b[0] = kind
		copy(b[1:], payload)
		_ = ws.SetWriteDeadline(time.Now().Add(20 * time.Second))
		_, _ = ws.Write(b)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	began := time.Now().Add(-time.Second)

	// Counted while the shell runs; told when the Studio stops, so the
	// pane says why it ended.
	defer s.live.add(&liveTerm{ptmx: ptmx, shellHere: shellHere, heard: heard, ended: func(reason string) {
		send(frameExit, stoppedExit(reason))
	}})()
	// A page asked whether it is there (a WebSocket ping, which a browser
	// answers by itself), so one that went away without closing stops
	// counting as in use (live.go).
	go func() {
		every := s.pingEvery
		if every <= 0 {
			every = pingEvery
		}
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				wmu.Lock()
				if !sentExit {
					ws.PayloadType = websocket.PingFrame
					_ = ws.SetWriteDeadline(time.Now().Add(20 * time.Second))
					_, _ = ws.Write([]byte{})
					ws.PayloadType = websocket.BinaryFrame
				}
				wmu.Unlock()
			}
		}
	}()

	exited := make(chan int, 1)
	go func() { exited <- ptmx.Wait() }()

	outputDone := make(chan struct{})
	go func() {
		defer close(outputDone)
		buf := make([]byte, 32<<10)
		for {
			n, err := ptmx.Read(buf)
			if n > 0 {
				if moved != nil {
					moved()
				}
				send(frameOutput, buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()

	// The page's input and resizes to the PTY.
	go func() {
		for b := range in {
			if len(b) == 0 {
				continue
			}
			switch b[0] {
			case frameInput:
				if len(b) > 1 {
					// What the person types or pastes going through to the
					// shell shows the shared connection works, as its output
					// does: a write the shell does not take blocks.
					if n, _ := ptmx.Write(b[1:]); n > 0 && moved != nil {
						moved()
					}
				}
			case frameNotice:
				if len(b) > 1 && !(shellHere && shellInFront(ptmx)) {
					_, _ = ptmx.Write(b[1:])
				}
			case frameResize:
				var sz struct {
					Cols int `json:"cols"`
					Rows int `json:"rows"`
				}
				if json.Unmarshal(b[1:], &sz) == nil && sz.Cols > 0 && sz.Rows > 0 && sz.Cols <= maxCols && sz.Rows <= maxRows {
					_ = ptmx.Resize(winsize{Cols: uint16(sz.Cols), Rows: uint16(sz.Rows)})
				}
			}
		}
		cancel()
		_ = ptmx.Close()
	}()

	select {
	case code := <-exited:
		// Drain the final output, but a background child can keep the PTY open after the shell exits.
		select {
		case <-outputDone:
		case <-time.After(time.Second):
		case <-ctx.Done():
		}
		// Stopped for the Studio's memory limit: the person reads why.
		// (Only Linux's Governor stops a terminal; its PTY has a pid.)
		if p, ok := ptmx.(interface{ Pid() int }); ok && p.Pid() > 0 {
			if why := memlimit.ReasonFor(p.Pid(), began); why != "" {
				send(frameOutput, []byte("\r\n"+why+"\r\n"))
			}
		}
		b, _ := json.Marshal(map[string]int{"code": code})
		send(frameExit, b)
	case <-ctx.Done():
	}
	_ = ptmx.Close()
	ptmx.Kill()
}

// isWebSocket is whether the request asks to become a WebSocket.
func isWebSocket(r *http.Request) bool {
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return false
	}
	for _, v := range r.Header.Values("Connection") {
		for _, t := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(t), "upgrade") {
				return true
			}
		}
	}
	return false
}
