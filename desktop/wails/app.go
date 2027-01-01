package main

// The window's side: what it shows (the start page, the Studio, the error),
// how it follows the server through restarts and port changes, and the
// shim each Studio page gets.

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/parallelworks/activate-studio/desktop/wails/reopenplace"
	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed shell/shim.js
var shimJS string

//go:embed shell/selftest.js
var selftestJS string

//go:embed shell/starthere.js
var startHereJS string

type Config struct {
	Tree      string // the payload tree (Linux app); empty when run from a checkout
	RunScript string // Tree/studio-run.sh
	AppDir    string // holds server/dist/main.js and web/dist
	Node      string
	// GoServer and SemanticMap: the Go front server and map binary, with
	// STUDIO_GO_SERVER=1 (goServerPaths); empty otherwise.
	GoServer    string
	SemanticMap string
	DataDir     string
	KBRoot      string // the default documents folder, when studio.env names none
	// Wails' asset origin on this platform, where the start page is shown.
	StartOrigin string

	// The self test (selftest.go).
	Test       bool
	TestPlan   string // install, or hold
	TestDir    string
	TestFolder string // chooseFolder's answer
	TestSearch string // "words:file name": a search the page runs and must find
	// TestVCRuntime: the DLLs the Windows Visual C++ check looks for in the
	// self test, "default" for its own list; empty, it does not run
	// (vcruntime_windows.go).
	TestVCRuntime string
	// FocusGuard: hold the window's focus handling while a dialog is open
	// (Windows; see focusguard_windows.go).
	FocusGuard bool

	// macOS: the app bundle and its launcher (Contents/Resources/launcher.sh),
	// which starts the background server; empty elsewhere.
	Bundle   string
	Launcher string
}

type ShellState struct {
	Phase     string `json:"phase"` // starting, ready, failed, stopping
	Message   string `json:"message"`
	StudioURL string `json:"studioURL"`
}

type App struct {
	ctx    context.Context
	cfg    Config
	sup    serverRunner
	proxy  *Proxy
	bridge *Bridge
	test   *SelfTest
	// ranJS, in tests, takes the scripts run in the window.
	ranJS func(string)

	inst      *instance
	localPort int
	local     *http.Server
	// starts counts the servers started (onServerEvent), so a stop's words
	// never stand over the next server's state (whileStopping).
	starts int

	mu       sync.Mutex
	state    ShellState
	barColor string // the title bar's, #rrggbb (titlebar.go)
	// compactTitle: a classification banner is shown, and the window
	// controls sit at a plain title bar's height over it (titlebar.go).
	compactTitle bool
	// zoom: the web view's page zoom (zoom.go).
	zoom float64
	// zoomOrder keeps each change of zoom with its apply (setZoom).
	zoomOrder sync.Mutex
	// placeRestored: the window took the place the last launch closed it
	// in, already kept on a screen (window_windows.go), so fitWindow leaves
	// it there.
	placeRestored bool
	moved         *struct {
		port int
		hash string
	}
	// unsaved: the page's file editor holds text not saved, as the page
	// last said (Bridge.Unsaved).
	unsaved atomic.Bool
	// closing: a person's close waiting for the page's answer, or the shell
	// quitting by itself (closeask.go).
	closing closeAsk
	// place: where the window that reopened this one was (package reopenplace),
	// for the start page's first open of the Studio.
	place reopenplace.Place
	// pagePlace: where the page is now and who for, as it last said
	// (Bridge.KeepPlace, Windows only), kept as the window quits for an
	// update there.
	pagePlace reopenplace.Held
}

