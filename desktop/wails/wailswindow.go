package main

// Wails' Windows window, reached as zoom_windows.go reaches it: the runtime's
// context holds the frontend as "frontend", whose mainWindow field is the
// window, with the Handle and the Invoke that runs a function on the window's
// thread (winc's ControlBase). Read by name, so nothing here names Wails'
// internal types; wailsfields_test.go fails when an upgrade renames them.

import (
	"context"
	"time"
)

// wailsWindow is Wails' window: its handle and its Invoke.
func wailsWindow(ctx context.Context) (hwnd uintptr, invoke func(func()) bool, ok bool) {
	if ctx == nil {
		return 0, nil, false
	}
	w, _ := fieldOf(ctx.Value("frontend"), "mainWindow")
	// winc's HWND is uintptr itself (a type alias), so Handle is this.
	win, ok := w.(interface {
		Invoke(func()) bool
		Handle() uintptr
	})
	if !ok {
		return 0, nil, false
	}
	return win.Handle(), win.Invoke, true
}

// onWindowThread runs fn on the window's thread, where Wails reads what fn
// changes. False when the window cannot be reached; fn has not run.
func onWindowThread(ctx context.Context, fn func()) bool {
	_, invoke, ok := wailsWindow(ctx)
	return ok && invoke(fn)
}

// onWindowThreadWait is onWindowThread, waiting up to 5 s for fn to have run.
func onWindowThreadWait(ctx context.Context, fn func()) bool {
	done := make(chan struct{})
	if !onWindowThread(ctx, func() { defer close(done); fn() }) {
		return false
	}
	select {
	case <-done:
		return true
	case <-time.After(5 * time.Second):
		return false
	}
}
