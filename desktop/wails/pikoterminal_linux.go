package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"github.com/parallelworks/activate-studio/desktop/wails/pikoterm"
)

// findTerminal is the first terminal program found on the window's PATH,
// its path, and the launcher it would run (STUDIO_LAUNCHER, an absolute
// path to a program, as the launcher started the window); "" for each
// where either is missing.
func findTerminal() (name, path, launcher string) {
	launcher = pikoterm.Value(startEnviron, "STUDIO_LAUNCHER")
	if !filepath.IsAbs(launcher) {
		return "", "", ""
	}
	if fi, err := os.Stat(launcher); err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 == 0 {
		return "", "", ""
	}
	for _, t := range pikoterm.LinuxTerminals {
		if p, err := exec.LookPath(t.Name); err == nil {
			return t.Name, p, launcher
		}
	}
	return "", "", ""
}

// openPikoTerminal starts the terminal program on launcher piko -r id, in
// a session of its own, so the window's closing leaves it open.
func openPikoTerminal(id string) error {
	name, path, launcher := findTerminal()
	if name == "" {
		return pikoterm.ErrNoTerminal
	}
	cmd := exec.Command(path)
	cmd.Args = pikoterm.Argv(name, path, launcher, id)
	cmd.Env = pikoterm.Env(startEnviron)
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