func NewApp(cfg Config) *App {
	a := &App{cfg: cfg}
	a.bridge = &Bridge{app: a}
	a.proxy = NewProxy(a)
	a.state = ShellState{Phase: "starting", Message: "Starting ACTIVATE Studio…"}
	if cfg.Launcher != "" {
		a.sup = newLauncherServer(cfg, a.onServerEvent)
		if cfg.Test {
			a.test = NewSelfTest(a)
		}
		return a
	}
	a.sup = &Supervisor{
		RunScript:   cfg.RunScript,
		Tree:        cfg.Tree,
		Node:        cfg.Node,
		Script:      filepath.Join(cfg.AppDir, "server", "dist", "main.js"),
		GoServer:    cfg.GoServer,
		SemanticMap: cfg.SemanticMap,
		AppDir:      cfg.AppDir,
		DataDir:     cfg.DataDir,
		KBRoot:      cfg.KBRoot,
		Events:      a.onServerEvent,
	}
	// Windows: the server runs on in the background when the window closes,
	// as on the Mac, and the window attaches to it (bghost.go).
	if r := backgroundRunner(cfg, a.onServerEvent); r != nil {
		a.sup = r
	}
	if cfg.Test {
		a.test = NewSelfTest(a)
	}
	return a
}

// startup runs once the window exists (Wails OnStartup).
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	// Windows: the place it was closed in, before fitWindow looks at it.
	a.nativeWindow()
	a.fitWindow()
	wruntime.OnFileDrop(ctx, a.onFileDrop)
	// TERM, INT or HUP (a logout, kill, Ctrl-C) stop the server first.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		<-sig
		a.sup.Stop()
		a.quit()
	}()
	// Windows: the session's end (a sign-out, a restart or shut down)
	// stops the server this window runs, or waits for the background
	// server to stop its own (sessionend.go).
	a.watchSessionEnd()
	if a.test != nil {
		a.test.start()
	}
	// Opened from its disk image: the window offers to install it, and this
	// copy starts no server (installoffer_darwin.go).
	if a.offerInstall() {
		return
	}
	go a.sup.Run()
	a.platformStarted()
}

// fitWindow shrinks the window to fit the screen it opened on. Wails creates
// it at windowWidth x windowHeight whatever the display is; on a smaller
// desktop it hangs off the edges, with the title bar above the top of the
// screen, and the window looks fullscreen and cannot be moved back. The
// margins leave the title bar and the taskbar or dock visible. It starts
// from the window's current size, not Wails' default: on a Mac the frame
// saved at the last quit is restored before this runs (macwindow_darwin.go),
// and resizing it here would lose it on every launch, so a size other than
// the default is left alone unless it is larger than the screen.
func (a *App) fitWindow() {
	if a.test != nil {
		// The self test's screenshots compare against fixed positions (the
		// zoom check's menu, the title bar's controls); leave the window at
		// the size the test expects.
		return
	}
	if a.placeRestored {
		// Where the window was closed, pulled onto the monitor it is on,
		// not moved to the primary one.
		return
	}
	// On Windows the monitor's work area is read directly: Wails'
	// ScreenGetAll answers a size that does not match the surface a remote
	// desktop session draws on, so a window fitted from it still hangs off
	// the edges.
	if x, y, w, h, ok := workArea(); ok {
		fitTo(a, x, y, w, h)
		return
	}
	screens, err := wruntime.ScreenGetAll(a.ctx)
	if err != nil || len(screens) == 0 {
		return
	}
	scr := screens[0]
	for _, s := range screens {
		if s.IsCurrent {
			scr = s
			break
		}
		if s.IsPrimary {
			scr = s
		}
	}
	fitTo(a, 0, 0, scr.Size.Width, scr.Size.Height)
}

