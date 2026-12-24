//go:build !windows

package main

import (
	"os"
	"path/filepath"
)

// showStartupError: on Linux in a message box as well, for a launch from the
// desktop (closing_linux.go); on macOS the message goes to stderr only
// (startupFailed).
func showStartupError(title, msg string) { startupDialog(title, msg) }

// platformStarted: nothing more once the window is up (vcruntime_windows.go).
func (a *App) platformStarted() {}

// documentsDir is the Documents folder in the home folder.
func documentsDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Documents")
}
