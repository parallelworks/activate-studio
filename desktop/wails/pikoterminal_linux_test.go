package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Open in a terminal with stand-in terminal programs on the PATH: one
// that ends at once with an error is passed over for the next, which gets
// the launcher's piko -r and the chat's id; where every one ends with an
// error, the answer names each with the last line it wrote.
func TestOpenInATerminalTriesTheNextWhenOneFails(t *testing.T) {
	dir := t.TempDir()
	launcher := filepath.Join(dir, "activate-studio")
	write := func(name, script string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("activate-studio", "exit 0\n")
	write("gnome-terminal", "echo starting >&2\necho '# Error constructing proxy for org.gnome.Terminal' >&2\nexit 1\n")
	// printf: where sh is bash, echo takes the leading -e for its own option.
	write("xterm", "printf '%s\\n' \"$*\" > \""+dir+"/xterm-ran\"\nexit 0\n")
	t.Setenv("PATH", dir)
	saved := startEnviron
	t.Cleanup(func() { startEnviron = saved })
	startEnviron = []string{"STUDIO_LAUNCHER=" + launcher, "PATH=" + dir}

	if err := openPikoTerminal("20261227-094828-aebf76fe"); err != nil {
		t.Fatalf("xterm was there after gnome-terminal: %v", err)
	}
	ran, _ := os.ReadFile(filepath.Join(dir, "xterm-ran"))
	if got, want := strings.TrimSpace(string(ran)), "-e "+launcher+" piko -r 20261227-094828-aebf76fe"; got != want {
		t.Errorf("xterm ran %q, want %q", got, want)
	}

	write("xterm", "echo 'xterm: Xt error: Can'\"'\"'t open display: ' >&2\nexit 1\n")
	err := openPikoTerminal("20261227-094828-aebf76fe")
	want := "No terminal opened. gnome-terminal ended at once: # Error constructing proxy for org.gnome.Terminal; xterm ended at once: xterm: Xt error: Can't open display:. Copy the command and run it in a terminal."
	if err == nil || err.Error() != want {
		t.Errorf("%v, want %q", err, want)
	}
}
