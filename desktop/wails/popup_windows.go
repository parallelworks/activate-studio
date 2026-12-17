package main

// Pop-up windows for the Studio's own pages, as the Mac app makes them
// (macwindow_darwin.go): window.open and target=_blank from a Studio page (a
// session popped out beside the Studio) get a window of 1100 by 760 cascaded
// from the main one, in the app, rather than WebView2's own bare pop-up; a
// page outside the Studio opens in the browser. WebView2 raises
// NewWindowRequested on the opener's web view; the handler takes a deferral,
// makes the window and a web view of its own on the opener's environment (it
// must share it), and hands that web view back as the request's NewWindow, so
// window.open returns the new window to its opener as in a browser.
//
// Each pop-up's web view is set up as the main window's is: the same page
// zoom (and every later change, zoom.go), the title bar in the page's color
// (titlebar_windows.go), the same browser permissions (window_windows.go),
// no zoom of its own from Ctrl and the wheel, Ctrl+R and F5 reloading it and
// Ctrl+W closing it, and the shell's bridge for the Studio's own pages
// (bridgeCall), whose links out, downloads and folder chooser then work there
// too; a session's page in a pop-up gets no bridge (onStudioOrigin). Its own
// pop-ups are handled the same way, and window.close() from its page closes
// it. The pop-ups close with the main window.
//
// go-webview2 (a public package) has no NewWindowRequested of its own; its
// web view's method table names AddNewWindowRequested and
// AddWindowCloseRequested, read by name as zoom_windows.go reads Wails'
// fields (wailsfields_test.go checks they are there). The event's arguments
// and the deferral are called by their place in WebView2's interfaces
// (WebView2.h, ICoreWebView2NewWindowRequestedEventArgs and
// ICoreWebView2Deferral), which Microsoft does not change.