// fitTo sizes the window to fit w x h at x, y and centers it there, leaving
// a margin so the title bar and the taskbar or dock stay visible.
func fitTo(a *App, x, y, w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	maxW, maxH := w-40, h-40
	if maxW < windowMinW {
		maxW = w
	}
	if maxH < windowMinH {
		maxH = h
	}
	cw, ch := wruntime.WindowGetSize(a.ctx)
	if cw <= 0 || ch <= 0 {
		cw, ch = windowWidth, windowHeight
	}
	// Windows rounds a size through the display's scale, so a custom scale
	// can read the default back a pixel off.
	near := func(x, y int) bool { return x-y <= 2 && y-x <= 2 }
	if (!near(cw, windowWidth) || !near(ch, windowHeight)) && cw <= w && ch <= h {
		// A size someone chose (a frame restored on a Mac) that fits the
		// screen stays as it is. One larger than the screen (saved on a
		// bigger display) shrinks to the margins like the default.
		return
	}
	nw, nh := cw, ch
	if nw > maxW {
		nw = maxW
	}
	if nh > maxH {
		nh = maxH
	}
	if nw == cw && nh == ch {
		// The size stays: only a window fitted to a work area that does not
		// start at 0,0 (Windows, workArea) is moved onto it.
		if x == 0 && y == 0 {
			return
		}
		wruntime.WindowSetPosition(a.ctx, x+(w-nw)/2, y+(h-nh)/2)
		return
	}
	wruntime.WindowSetSize(a.ctx, nw, nh)
	wruntime.WindowSetPosition(a.ctx, x+(w-nw)/2, y+(h-nh)/2)
}

// show brings the window forward (a second launch asked for it).
func (a *App) show() {
	if a.ctx == nil {
		return
	}
	wruntime.WindowUnminimise(a.ctx)
	wruntime.WindowShow(a.ctx)
}

// shutdown runs after the window closed (Wails OnShutdown): the server and
// everything it started stop before the shell exits. The window leaves the
// screen first, and the page's WebKit processes end beside the server's
// stop (endWebKit); what the shell still waits for is in run/shell-closing
// for a launch made meanwhile (instance.go).
func (a *App) shutdown(ctx context.Context) {
	if a.test != nil {
		log.Printf("close: the window's loop ended; stopping")
	}
	a.markClosing()
	windowGone()
	start := time.Now()
	var mu sync.Mutex
	serverDone, pageDone := false, false
	stage := func() {
		switch {
		case !serverDone && !pageDone:
			a.inst.Stage("the server's stop and the page's WebKit processes")
		case !serverDone:
			a.inst.Stage("the server's stop")
		case !pageDone:
			a.inst.Stage("the page's WebKit processes")
		}
	}
	stage()
	page := make(chan struct{})
	var pageSays string
	go func() {
		defer close(page)
		says := endWebKit()
		mu.Lock()
		pageSays = says
		pageDone = true
		stage()
		mu.Unlock()
	}()
	a.sup.Stop()
	mu.Lock()
	serverDone = true
	stage()
	mu.Unlock()
	serverTook := time.Since(start)
	<-page
	if dir := a.cfg.DataDir; dir != "" {
		mu.Lock()
		says := pageSays
		mu.Unlock()
		if says != "" {
			says = "; " + says
		}
		shellLog(dir, fmt.Sprintf("the window closed; the server stopped after %.1f s%s; the shell ends after %.1f s", serverTook.Seconds(), says, time.Since(start).Seconds()))
	}
	if a.local != nil {
		_ = a.local.Close()
	}
	if a.test != nil {
		a.test.finish()
	}
}

func (a *App) State() ShellState {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.state
	s.StudioURL = a.studioURL()
	// The start page opens the Studio at StudioURL once it is ready: the
	// first time, where the window that reopened this one was.
	if s.Phase == "ready" && a.place.Place != "" {
		s.StudioURL += a.place.Hash()
		a.place = reopenplace.Place{}
	}
	return s
}

func (a *App) setState(s ShellState) {
	a.mu.Lock()
	a.state = s
	a.mu.Unlock()
}

