//go:build !windows

package main

// The background server is the Windows app's (bghost_windows.go): the Mac
// app has its LaunchAgent (launcher_darwin.go), and the Linux window runs
// the server itself.

func backgroundRunner(Config, func(ServerEvent)) serverRunner { return nil }
func maybeBackground() (int, bool)                            { return 0, false }
func (a *App) stopBackgroundServer()                          {}
func hasBackground(*App) bool                                 { return false }