import (
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

var (
	procRegisterClassExW      = user32.NewProc("RegisterClassExW")
	procCreateWindowExW       = user32.NewProc("CreateWindowExW")
	procDefWindowProcW        = user32.NewProc("DefWindowProcW")
	procDestroyWindow         = user32.NewProc("DestroyWindow")
	procPostMessageW          = user32.NewProc("PostMessageW")
	procShowWindow            = user32.NewProc("ShowWindow")
	procSetTimer              = user32.NewProc("SetTimer")
	procKillTimer             = user32.NewProc("KillTimer")
	procGetWindowRect         = user32.NewProc("GetWindowRect")
	procSetWindowPos          = user32.NewProc("SetWindowPos")
	procLoadCursorW           = user32.NewProc("LoadCursorW")
	procSetForegroundWindow   = user32.NewProc("SetForegroundWindow")
	procGetKeyState           = user32.NewProc("GetKeyState")
	dwmapi                    = windows.NewLazySystemDLL("dwmapi.dll")
	procDwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")
)

const (
	popupClass  = "ACTIVATEStudioPopup"
	popupWidth  = 1100
	popupHeight = 760

	wsOverlappedWindow = 0x00CF0000
	cwUseDefault       = 0x80000000
	wmDestroy          = 0x0002
	wmClose            = 0x0010
	wmSize             = 0x0005
	wmMove             = 0x0003
	wmTimer            = 0x0113
	wmDpiChanged       = 0x02E0
	swpNoZOrder        = 0x0004
	swpNoActivate      = 0x0010
	vkControl          = 0x11
	vkF5               = 0x74
	popupTimer         = 1
	sOK                = 0
	eNoInterface       = 0x80004002

	// DWMWA_USE_IMMERSIVE_DARK_MODE, DWMWA_CAPTION_COLOR, DWMWA_TEXT_COLOR.
	dwmaDarkMode     = 20
	dwmaCaptionColor = 35
	dwmaTextColor    = 36
)

// comObj is any COM interface, its methods by their place in its table.
type comObj struct{ vtbl *[16]uintptr }

func (o *comObj) call(i int, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(o.vtbl[i], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return r
}

func (o *comObj) release() { o.call(2) }

// The places in ICoreWebView2NewWindowRequestedEventArgs and
// ICoreWebView2Deferral.
const (
	argsGetURI       = 3
	argsPutNewWindow = 4
	argsPutHandled   = 6
	argsGetDeferral  = 9
	deferralComplete = 3
)

// comHandler is an event handler WebView2 calls: IUnknown, then Invoke.
type comHandler struct {
	vtbl *[4]uintptr
}

func newComHandler(invoke func(this *comHandler, sender *edge.ICoreWebView2, args *comObj) uintptr) *comHandler {
	return &comHandler{vtbl: &[4]uintptr{
		windows.NewCallback(func(this *comHandler, iid uintptr, out *uintptr) uintptr {
			if out == nil {
				return eNoInterface
			}
			*out = uintptr(unsafe.Pointer(this))
			return sOK
		}),
		windows.NewCallback(func(this *comHandler) uintptr { return 1 }),
		windows.NewCallback(func(this *comHandler) uintptr { return 1 }),
		windows.NewCallback(invoke),
	}}
}

type popup struct {
	hwnd     uintptr
	chrome   *edge.Chromium
	args     *comObj // the request, until the web view is handed to it
	deferral *comObj
	started  time.Time
	ready    bool
	shown    bool // its web view made visible after its first page
	// given up: its request was handed back to WebView2 after half a minute,
	// and the window waits, hidden, for its web view to end it. Destroying
	// the window under a web view still being made would fail the controller,
	// and go-webview2 ends the program on that.
	givenUp bool
}

// popups is touched on the window's thread only (WebView2's events, the
// window procedure, and what onWindowThread runs); the lock is for the
// handlers' one-time setup.
var popups = struct {
	once     sync.Once
	app      *App
	open     map[uintptr]*popup // by window
	newWin   *comHandler
	closeReq *comHandler
	proc     uintptr
	instance uintptr
	class    bool
}{open: map[uintptr]*popup{}}

// allowPopups hands the main web view's new-window requests to openPopup.
// Older WebView2 runtimes without the event keep WebView2's own pop-up.
func (a *App) allowPopups() {
	c, _ := fieldOf(a.ctx.Value("frontend"), "chromium")
	chromium, ok := c.(*edge.Chromium)
	if !ok || chromium == nil || !chromium.HasCapability(edge.NewWindowRequested) {
		return
	}
	popups.once.Do(func() {
		popups.app = a
		popups.newWin = newComHandler(onNewWindow)
		popups.closeReq = newComHandler(onWindowCloseRequested)
		popups.proc = windows.NewCallback(popupProc)
	})
	onWindowThreadWait(a.ctx, func() {
		w, _ := fieldOf(chromium, "webview")
		if wv, ok := w.(*edge.ICoreWebView2); ok && wv != nil {
			addHandler(wv, "AddNewWindowRequested", popups.newWin)
		}
	})
}

// addHandler adds h to the web view's event named by its method in
// go-webview2's table.
func addHandler(wv *edge.ICoreWebView2, method string, h *comHandler) bool {
	vt, _ := fieldOf(wv, "vtbl")
	add, ok := func() (edge.ComProc, bool) { f, _ := fieldOf(vt, method); p, ok := f.(edge.ComProc); return p, ok }()
	if !ok || add == 0 {
		return false
	}
	var token int64
	hr, _, _ := add.Call(uintptr(unsafe.Pointer(wv)), uintptr(unsafe.Pointer(h)), uintptr(unsafe.Pointer(&token)))
	return hr == sOK
}

// onNewWindow is NewWindowRequested, for the main web view and each pop-up's.
func onNewWindow(_ *comHandler, _ *edge.ICoreWebView2, args *comObj) uintptr {
	a := popups.app
	var p *uint16
	args.call(argsGetURI, uintptr(unsafe.Pointer(&p)))
	uri := ""
	if p != nil {
		uri = windows.UTF16PtrToString(p)
		windows.CoTaskMemFree(unsafe.Pointer(p))
	}
	if !studioPage(uri, a.studioOrigin()) {
		_ = a.bridge.OpenExternal(uri)
		args.call(argsPutHandled, 1)
		return sOK
	}
	var deferral *comObj
	if args.call(argsGetDeferral, uintptr(unsafe.Pointer(&deferral))) != sOK || deferral == nil {
		// No deferral, no window of ours: WebView2's own opens.
		return sOK
	}
	args.call(1) // AddRef: kept until the web view is handed over
	// After this event returns: the window and its web view are made on the
	// window's thread, from its message loop.
	go onWindowThread(a.ctx, func() { a.openPopup(args, deferral) })
	return sOK
}

// openPopup makes the pop-up's window and starts its web view on the main
// one's environment; finishPopup hands it to the request once it is ready.
func (a *App) openPopup(args, deferral *comObj) {
	fail := func(why string) {
		log.Printf("pop-up window: %s; WebView2's own opens", why)
		deferral.call(deferralComplete)
		deferral.release()
		args.release()
	}
	c, _ := fieldOf(a.ctx.Value("frontend"), "chromium")
	main, ok := c.(*edge.Chromium)
	if !ok || main == nil || main.Environment() == nil {
		fail("no web view environment")
		return
	}
	if !registerPopupClass() {
		fail("the window class could not be registered")
		return
	}
	r := a.popupRect()
	title, _ := windows.UTF16PtrFromString(windowTitle)
	class, _ := windows.UTF16PtrFromString(popupClass)
	hwnd, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)),
		wsOverlappedWindow, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top),
		0, 0, popups.instance, 0)
	if hwnd == 0 {
		fail(fmt.Sprint("CreateWindowEx: ", err))
		return
	}
	// The main window's icon, in the title bar and the taskbar.
	if mainHwnd, _, ok := wailsWindow(a.ctx); ok {
		for _, size := range []uintptr{0, 1} { // ICON_SMALL, ICON_BIG
			if icon, _, _ := procSendMessageW.Call(mainHwnd, 0x007F /* WM_GETICON */, size, 0); icon != 0 {
				procSendMessageW.Call(hwnd, 0x0080 /* WM_SETICON */, size, icon)
			}
		}
	}
	a.mu.Lock()
	color := a.barColor
	a.mu.Unlock()
	if color != "" {
		caption, text, _, dark := barColors(color)
		paintPopupBar(hwnd, caption, text, dark)
	}
	p := &popup{hwnd: hwnd, args: args, deferral: deferral, started: time.Now()}
	p.chrome = edge.NewChromium()
	// go-webview2 ends the program after any error of a web view's
	// (Chromium.errorCallback), as it does for the main window's: this only
	// puts the cause in the log first.
	p.chrome.SetErrorCallback(func(err error) { log.Printf("pop-up window's web view: %v", err) })
	setFieldUintptr(p.chrome, "hwnd", hwnd)
	popups.open[hwnd] = p
	// The controller on the main web view's environment, as WebView2 asks
	// of a NewWindow; it is made asynchronously, and the timer sees it done.
	p.chrome.EnvironmentCompleted(0, main.Environment())
	procSetTimer.Call(hwnd, popupTimer, 30, 0)
}

