package main

// What the Mac's window does with its frame and its web view's permissions
// (macwindow_darwin.go), on the window Wails makes on Windows:
//   - the window opens where it was closed, at the size it had, maximized if
//     it was (run\window-place). Windows' own window placement is kept, the
//     normal position and whether it was maximized, so a maximized window
//     that is restored goes back to the size it had before. A place whose
//     title bar is on no monitor now (one unplugged, a laptop undocked) is
//     centred on the nearest monitor instead, and one partly off its monitor
//     is pulled onto it, shrunk if it is larger; fitWindow then leaves it;
//   - the microphone is the one device the page may use, for voice input, as
//     on the Mac: Wails allows every permission WebView2 asks about, and the
//     camera, the location, notifications and other sensors are refused here.
//
// Both reach the window and web view Wails made, as zoom_windows.go does.

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// user32 and procIsWindowVisible: focusguard_windows.go.
var (
	procGetWindowPlacement = user32.NewProc("GetWindowPlacement")
	procSetWindowPlacement = user32.NewProc("SetWindowPlacement")
	procGetDpiForWindow    = user32.NewProc("GetDpiForWindow")
	procMonitorFromRect    = user32.NewProc("MonitorFromRect")
	procGetMonitorInfoW    = user32.NewProc("GetMonitorInfoW")
)

// monitorInfo is Win32's MONITORINFO.
type monitorInfo struct {
	Size          uint32
	Monitor, Work winRect
	Flags         uint32
}

// windowPlacement is Win32's WINDOWPLACEMENT.
type windowPlacement struct {
	Length         uint32
	Flags          uint32
	ShowCmd        uint32
	MinPosition    struct{ X, Y int32 }
	MaxPosition    struct{ X, Y int32 }
	NormalPosition winRect
}

const (
	swHide            = 0
	swShowNormal      = 1
	swShowMinimized   = 2
	swShowMaximized   = 3
	wpfRestoreToMaxim = 0x2

	monitorDefaultToNull    = 0
	monitorDefaultToPrimary = 1
	monitorDefaultToNearest = 2

	// captionHeight is how much of the window's top must be on a monitor
	// for its saved place to be kept: enough of the title bar to drag.
	captionHeight = 32
)

// monitorWork is the work area (the screen less the taskbar) of the monitor
// that MonitorFromRect gives for r and flag, in screen coordinates; false
// when there is none.
func monitorWork(r winRect, flag uintptr) (monitorInfo, bool) {
	m, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&r)), flag)
	if m == 0 {
		return monitorInfo{}, false
	}
	mi := monitorInfo{Size: uint32(unsafe.Sizeof(monitorInfo{}))}
	if ok, _, _ := procGetMonitorInfoW.Call(m, uintptr(unsafe.Pointer(&mi))); ok == 0 {
		return monitorInfo{}, false
	}
	return mi, true
}

// onScreen is the saved normal position, pulled wholly onto the monitor its
// title bar is on, or centred on the nearest monitor when the title bar is on
// none. It stays on that monitor: fitWindow, which fits a new window to the
// primary one, leaves a restored window alone (placeRestored). The position
// is in workspace coordinates (relative to the primary monitor's work area,
// as GetWindowPlacement gives it); monitors are found in screen
// coordinates, which differ by that work area's offset when the taskbar is
// at the top or the left.
func onScreen(normal winRect) winRect {
	primary, ok := monitorWork(winRect{0, 0, 1, 1}, monitorDefaultToPrimary)
	if !ok {
		return normal
	}
	dx, dy := primary.Work.Left-primary.Monitor.Left, primary.Work.Top-primary.Monitor.Top
	screen := normal.shift(dx, dy)
	caption := winRect{screen.Left, screen.Top, screen.Right, screen.Top + captionHeight}
	if on, ok := monitorWork(caption, monitorDefaultToNull); ok {
		return pulledInto(screen, on.Work).shift(-dx, -dy)
	}
	near, ok := monitorWork(screen, monitorDefaultToNearest)
	if !ok {
		return normal
	}
	return pulledInto(centredIn(screen, near.Work), near.Work).shift(-dx, -dy)
}

// startWindows sets the options the window is made with: the caption's
// colors (titlebar_windows.go) and, when the last launch closed it
// maximized, a maximized start, whose restored size restorePlace sets.
func (a *App) startWindows(o *windows.Options) options.WindowStartState {
	o.Theme, o.CustomTheme = barOptions()
	if p, ok := readPlace(a.cfg.DataDir); ok && p.Maximized {
		return options.Maximised
	}
	return options.Normal
}

