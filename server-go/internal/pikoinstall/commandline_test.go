package pikoinstall

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The Linux install script (desktop/linux/shortcuts.sh) and piko's install
// put the same folder, ~/.local/bin, on the PATH: whichever comes second adds
// no line of its own, and each one's removal leaves what the other uses.

// script runs shortcuts.sh's function fn in home, with that login shell.
func script(t *testing.T, home, shell, fn string, args ...string) string {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the install script is the Linux tarball's")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	src, _ := filepath.Abs(filepath.Join("..", "..", "..", "desktop", "linux", "shortcuts.sh"))
	cmd := exec.Command(bash, append([]string{"-c", `. "$0" && "$@"`, src, fn}, args...)...)
	cmd.Env = []string{"HOME=" + home, "SHELL=" + shell, "PATH=/usr/bin:/bin", "LC_ALL=C"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", fn, err, out)
	}
	return string(out)
}

// linesFor counts the lines in the shell's start files that put
// ~/.local/bin on the PATH.
func linesFor(t *testing.T, home string) int {
	n := 0
	for _, f := range []string{".bashrc", ".zshrc", ".config/fish/conf.d/activate-studio.fish", ".config/fish/conf.d/activate-studio-piko.fish"} {
		b, _ := os.ReadFile(filepath.Join(home, f))
		n += strings.Count(string(b), `"$HOME/.local/bin`)
	}
	return n
}

func TestPikoAddsNoLineWhereTheStudiosCommandHasOne(t *testing.T) {
	for _, shell := range []string{"/bin/bash", "/bin/zsh", "/usr/bin/fish"} {
		home := t.TempDir()
		dir := filepath.Join(home, ".local", "bin")
		if out := script(t, home, shell, "sc_path_add"); !strings.Contains(out, "Added") {
			t.Fatalf("%s: the script said %q", shell, out)
		}
		p := PathFor(shells(home, shell), dir)
		if !p.has() {
			t.Errorf("%s: piko's install does not see the script's line", shell)
		}
		if err := p.Add(); err != nil {
			t.Fatal(err)
		}
		if n := linesFor(t, home); n != 1 {
			t.Errorf("%s: %d lines put the folder on the PATH", shell, n)
		}
	}
}

func TestTheStudiosCommandAddsNoLineWherePikosIsThere(t *testing.T) {
	for _, shell := range []string{"/bin/bash", "/bin/zsh", "/usr/bin/fish"} {
		home := t.TempDir()
		if err := PathFor(shells(home, shell), filepath.Join(home, ".local", "bin")).Add(); err != nil {
			t.Fatal(err)
		}
		if out := script(t, home, shell, "sc_path_add"); !strings.Contains(out, "piko's line") {
			t.Errorf("%s: the script said %q", shell, out)
		}
		if n := linesFor(t, home); n != 1 {
			t.Errorf("%s: %d lines put the folder on the PATH", shell, n)
		}
	}
}

// Removing piko where its line is the one the Studio's command was found
// by: the line stays, as the install script's, and the Studio's uninstall
// then removes it.
func TestRemovingPikoLeavesTheLineTheStudiosCommandUses(t *testing.T) {
	for _, shell := range []string{"/bin/zsh", "/usr/bin/fish"} {
		m, mux, _ := installedWith(t, map[string]string{"SHELL": shell})
		home := m.Home
		command := filepath.Join(home, ".local", "bin", "activate-studio")
		os.WriteFile(command, []byte("#!/bin/sh\n# ACTIVATE Studio command (written by install.sh; uninstall removes it).\n"), 0o755)
		if linesFor(t, home) != 1 {
			t.Fatalf("%s: piko's install added no line", shell)
		}
		code, out, body := removeCall(mux)
		if code != http.StatusOK || len(out.Notes) != 0 {
			t.Fatalf("%s: %d %s", shell, code, body)
		}
		if strings.Contains(body, "the PATH line in") {
			t.Errorf("%s: the removal says the line went: %s", shell, body)
		}
		if n := linesFor(t, home); n != 1 {
			t.Fatalf("%s: %d lines left for the folder", shell, n)
		}
		if got := strings.TrimSpace(script(t, home, shell, "sc_line_files")); got == "" {
			t.Fatalf("%s: the install script does not find the line as its own", shell)
		}
		files := strings.Fields(script(t, home, shell, "sc_line_files"))
		for _, f := range files {
			script(t, home, shell, "sc_path_remove", f)
		}
		if n := linesFor(t, home); n != 0 {
			t.Errorf("%s: after the Studio's uninstall %d lines are left", shell, n)
		}
	}
	// Without the Studio's command the line goes with piko, as before.
	m, mux, _ := installed(t)
	removeCall(mux)
	if n := linesFor(t, m.Home); n != 0 {
		t.Errorf("with no Studio command, %d lines are left", n)
	}
}
