package main

// The window's menu items, and the Windows menu bar: the macOS app menu's
// items that mean something on Windows (launcher_darwin.go), where Windows
// puts them. File: Run Setup…, Stop Background Server (with the background
// server, bghost.go), Exit. View: Reload, Actual Size, Zoom In, Zoom Out,
// Full Screen. Help: Check for Updates…, About. Not on Windows: Uninstall,
// which the installer's own entry in Settings, Apps does; Hide,
// Hide Others and Show All, which Windows does not have; and the Edit menu,
// whose keys the web view takes itself.
//
// The zoom items show their keys after a tab, as a Windows menu shows a
// shortcut, and register none: the page takes them (zoom_windows.go).

import (
	"os"
	"path/filepath"
	"regexp"

	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/menu/keys"
	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

func menuBar(a *App) *menu.Menu {
	m := menu.NewMenu()
	file := m.AddSubmenu("File")
	file.AddText("Run Setup…", nil, func(*menu.CallbackData) { a.runSetup() })
	if hasBackground(a) {
		file.AddText("Stop Background Server", nil, func(*menu.CallbackData) { go a.stopBackgroundServer() })
	}
	file.AddSeparator()
	file.AddText("Exit", keys.OptionOrAlt("f4"), func(*menu.CallbackData) { wruntime.Quit(a.ctx) })
	view := m.AddSubmenu("View")
	view.AddText("Reload", keys.CmdOrCtrl("r"), func(*menu.CallbackData) { a.reloadStudio() })
	view.AddSeparator()
	view.AddText("Actual Size\tCtrl+0", nil, func(*menu.CallbackData) { a.setZoom("reset") })
	view.AddText("Zoom In\tCtrl+=", nil, func(*menu.CallbackData) { a.setZoom("in") })
	view.AddText("Zoom Out\tCtrl+-", nil, func(*menu.CallbackData) { a.setZoom("out") })
	view.AddSeparator()
	view.AddText("Full Screen", keys.Key("f11"), func(*menu.CallbackData) { a.toggleFullscreen() })
	help := m.AddSubmenu("Help")
	help.AddText("Check for Updates…", nil, func(*menu.CallbackData) { a.checkForUpdates() })
	help.AddSeparator()
	help.AddText("About "+windowTitle, nil, func(*menu.CallbackData) { a.about() })
	return m
}

// checkForUpdates is the page's own Check for Updates (web/src: the
// ade:check-updates event).
func (a *App) checkForUpdates() {
	a.execJS(`window.dispatchEvent(new CustomEvent('ade:check-updates'))`)
}

// runSetup opens the setup again.
func (a *App) runSetup() { a.execJS(`location.hash = '#view=settings:setup'`) }

func (a *App) toggleFullscreen() {
	if wruntime.WindowIsFullscreen(a.ctx) {
		wruntime.WindowUnfullscreen(a.ctx)
	} else {
		wruntime.WindowFullscreen(a.ctx)
	}
}

var buildVersion = regexp.MustCompile(`"version":\s*"([^"]*)"`)

// appVersion is the version in an app's build-info.json (appDir is its
// Contents/Resources/app), or "".
func appVersion(appDir string) string {
	b, err := os.ReadFile(filepath.Join(appDir, "build-info.json"))
	if err != nil {
		return ""
	}
	if m := buildVersion.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return ""
}

func (a *App) about() {
	v := version
	if s := appVersion(a.cfg.AppDir); s != "" {
		v = s
	}
	defer holdFocus(a.cfg.FocusGuard, func(string) {})()
	_, _ = wruntime.MessageDialog(a.ctx, wruntime.MessageDialogOptions{
		Type:    wruntime.InfoDialog,
		Title:   windowTitle,
		Message: "Version " + v + "\n\nBuilt and maintained by Parallel Works.\nhttps://parallelworks.com",
	})
}