// popupRect is a pop-up's place: 1100 by 760 in the main window's scale,
// cascaded down and right from the main window by a title bar's height, and
// kept on the monitor it is on.
func (a *App) popupRect() winRect {
	hwnd, _, ok := wailsWindow(a.ctx)
	dpi := uintptr(96)
	var main winRect
	if ok {
		if d := windowDPI(hwnd); d != 0 {
			dpi = d
		}
		procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&main)))
	}
	scale := func(v int32) int32 { return int32(int64(v) * int64(dpi) / 96) }
	step := scale(captionHeight)
	r := winRect{main.Left + step, main.Top + step, main.Left + step + scale(popupWidth), main.Top + step + scale(popupHeight)}
	if mon, ok := monitorWork(r, monitorDefaultToNearest); ok {
		r = pulledInto(r, mon.Work)
	}
	return r
}

func registerPopupClass() bool {
	if popups.class {
		return true
	}
	var inst windows.Handle
	_ = windows.GetModuleHandleEx(0, nil, &inst)
	popups.instance = uintptr(inst)
	class, _ := windows.UTF16PtrFromString(popupClass)
	cursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW
	wc := struct {
		size, style                uint32
		proc                       uintptr
		clsExtra, wndExtra         int32
		instance, icon, cursor, bg uintptr
		menu, class                *uint16
		iconSm                     uintptr
	}{style: 0x0003 /* CS_HREDRAW|CS_VREDRAW */, proc: popups.proc, instance: popups.instance,
		cursor: cursor, bg: 6 /* COLOR_WINDOW+1 */, class: class}
	wc.size = uint32(unsafe.Sizeof(wc))
	if r, _, _ := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return false
	}
	popups.class = true
	return true
}