// nativeWindow runs first once the window exists (startup): later caption
// colors go to it, the web view gets the Mac's permissions, and the window
// takes the place it was closed in, before fitWindow looks at its size.
func (a *App) nativeWindow() {
	barAttach(a.ctx)
	a.limitPermissions()
	a.allowPopups()
	// The zoom the last launch ended with, before the window shows.
	webviewZoom(a.ctx, a.launchZoom())
	a.restorePlace()
}

func getPlacement(hwnd uintptr) (windowPlacement, bool) {
	wp := windowPlacement{Length: uint32(unsafe.Sizeof(windowPlacement{}))}
	r, _, _ := procGetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&wp)))
	return wp, r != 0
}

func windowDPI(hwnd uintptr) uintptr {
	if procGetDpiForWindow.Find() != nil {
		return 0
	}
	d, _, _ := procGetDpiForWindow.Call(hwnd)
	return d
}

// restorePlace puts the window where the last launch closed it. The window is
// not shown yet, and stays hidden: Wails shows it once the page has loaded,
// maximized if startWindows asked for that.
func (a *App) restorePlace() {
	p, ok := readPlace(a.cfg.DataDir)
	if !ok {
		return
	}
	hwnd, _, ok := wailsWindow(a.ctx)
	if !ok {
		return
	}
	var restored atomic.Bool
	defer func() { a.placeRestored = restored.Load() }()
	onWindowThreadWait(a.ctx, func() {
		wp, ok := getPlacement(hwnd)
		if !ok {
			return
		}
		wp.Flags = 0
		wp.NormalPosition = onScreen(p.Normal)
		visible, _, _ := procIsWindowVisible.Call(hwnd)
		switch {
		case visible == 0:
			wp.ShowCmd = swHide
		case p.Maximized:
			wp.ShowCmd = swShowMaximized
		default:
			wp.ShowCmd = swShowNormal
		}
		dpi := windowDPI(hwnd)
		if r, _, _ := procSetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&wp))); r != 0 {
			restored.Store(true)
		}
		// Onto a monitor of another scale: Windows resized the window for
		// that scale on the way, so the place is set once more, now that it
		// is there.
		if dpi != 0 && windowDPI(hwnd) != dpi {
			procSetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&wp)))
		}
	})
}

func (a *App) closeHook() func(context.Context) bool { return a.beforeClose }

// beforeClose keeps the window's place for the next launch (Wails'
// OnBeforeClose, which every way of closing it passes through). A window in
// full screen keeps the place saved before.
func (a *App) beforeClose(ctx context.Context) bool {
	if a.test != nil {
		// In the install test, a close that has not ended the program in
		// 15 s logs every goroutine's stack: where it is stuck.
		log.Printf("close: begins, %d pop-ups open", len(popups.open))
		go func() {
			time.Sleep(15 * time.Second)
			buf := make([]byte, 1<<20)
			log.Printf("close: still running after 15 s; goroutines:\n%s", buf[:runtime.Stack(buf, true)])
		}()
	}
	// The pop-ups close with it (popup_windows.go), on the window's thread:
	// a quit from the menu or an update reaches here on another goroutine.
	if a.ctx != nil {
		onWindowThreadWait(a.ctx, closePopups)
		if a.test != nil {
			log.Printf("close: pop-ups closed")
		}
	}
	if a.ctx == nil || wruntime.WindowIsFullscreen(a.ctx) {
		return false
	}
	hwnd, _, ok := wailsWindow(a.ctx)
	if !ok {
		return false
	}
	wp, ok := getPlacement(hwnd)
	if !ok {
		return false
	}
	p := place{Normal: wp.NormalPosition}
	p.Maximized = wp.ShowCmd == swShowMaximized || (wp.ShowCmd == swShowMinimized && wp.Flags&wpfRestoreToMaxim != 0)
	file := placeFile(a.cfg.DataDir)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err == nil {
		_ = os.WriteFile(file, []byte(p.String()), 0o644)
	}
	return false
}

// limitPermissions answers WebView2's permission requests as the Mac's
// window does (limitChromium): what the Studio uses yes, the rest no. Wails
// sets one answer for every kind (go-webview2's globalPermission, yes), which
// is cleared for the per-kind answers to apply.
func (a *App) limitPermissions() {
	c, _ := fieldOf(a.ctx.Value("frontend"), "chromium")
	chromium, ok := c.(*edge.Chromium)
	if !ok || chromium == nil {
		return
	}
	onWindowThreadWait(a.ctx, func() { limitChromium(chromium) })
}
