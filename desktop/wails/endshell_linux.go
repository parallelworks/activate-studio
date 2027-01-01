package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// endShell ends the shell named in runDir's shell.pid, a closing one that
// has not ended in time (waitClosing). The number is checked against the
// process's program, as this shell's own or one named activate-studio, so
// that a stale or reused number is never signalled, and this process is
// never the one. Its server's guard then stops the server (Pdeathsig).
func endShell(runDir string) (int, bool) {
	b, err := os.ReadFile(filepath.Join(runDir, "shell.pid"))
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 1 || pid == os.Getpid() {
		return 0, false
	}
	cmd, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		return 0, false
	}
	prog := filepath.Base(string(bytes.SplitN(cmd, []byte{0}, 2)[0]))
	if !strings.HasPrefix(prog, "activate-studio") && prog != filepath.Base(os.Args[0]) {
		return 0, false
	}
	return pid, syscall.Kill(pid, syscall.SIGKILL) == nil
}
