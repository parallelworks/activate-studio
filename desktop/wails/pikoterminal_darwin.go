package main

import (
	"os"
	"os/exec"
	"path/filepath"

	"github.com/parallelworks/activate-studio/desktop/wails/pikoterm"
)

// The Mac's Terminal, where macOS keeps it.
var macTerminals = []string{"/System/Applications/Utilities/Terminal.app", "/Applications/Utilities/Terminal.app"}

// findTerminal is Terminal and the app's own executable, which passes piko
// to its launcher; "" for each where either is missing.
func findTerminal() (name, path, launcher string) {
	bundle, _ := bundlePaths()
	if bundle == "" {
		return "", "", ""
	}
	exe, err := os.Executable()
	if err != nil {
		return "", "", ""
	}
	for _, t := range macTerminals {
		if fi, err := os.Stat(t); err == nil && fi.IsDir() {
			return "Terminal", t, exe
		}
	}
	return "", "", ""
}

// openPikoTerminal opens a .command file in Terminal (pikoterm.CommandFile): Terminal
// is given no program and arguments otherwise without AppleScript, which
// asks the person first. The file is in a folder of its own, 0700, which
// the file removes as it starts.
func openPikoTerminal(id string) error {
	name, _, app := findTerminal()
	if name == "" {
		return pikoterm.ErrNoTerminal
	}
	dir, err := os.MkdirTemp("", "studio-piko-")
	if err != nil {
		return err
	}
	file := filepath.Join(dir, "piko.command")
	if err := os.WriteFile(file, []byte(pikoterm.CommandFile(app, id, dir)), 0o700); err != nil {
		os.RemoveAll(dir)
		return err
	}
	if err := exec.Command("/usr/bin/open", "-a", "Terminal", file).Run(); err != nil {
		os.RemoveAll(dir)
		return err
	}
	return nil
}
