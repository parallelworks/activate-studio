package main

// The window's zoom on Windows (zoom.go): the WebView2 controller's zoom
// factor, which lays the page out at the new size as Edge's zoom does. A
// level the host sets applies across navigations.
//
// The window opens at the saved level through Wails' own option
// (windows.Options.ZoomFactor, main.go). Wails v2 has no call to change it
// afterwards, so setPageZoom reaches the web view Wails made: its Windows
// frontend, which the runtime keeps in the context as "frontend", holds the
// *edge.Chromium (go-webview2, a public package) in its chromium field and
// the window in mainWindow, whose Invoke runs a function on the window's
// thread, where WebView2 must be called. Those are fields of Wails v2.17.1
// (go.mod); if a later Wails names them otherwise, the level is still saved
// and the window opens at it next time.
//
// The keys are the page's (shell/shim.js): Wails' Windows menus can hold
// neither = nor - as a shortcut, and a Ctrl+0 shortcut in the menu would act
// a second time on the key the page already took.

import (
	"context"
	"fmt"

	"github.com/wailsapp/go-webview2/pkg/edge"
)

const pageZoomWorks = true
const zoomKeys = true

func initPageZoom(float64) {}

// setPageZoom applies the level on the window's thread, with the level as
// it is when that runs (launchZoom), not z: a menu item runs on that thread
// at once, while a change from the page's keys waits in its queue, so an
// older change can be applied after a newer one (setZoom), and each apply
// that runs takes the newest level.
func (a *App) setPageZoom(z float64) {
	if onWindowThread(a.ctx, func() { a.applyZoom(a.launchZoom()) }) {
		return
	}
	a.applyZoom(z)
}

// applyZoom gives the web view, the pop-ups' web views (as on the Mac,
// popup_windows.go) and their pages' shims the level z. On the window's
// thread each part runs at once.
func (a *App) applyZoom(z float64) {
	webviewZoom(a.ctx, z)
	a.popupsZoom(z)
	a.execJS(fmt.Sprintf("window.__studioShell && window.__studioShell.setZoom && window.__studioShell.setZoom(%g)", z))
}

// webviewZoom sets the web view's zoom factor, on the window's thread. It
// reports whether it reached the web view.
func webviewZoom(ctx context.Context, z float64) bool {
	if ctx == nil {
		return false
	}
	fe := ctx.Value("frontend")
	c, _ := fieldOf(fe, "chromium")
	chromium, ok := c.(*edge.Chromium)
	if !ok || chromium == nil {
		return false
	}
	w, _ := fieldOf(fe, "mainWindow")
	win, ok := w.(interface{ Invoke(func()) bool })
	if !ok {
		return false
	}
	return win.Invoke(func() {
		// The controller's own call returns its error; Chromium.PutZoomFactor
		// would hand it to go-webview2's error callback, which can end the
		// process.
		if ctl := chromium.GetController(); ctl != nil {
			_ = ctl.PutZoomFactor(z)
		}
	})
}