// popupProc is the pop-up window's procedure.
func popupProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	p := popups.open[hwnd]
	switch msg {
	case wmTimer:
		if p != nil && wparam == popupTimer {
			popups.app.popupTick(p)
		}
		return 0
	case wmSize:
		if p != nil && p.ready {
			p.chrome.Resize()
		}
	case wmMove:
		if p != nil && p.ready {
			_ = p.chrome.NotifyParentWindowPositionChanged()
		}
	case wmSetFocus:
		if p != nil && p.ready {
			_ = p.chrome.GetController().MoveFocus(edge.COREWEBVIEW2_MOVE_FOCUS_REASON_PROGRAMMATIC)
		}
	case wmDpiChanged:
		// The size Windows suggests for the new monitor's scale.
		r := *(**winRect)(unsafe.Pointer(&lparam)) // lparam is a RECT*
		procSetWindowPos.Call(hwnd, 0, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top),
			swpNoZOrder|swpNoActivate)
		return 0
	case wmDestroy:
		if p != nil {
			delete(popups.open, hwnd)
			procKillTimer.Call(hwnd, popupTimer)
			if !p.ready && p.deferral != nil {
				p.deferral.call(deferralComplete)
				p.deferral.release()
				p.args.release()
			} else if ctl := p.chrome.GetController(); ctl != nil {
				if popups.app != nil && popups.app.test != nil {
					log.Printf("pop-up window: closing its web view")
				}
				closeController(ctl)
				if popups.app != nil && popups.app.test != nil {
					log.Printf("pop-up window: its web view closed")
				}
			}
		}
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}

// popupTick waits for the pop-up's web view, then finishes it; one that
// takes more than half a minute is given up: WebView2's own pop-up opens, and
// the hidden window is closed once its web view is made.
func (a *App) popupTick(p *popup) {
	if p.ready {
		return
	}
	inited, _ := fieldOf(p.chrome, "inited")
	if n, _ := inited.(uintptr); n == 0 {
		if !p.givenUp && time.Since(p.started) > 30*time.Second {
			log.Printf("pop-up window: its web view did not start; WebView2's own opens")
			p.givenUp = true
			p.deferral.call(deferralComplete)
			p.deferral.release()
			p.args.release()
			p.args, p.deferral = nil, nil
		}
		return
	}
	procKillTimer.Call(p.hwnd, popupTimer)
	p.ready = true
	if p.givenUp {
		procDestroyWindow.Call(p.hwnd) // WM_DESTROY closes its web view
		return
	}
	a.finishPopup(p)
}