func (a *App) onServerEvent(e ServerEvent) {
	if a.test != nil {
		a.test.serverEvent(e)
	}
	switch e.Kind {
	case "starting":
		a.proxy.SetServer(e.Port, false)
		a.mu.Lock()
		a.starts++
		a.mu.Unlock()
		a.setState(ShellState{Phase: "starting", Message: "Starting ACTIVATE Studio…"})
	case "ready":
		a.proxy.SetServer(e.Port, true)
		a.setState(ShellState{Phase: "ready"})
		a.mu.Lock()
		moved := a.moved
		if moved != nil && moved.port == e.Port {
			a.moved = nil
		}
		a.mu.Unlock()
		// A startup-retry keeps the page behavior of the reason it makes
		// good on: after an update or a relaunch the Studio page is showing
		// and must load again, while at launch the start page opens it.
		reason := e.Reason
		if reason == "startup-retry" && e.RetryOf != "" {
			reason = e.RetryOf
		}
		switch {
		case moved != nil && moved.port == e.Port:
			a.showStudio(moved.hash)
		case reason == "launch" || reason == "retry":
			// The start page is showing; it sees "ready" and opens the
			// Studio itself. Opening it from here too would load the page
			// twice.
		case reason == "exit-75":
			// A setting changed. The page that changed it waits for the
			// server and carries on, as it does in the macOS window; a
			// reload would send setup back to its first step.
		default:
			// After a restart (exit 76, or relaunch) the same page
			// loads again from the server now answering.
			a.reloadStudio()
		}
	case "closing":
		// Setup or the uninstaller stopped the background server to
		// replace or remove the app (--stop install, --stop uninstall):
		// quit, so its files are free.
		hostLog(a.cfg.DataDir, "the window closes: %s", e.Message)
		a.setState(ShellState{Phase: "starting", Message: e.Message})
		go func() {
			time.Sleep(300 * time.Millisecond)
			a.quit()
		}()
	case "relaunch":
		// The Windows updater put the new version beside the app and left a
		// helper waiting for this window to end; it swaps the folders and
		// opens the new copy. Quit so it can. The note tells it a window was
		// open, so it opens the window again rather than the background
		// server alone; it reads the note once every program of the app has
		// ended, so the window's quitting cannot race it.
		// The page's place goes first, for the window the helper opens.
		reopenplace.BeforeSwap(a.cfg.DataDir, a.pagePlace.Get())
		a.setState(ShellState{Phase: "starting", Message: "Installing the update…"})
		go func() {
			time.Sleep(300 * time.Millisecond)
			a.quit()
		}()
	case "failed":
		a.proxy.SetServer(e.Port, false)
		a.setState(ShellState{Phase: "failed", Message: e.Message})
		a.showStart()
	}
}

func (a *App) retry() {
	if a.offerInstall() {
		return
	}
	a.setState(ShellState{Phase: "starting", Message: "Starting ACTIVATE Studio…"})
	a.sup.Retry()
}

func (a *App) relaunch(place reopenplace.Place) {
	// After the reply has reached the page.
	go func() {
		time.Sleep(300 * time.Millisecond)
		if a.reopenAt(place) {
			a.quit()
			return
		}
		a.whileStopping(stopRestart, func() { a.sup.Restart("relaunch") })
	}()
}

// whileStopping runs stop, the server's stop for a Restart or Reopen asked
// for in this window. One that takes longer than noticeAfter shows the
// shell's start page with what it waits for, as the small window says it
// (stopnotice.go), so the window does not sit still for many seconds. The
// start page opens the Studio again once the next server answers.
func (a *App) whileStopping(kind string, stop func()) {
	done := make(chan struct{})
	a.mu.Lock()
	starts := a.starts
	a.mu.Unlock()
	var once sync.Once
	go func() {
		t := time.NewTimer(noticeAfter)
		defer t.Stop()
		select {
		case <-done:
			return
		case <-t.C:
		}
		tick := time.NewTicker(300 * time.Millisecond)
		defer tick.Stop()
		for {
			s, ok := readStage(stageFile(a.cfg.DataDir), time.Time{})
			if !a.setStopping(done, starts, stopWords(kind, s, ok)) {
				return
			}
			once.Do(a.showStartHere)
			select {
			case <-done:
				return
			case <-tick.C:
			}
		}
	}()
	stop()
	a.mu.Lock()
	close(done)
	a.mu.Unlock()
}

