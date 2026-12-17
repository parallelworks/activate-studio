//go:build !windows

package main

import (
	"context"

	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

// The Windows window's place and permissions (window_windows.go): the Mac
// keeps its frame itself (macwindow_darwin.go), and Linux leaves it to the
// window manager.

func (a *App) startWindows(*windows.Options) options.WindowStartState { return options.Normal }
func (a *App) nativeWindow()                                          {}
func (a *App) closeHook() func(context.Context) bool                  { return nil }