// finishPopup sets the pop-up's web view up as the main one's and hands it to
// the request, which then loads the page into it.
func (a *App) finishPopup(p *popup) {
	w, _ := fieldOf(p.chrome, "webview")
	wv, _ := w.(*edge.ICoreWebView2)
	if wv == nil {
		// No web view to hand over: WebView2's own pop-up opens instead.
		log.Printf("pop-up window: its web view is missing; WebView2's own opens")
		p.ready = false // WM_DESTROY completes the request
		procDestroyWindow.Call(p.hwnd)
		return
	}
	if settings, err := p.chrome.GetSettings(); err == nil {
		_ = settings.PutIsZoomControlEnabled(false)
		_ = settings.PutAreBrowserAcceleratorKeysEnabled(false)
		_ = settings.PutIsStatusBarEnabled(false)
		_ = settings.PutAreDevToolsEnabled(false)
		_ = settings.PutAreDefaultContextMenusEnabled(true)
	}
	a.mu.Lock()
	z := a.zoom
	a.mu.Unlock()
	if z > 0 {
		_ = p.chrome.GetController().PutZoomFactor(z)
	}
	limitChromium(p.chrome)
	// The page knows it is a pop-up: the self test runs in the main window
	// only (shell/selftest.js).
	_ = wv.AddScriptToExecuteOnDocumentCreated("window.__studioPopup = true;", nil)
	// Only text reaches the app: go-webview2 ends the program when a page
	// posts anything else (Chromium.MessageReceived), and a pop-up may show
	// any page.
	_ = wv.AddScriptToExecuteOnDocumentCreated(postTextOnly, nil)
	p.chrome.MessageCallback = func(msg string, _ *edge.ICoreWebView2, args *edge.ICoreWebView2WebMessageReceivedEventArgs) {
		if args == nil {
			return
		}
		if src, err := args.GetSource(); err != nil || !onStudioOrigin(src, a.studioOrigin()) {
			return
		}
		a.popupMessage(p, msg)
	}
	p.chrome.AcceleratorKeyCallback = func(vkey uint) bool { return popupKey(p, vkey) }
	// A web view made while its window was hidden draws nothing until it is
	// hidden and shown again (WebView2Feedback#1077), the same toggle Wails
	// gives the main window after its first page.
	p.chrome.NavigationCompletedCallback = func(*edge.ICoreWebView2, *edge.ICoreWebView2NavigationCompletedEventArgs) {
		if p.shown {
			return
		}
		p.shown = true
		_ = p.chrome.Hide()
		_ = p.chrome.Show()
	}
	addHandler(wv, "AddNewWindowRequested", popups.newWin)
	addHandler(wv, "AddWindowCloseRequested", popups.closeReq)
	p.args.call(argsPutNewWindow, uintptr(unsafe.Pointer(wv)))
	p.args.call(argsPutHandled, 1)
	p.deferral.call(deferralComplete)
	p.deferral.release()
	p.args.release()
	p.args, p.deferral = nil, nil
	procShowWindow.Call(p.hwnd, swShowNormal)
	p.chrome.Resize()
	procSetForegroundWindow.Call(p.hwnd)
	if a.test != nil {
		a.test.note("popup", map[string]any{"zoom": z})
	}
}

// postTextOnly makes the page's chrome.webview.postMessage send text only,
// before any of the page's own scripts run, so that it cannot take the
// original back.
const postTextOnly = `(function () {
  var w = window.chrome && window.chrome.webview;
  if (!w || typeof w.postMessage !== 'function') return;
  var post = w.postMessage;
  var text = function (m) {
    if (typeof m !== 'string') { try { m = JSON.stringify(m); } catch (e) { m = ''; } }
    return post.call(w, String(m));
  };
  [w, Object.getPrototypeOf(w)].forEach(function (o) {
    try { Object.defineProperty(o, 'postMessage', { value: text, writable: false, configurable: false }); } catch (e) {}
  });
})();`

// popupMessage answers a pop-up page's call to the shell, from the Studio's
// own pages only (onStudioOrigin). The self test's calls are the main
// window's.
func (a *App) popupMessage(p *popup, msg string) {
	go func() {
		answer, ok := bridgeCall(a.bridge, msg, func(m string) bool { return len(m) < 4 || m[:4] != "Test" })
		if !ok {
			return
		}
		js, _ := json.Marshal(answer)
		onWindowThread(a.ctx, func() {
			if popups.open[p.hwnd] == p {
				p.chrome.Eval("window.wails && window.wails.Callback(" + string(js) + ")")
			}
		})
	}()
}

// popupKey: Ctrl+R and F5 reload the pop-up's page, Ctrl+W closes it. The
// zoom keys are the page's (shell/shim.js), which zoom every window.
func popupKey(p *popup, vkey uint) bool {
	st, _, _ := procGetKeyState.Call(vkControl)
	ctrl := int16(st) < 0
	switch {
	case vkey == vkF5 || (ctrl && vkey == 'R'):
		p.chrome.Eval("location.reload()")
		return true
	case ctrl && vkey == 'W':
		// Closed from the message loop, not inside the web view's own event.
		procPostMessageW.Call(p.hwnd, wmClose, 0, 0)
		return true
	}
	return false
}