// setStopping sets the stopping words, unless the stop is over (done) or
// the next server has started since it began (starts), whose state stands.
func (a *App) setStopping(done <-chan struct{}, starts int, words string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	select {
	case <-done:
		return false
	default:
	}
	if a.starts != starts {
		return false
	}
	a.state = ShellState{Phase: "stopping", Message: words}
	return true
}

// showStartHere shows the start page, keeping the Studio page's place
// (its hash), which the page opened afterwards goes back to; a page with
// unsaved text stays (shell/starthere.js). During a move (followTo) the
// place is the one the move asked for: the start page opens the Studio by
// itself once the server is ready, as the shell does (onServerEvent), and
// whichever of the two goes last decides where the window is, so both
// open the same address.
func (a *App) showStartHere() {
	a.mu.Lock()
	hash := ""
	if a.moved != nil {
		hash = a.moved.hash
	}
	a.mu.Unlock()
	a.execJS(startHereScript(a.cfg.StartOrigin+"/__shell/", hash))
}

// startHereScript is shell/starthere.js for the start page at u, with the
// place to keep (hash), or "" for the page's own.
func startHereScript(u, hash string) string {
	return strings.NewReplacer("__STUDIO_START__", jsString(u), "__STUDIO_HASH__", jsString(hash)).Replace(startHereJS)
}

// reopenAt opens the window again as a new program where an update changed
// this window's own program, or replaces the whole app (relaunchAsked), and
// keeps place for it (package reopenplace); true when this one is to quit. Where
// only the server starts again, or the new program could not be started,
// nothing is kept: the page reloads with its place as it is.
func (a *App) reopenAt(place reopenplace.Place) bool {
	reopen := func() bool { return false }
	switch {
	case a.cfg.Bundle != "":
		// macOS: the bundle is opened again once this process has ended,
		// which starts the copy the update put in place.
		reopen = a.reopenBundle
	case a.shellChanged() || a.relaunchAsked():
		reopen = func() bool {
			reopened := false
			a.whileStopping(stopReopen, func() { reopened = a.reopen(a.inst) })
			if !reopened {
				return false
			}
			a.sup.Stop()
			return true
		}
	default:
		return false
	}
	kept := reopenplace.Keep(a.cfg.DataDir, place)
	if reopen() {
		return true
	}
	if kept {
		reopenplace.Drop(a.cfg.DataDir)
	}
	return false
}

// followTo: the server is restarting on port; open hash there once it
// answers (onServerEvent), or now if it already does.
func (a *App) followTo(port int, hash string) {
	a.mu.Lock()
	a.moved = &struct {
		port int
		hash string
	}{port, hash}
	ready := a.state.Phase == "ready" && a.sup.Port() == port
	if ready {
		a.moved = nil
	}
	starts := a.starts
	a.mu.Unlock()
	if ready {
		a.showStudio(hash)
		return
	}
	go a.whileMoving(port, starts)
}

// moveLimit is how long a move waits for the next server, as the page's
// own wait (ServerSection.tsx, waitForAddress).
var moveLimit = 90 * time.Second

// whileMoving shows the stop of a server moving to port as a Restart's
// stop is shown (whileStopping): Settings, General, Port saves the port and
// the server stops and exits to be started again on it, which can take
// many seconds while what it was saving is stored. The stop is over once
// the next server has started (starts went up) or the supervisor is at
// port already; one that has not after moveLimit is said to have failed.
func (a *App) whileMoving(port, starts int) {
	moved := func() bool {
		a.mu.Lock()
		n := a.starts
		a.mu.Unlock()
		return n != starts || a.sup.Port() == port
	}
	until := time.Now().Add(moveLimit)
	a.whileStopping(stopRestart, func() {
		for !moved() && time.Now().Before(until) {
			time.Sleep(100 * time.Millisecond)
		}
	})
	if moved() {
		return
	}
	a.mu.Lock()
	if a.starts == starts && a.state.Phase == "stopping" {
		a.state = ShellState{Phase: "failed", Message: fmt.Sprintf("ACTIVATE Studio did not restart on port %d.", port)}
	}
	a.mu.Unlock()
}

