//go:build !windows

package main

import (
	"os"
	"path/filepath"
)

// showStartupError: elsewhere the message goes to stderr only (startupFailed).
func showStartupError(string, string) {}

// platformStarted: nothing more once the window is up (vcruntime_windows.go).
func (a *App) platformStarted() {}

// documentsDir is the Documents folder in the home folder.
func documentsDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Documents")
}
