package main

import "github.com/wailsapp/wails/v2/pkg/menu"

// appMenu is the window's menu bar (menu.go).
func appMenu(a *App) *menu.Menu { return menuBar(a) }