// studioOrigin is the origin the Studio's pages are shown from: the
// shell's own listener (proxy.go).
func (a *App) studioOrigin() string { return fmt.Sprintf("http://127.0.0.1:%d", a.localPort) }

func (a *App) studioURL() string { return a.studioOrigin() + "/" }

// showStudio opens the Studio at hash. When the window already shows that
// page (assetserver and localproxy: the origin does not change when the
// server moves) only the hash would change, so the page is reloaded.
func (a *App) showStudio(hash string) {
	a.execJS(fmt.Sprintf(`(function (u) {
  var t = new URL(u);
  var same = t.origin === location.origin && t.pathname === location.pathname && t.search === location.search;
  location.replace(u);
  if (same) location.reload();
})(%s)`, jsString(a.studioURL()+hash)))
}

// reloadStudio loads the Studio page again, keeping its place (the hash),
// from the server's current address.
func (a *App) reloadStudio() {
	a.execJS(fmt.Sprintf(`(function (u) {
  if (window.__studioShell && location.href.indexOf(u) === 0) location.reload();
  else location.replace(u + (window.__studioShell ? location.hash : ''));
})(%s)`, jsString(a.studioURL())))
}

func (a *App) showStart() {
	a.execJS(fmt.Sprintf("location.replace(%s)", jsString(a.cfg.StartOrigin+"/__shell/")))
}

func (a *App) execJS(js string) {
	if a.ranJS != nil {
		a.ranJS(js)
		return
	}
	if a.ctx != nil {
		wruntime.WindowExecJS(a.ctx, js)
	}
}

// shimScript is the shim, with the self test's page side appended when it
// runs.
func (a *App) shimScript() string {
	a.mu.Lock()
	compact := a.compactTitle
	a.mu.Unlock()
	inset, controls := titleMetrics(compact)
	// zoomKeys: the page takes Ctrl+=, Ctrl+- and Ctrl+0 for the window's
	// zoom, where no menu has them (Linux).
	cfg := map[string]any{"test": a.test != nil, "titleInset": inset, "titleControls": controls, "titleCompact": compact,
		"zoomKeys": zoomKeys}
	b, _ := json.Marshal(cfg)
	s := strings.Replace(shimJS, "__STUDIO_SHELL_CONFIG__", string(b), 1)
	if a.test != nil {
		s += "\n" + selftestJS
	}
	return s
}

// listenLocal starts the listener the window opens, on 127.0.0.1. It takes
// the port it used last (kept in the data folder) when that is free, so the
// page's origin, and with it what the page saved in the browser's storage,
// is the same from one launch to the next, and a free port otherwise.
func (a *App) listenLocal() error {
	file := filepath.Join(a.cfg.DataDir, "run", "window-port")
	var l net.Listener
	var err error
	if p := readPort(file); p != 0 {
		l, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
	}
	if l == nil {
		if l, err = net.Listen("tcp", "127.0.0.1:0"); err != nil {
			return err
		}
	}
	a.localPort = l.Addr().(*net.TCPAddr).Port
	writePort(file, a.localPort)
	a.proxy.mu.Lock()
	a.proxy.localHost = fmt.Sprintf("127.0.0.1:%d", a.localPort)
	a.proxy.mu.Unlock()
	a.local = &http.Server{Handler: a.proxy.LocalHandler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = a.local.Serve(l) }()
	return nil
}

func jsString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
