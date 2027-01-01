package main

// The Windows bar in the page's color, as the Mac's is (titlebar.go): the
// caption takes the page's #rrggbb and its title the ink that reads on it,
// through DWM's caption and text color attributes (Windows 11). Wails applies
// its windows.Options.CustomTheme each time the window is activated or loses
// the focus, so the colors live there, and a change asks Wails to apply them
// again by setting its theme. The theme itself, dark for a bar that takes
// white ink and light otherwise, is the light or dark caption Windows 10
// draws where it cannot color one: a dark page gets a dark bar there too. In
// a high contrast theme Wails leaves the caption to Windows. The menu bar
// under the caption takes the caption's colors too, drawn item by item
// (menubar_windows.go), except in a high contrast theme.

import (
	"context"
	"sync"

	"github.com/wailsapp/wails/v2/pkg/options/windows"
	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// dwmDefaultColor is DWMWA_COLOR_DEFAULT, 0xFFFFFFFF: the system's own color.
const dwmDefaultColor int32 = -1

var bar = struct {
	mu    sync.Mutex
	theme *windows.ThemeSettings // the window's, from wails.Run on
	dark  bool                   // the bar takes white ink
	ctx   context.Context        // the window's, once it exists
}{theme: &windows.ThemeSettings{
	DarkModeTitleBar: dwmDefaultColor, DarkModeTitleBarInactive: dwmDefaultColor,
	DarkModeTitleText: dwmDefaultColor, DarkModeTitleTextInactive: dwmDefaultColor,
	DarkModeBorder: dwmDefaultColor, DarkModeBorderInactive: dwmDefaultColor,
	LightModeTitleBar: dwmDefaultColor, LightModeTitleBarInactive: dwmDefaultColor,
	LightModeTitleText: dwmDefaultColor, LightModeTitleTextInactive: dwmDefaultColor,
	LightModeBorder: dwmDefaultColor, LightModeBorderInactive: dwmDefaultColor,
}}

// useOwnTitleBar: the Windows bar is the system's, colored by paintBar.
func useOwnTitleBar(string) {}

// titleMetrics: the window has a title bar of its own, in either layout.
func titleMetrics(bool) (int, int) { return 0, 0 }

// setWindowCompact: nothing to move.
func setWindowCompact(bool) {}

// paintBar gives the window's caption the page's #rrggbb (checked by
// setBarColor). Before the window exists it sets what the window opens with.
func paintBar(color string) {
	caption, text, dim, dark := barColors(color)
	bar.mu.Lock()
	ctx := bar.ctx
	bar.dark = dark
	bar.mu.Unlock()
	set := func() {
		t := bar.theme
		t.DarkModeTitleBar, t.DarkModeTitleBarInactive = caption, caption
		t.LightModeTitleBar, t.LightModeTitleBarInactive = caption, caption
		t.DarkModeTitleText, t.LightModeTitleText = text, text
		t.DarkModeTitleTextInactive, t.LightModeTitleTextInactive = dim, dim
	}
	if ctx == nil {
		set()
		return
	}
	// On the window's thread, where Wails reads them.
	if !onWindowThread(ctx, set) {
		set()
	}
	if dark {
		wruntime.WindowSetDarkTheme(ctx)
	} else {
		wruntime.WindowSetLightTheme(ctx)
	}
	// The pop-ups' captions too (popup_windows.go).
	paintPopupBars(caption, text, dark)
	// And the menu bar under the caption (menubar_windows.go).
	paintMenuBar(ctx, caption, text, dim, dark)
}

// barOptions is the theme and caption colors the window opens with: the
// colors the last launch ended with (restoreBarColor runs before wails.Run),
// or the system's when none is saved.
func barOptions() (windows.Theme, *windows.ThemeSettings) {
	bar.mu.Lock()
	defer bar.mu.Unlock()
	if bar.theme.LightModeTitleBar == dwmDefaultColor {
		return windows.SystemDefault, bar.theme
	}
	if bar.dark {
		return windows.Dark, bar.theme
	}
	return windows.Light, bar.theme
}

// barAttach: the window exists; later colors go to it.
func barAttach(ctx context.Context) {
	bar.mu.Lock()
	bar.ctx = ctx
	bar.mu.Unlock()
	attachMenuBar(ctx)
}
