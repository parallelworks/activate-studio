//go:build !darwin && !windows

package main

import "github.com/wailsapp/wails/v2/pkg/menu"

// appMenu: the Linux window has no menu; the page takes the zoom keys
// (shell/shim.js).
func appMenu(*App) *menu.Menu { return nil }
