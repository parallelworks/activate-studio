//go:build !linux

package main

// markClosing: macOS and Windows close their window otherwise (launcher.sh,
// the background server) and keep answering a later launch as before.
func (a *App) markClosing() {}

// windowGone: Wails closes the window there itself.
func windowGone() {}

// startupDialog: Windows has its message box (startup_windows.go); macOS's
// launcher reports a window that does not open.
func startupDialog(string, string) {}

// newNoticeWindow: a launch waits for an old shell only on Linux.
func newNoticeWindow() noticeWindow { return nil }