// onWindowCloseRequested is window.close() from a pop-up's page.
func onWindowCloseRequested(_ *comHandler, sender *edge.ICoreWebView2, _ *comObj) uintptr {
	for hwnd, p := range popups.open {
		if w, _ := fieldOf(p.chrome, "webview"); w == sender {
			procPostMessageW.Call(hwnd, wmClose, 0, 0)
		}
	}
	return sOK
}

// closeController ends a web view (ICoreWebView2Controller::Close).
func closeController(ctl *edge.ICoreWebView2Controller) {
	vt, _ := fieldOf(ctl, "vtbl")
	if f, _ := fieldOf(vt, "Close"); f != nil {
		if c, ok := f.(edge.ComProc); ok && c != 0 {
			c.Call(uintptr(unsafe.Pointer(ctl)))
		}
	}
}

// closePopups closes every pop-up, with the main window (window thread).
func closePopups() {
	for hwnd := range popups.open {
		procDestroyWindow.Call(hwnd)
	}
}

// popupsZoom gives every pop-up the page zoom z (setPageZoom).
func (a *App) popupsZoom(z float64) {
	onWindowThread(a.ctx, func() {
		for _, p := range popups.open {
			if p.ready {
				_ = p.chrome.GetController().PutZoomFactor(z)
				p.chrome.Eval(fmt.Sprintf("window.__studioShell && window.__studioShell.setZoom && window.__studioShell.setZoom(%g)", z))
			}
		}
	})
}

// paintPopupBars gives every pop-up's caption the page's colors (paintBar).
func paintPopupBars(caption, text int32, dark bool) {
	if popups.app == nil || popups.app.ctx == nil {
		return
	}
	onWindowThread(popups.app.ctx, func() {
		for hwnd := range popups.open {
			paintPopupBar(hwnd, caption, text, dark)
		}
	})
}

// paintPopupBar sets a pop-up's caption and caption text colors (Windows 11)
// and its light or dark frame (Windows 10 too); in a high contrast theme
// they stay Windows'.
func paintPopupBar(hwnd uintptr, caption, text int32, dark bool) {
	if highContrast() {
		return
	}
	d := int32(0)
	if dark {
		d = 1
	}
	for _, attr := range []struct {
		id uintptr
		v  int32
	}{{dwmaDarkMode, d}, {dwmaCaptionColor, caption}, {dwmaTextColor, text}} {
		v := attr.v
		procDwmSetWindowAttribute.Call(hwnd, attr.id, uintptr(unsafe.Pointer(&v)), 4)
	}
}

// limitChromium gives a web view the main window's permissions
// (limitPermissions): what the Studio uses is allowed, the microphone
// (dictation), reading the clipboard, several downloads at once and media
// that plays by itself (a voice's answer); everything else a site may ask
// for is refused, as the Mac's window refuses it: the camera, location,
// notifications, sensors, files and folders on disk, the computer's fonts,
// MIDI devices, the screens' layout, and requests of no known kind. A kind
// WebView2 adds later gets WebView2's own prompt. The kinds by number
// (ICoreWebView2PermissionKind), as Microsoft numbers them; go-webview2
// names the first seven.
func limitChromium(c *edge.Chromium) {
	const (
		multipleDownloads = 7
		autoplay          = 9
		lastKind          = 12 // window management
	)
	allowed := map[edge.CoreWebView2PermissionKind]bool{
		edge.CoreWebView2PermissionKindMicrophone: true, edge.CoreWebView2PermissionKindClipboardRead: true,
		multipleDownloads: true, autoplay: true,
	}
	for k := edge.CoreWebView2PermissionKind(0); k <= lastKind; k++ {
		if allowed[k] {
			c.SetPermission(k, edge.CoreWebView2PermissionStateAllow)
		} else {
			c.SetPermission(k, edge.CoreWebView2PermissionStateDeny)
		}
	}
	setFieldNil(c, "globalPermission")
}
