//go:build !windows

package main

import (
	"context"
	"runtime"

	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

// The Windows window's place and permissions (window_windows.go): the Mac
// keeps its frame itself (macwindow_darwin.go), and Linux leaves it to the
// window manager.
//
// closeHook: on Linux a person's close asks the page first where a program
// runs in a terminal (closeask.go). On macOS Wails takes a log out's quit
// for a person's (its applicationShouldTerminate asks the same hook), and a
// question there would cancel the log out: the window closes as before.

func (a *App) startWindows(*windows.Options) options.WindowStartState { return options.Normal }
func (a *App) nativeWindow()                                          {}

func (a *App) closeHook() func(context.Context) bool {
	if runtime.GOOS == "linux" {
		return a.askBeforeClose
	}
	return nil
}
