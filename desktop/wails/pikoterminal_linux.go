package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"github.com/parallelworks/activate-studio/desktop/wails/pikoterm"
)

// findTerminals are the terminal programs found on the window's PATH, in
// the order of pikoterm.LinuxTerminals, with their paths, and the launcher
// they would run (STUDIO_LAUNCHER, an absolute path to a program, as the
// launcher started the window); none where the launcher is missing.
func findTerminals() (names []string, paths map[string]string, launcher string) {
	launcher = pikoterm.Value(startEnviron, "STUDIO_LAUNCHER")
	if !filepath.IsAbs(launcher) {
		return nil, nil, ""
	}
	if fi, err := os.Stat(launcher); err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 == 0 {
		return nil, nil, ""
	}
	paths = map[string]string{}
	for _, t := range pikoterm.LinuxTerminals {
		if p, err := exec.LookPath(t.Name); err == nil {
			names = append(names, t.Name)
			paths[t.Name] = p
		}
	}
	return names, paths, launcher
}

// findTerminal is the first terminal program found, its path, and the
// launcher; "" for each where there is none.
func findTerminal() (name, path, launcher string) {
	names, paths, launcher := findTerminals()
	if len(names) == 0 {
		return "", "", ""
	}
	return names[0], paths[names[0]], launcher
}

// openPikoTerminal starts a terminal program on launcher piko -r id, in a
// session of its own, so the window's closing leaves it open: each found,
// in order, until one opens (pikoterm.Open).
func openPikoTerminal(id string) error {
	names, paths, launcher := findTerminals()
	return pikoterm.Open(names, func(name string) (<-chan pikoterm.Ending, error) {
		return startTerminal(paths[name], pikoterm.Argv(name, paths[name], launcher, id))
	}, pikoterm.Grace)
}

// startTerminal starts the terminal program at path with argv. Its stderr
// is a file already removed, not a pipe, so the program never meets a
// closed pipe once the window is gone; the Ending is read from it.
func startTerminal(path string, argv []string) (<-chan pikoterm.Ending, error) {
	errFile, err := os.CreateTemp("", "studio-terminal-*")
	if err != nil {
		return nil, err
	}
	os.Remove(errFile.Name())
	cmd := exec.Command(path)
	cmd.Args = argv
	cmd.Env = pikoterm.Env(startEnviron)
	cmd.Stderr = errFile
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		errFile.Close()
		return nil, err
	}
	ended := make(chan pikoterm.Ending, 1)
	go func() {
		defer errFile.Close()
		_ = cmd.Wait()
		var out []byte
		if fi, err := errFile.Stat(); err == nil {
			from := max(fi.Size()-4096, 0)
			out, _ = io.ReadAll(io.NewSectionReader(errFile, from, fi.Size()-from))
		}
		ended <- pikoterm.Ending{Code: cmd.ProcessState.ExitCode(), Said: pikoterm.LastLine(out)}
	}()
	return ended, nil
}
