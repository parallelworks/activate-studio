package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

// defaultDataDir: %LOCALAPPDATA%\ACTIVATE Studio.
func defaultDataDir() string {
	if d, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0); err == nil {
		return filepath.Join(d, "ACTIVATE Studio")
	}
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "ACTIVATE Studio")
}

// documentsDir: the Documents known folder, which is not in the home folder
// when OneDrive backs it up or a person has moved it.
func documentsDir() string {
	if d, err := windows.KnownFolderPath(windows.FOLDERID_Documents, 0); err == nil {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Documents")
}

// downloadsDir: the Downloads known folder (which a person can move).
func downloadsDir() string {
	if d, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, 0); err == nil {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Downloads")
}

// openFolder shows a folder in Explorer.
func openFolder(dir string) {
	if cmd := exec.Command("explorer.exe", dir); cmd.Start() == nil {
		go func() { _ = cmd.Wait() }()
	}
}

// revealDownload shows a downloaded file selected in Explorer, as the macOS
// window shows it in the Finder (shellSelect, the server's copy of it in
// internal/index). Where the shell cannot, explorer.exe /select, which reads
// its own command line, one Go's quoting of an argument does not suit
// (explorerSelect).
func revealDownload(path string) {
	if shellSelect(path) == nil {
		return
	}
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: explorerSelect(path)}
	if cmd.Start() == nil {
		go func() { _ = cmd.Wait() }()
	}
}
