package main

// The background server's Windows parts (bghost.go): starting it apart from
// the window, the --background and --stop command lines, waiting for a
// program to end, and File, Stop Background Server.

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// backgroundRunner is the window's server: the background server, for an
// installed app (a tree) where Unix-domain sockets work (Windows 10 1803 and
// later); otherwise nil, and the window runs the server itself and ends it
// when it closes, as before.
func backgroundRunner(cfg Config, events func(ServerEvent)) serverRunner {
	if cfg.Tree == "" || !unixSockets() {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	return newHostServer(cfg.DataDir, exe, func() error { return startServerHost(exe, cfg.DataDir) }, waitPID, events)
}

// unixSockets: this Windows can listen on a Unix-domain socket.
func unixSockets() bool {
	p := filepath.Join(os.TempDir(), "activate-studio-probe-"+strconv.Itoa(os.Getpid())+".sock")
	_ = os.Remove(p)
	l, err := net.Listen("unix", p)
	if err != nil {
		return false
	}
	l.Close()
	_ = os.Remove(p)
	return true
}

// startServerHost starts this program with --background, apart from the
// window: out of any job the window is in where the job allows it (a
// terminal's, which ends its processes with it), in a process group of its
// own, working in the data folder rather than the app's, which an update
// renames. The self test's settings are the window's, not the server's.
func startServerHost(exe, dataDir string) error {
	start := func(flags uint32) error {
		cmd := exec.Command(exe, "--background")
		cmd.Dir = dataDir
		cmd.Env = envWithout(os.Environ(), "STUDIO_WAIT_PID")
		var kept []string
		for _, kv := range cmd.Env {
			if !strings.HasPrefix(strings.ToUpper(kv), "STUDIO_SHELL_TEST") {
				kept = append(kept, kv)
			}
		}
		cmd.Env = kept
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: flags}
		if err := cmd.Start(); err != nil {
			return err
		}
		// Not waited for: it outlives the window.
		return cmd.Process.Release()
	}
	err := start(windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_BREAKAWAY_FROM_JOB)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		err = start(windows.CREATE_NEW_PROCESS_GROUP)
	}
	return err
}

// waitPID waits for process pid to end, or for timeout; true once it has.
func waitPID(pid int, timeout time.Duration) bool {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return true // gone already, or never ours to wait for
	}
	defer windows.CloseHandle(h)
	ev, _ := windows.WaitForSingleObject(h, uint32(timeout/time.Millisecond))
	return ev == windows.WAIT_OBJECT_0
}

// maybeBackground runs the --background and --stop command lines, and
// reports whether it did (the process then exits with code).
func maybeBackground() (int, bool) {
	if len(os.Args) < 2 {
		return 0, false
	}
	switch os.Args[1] {
	case "--background":
		cfg, err := loadConfig()
		if err != nil {
			// Started at login with nobody to tell: the log says it.
			hostLog(envOr("STUDIO_DATA_DIR", defaultDataDir()), "the background server cannot start: %v", err)
			return 2, true
		}
		exe, _ := os.Executable()
		return runServerHost(cfg, exe), true
	case "--stop":
		// --stop install: Setup and the uninstaller, which also close the
		// open window rather than leave it saying the server was stopped.
		why := ""
		if len(os.Args) > 2 && os.Args[2] == "install" {
			why = "install"
		}
		stopBackground(envOr("STUDIO_DATA_DIR", defaultDataDir()), why)
		return 0, true
	}
	return 0, false
}

// stopBackground ends the background server of dataDir, if one runs. One
// that does not answer is ended by its pid, when that is this program and
// it started before it wrote that pid.
func stopBackground(dataDir, why string) {
	if stopHost(hostSocketPath(dataDir), why, waitPID) {
		if why == "install" {
			waitWindow(dataDir)
		}
		return
	}
	pidFile := filepath.Join(dataDir, "run", "server.pid")
	b, err := os.ReadFile(pidFile)
	if err != nil {
		return
	}
	written, err := os.Stat(pidFile)
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 0 {
		return
	}
	exe, _ := os.Executable()
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil || !sameProgram(windows.UTF16ToString(buf[:n]), exe) {
		return
	}
	// The background server writes the file once it has started: a process
	// started after that has the pid of one that ended (a window, say).
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &created, &exited, &kernel, &user) != nil ||
		time.Unix(0, created.Nanoseconds()).After(written.ModTime()) {
		return
	}
	// Its job ends the server with it.
	_ = windows.TerminateProcess(h, 1)
	_, _ = windows.WaitForSingleObject(h, 15000)
}

// waitWindow waits for the window of dataDir to end, once it was told to
// close (--stop install): Setup then finds its files free rather than ask
// to close it. run\shell.pid names the window while it runs; a pid whose
// program is not this one is another process's now.
func waitWindow(dataDir string) {
	b, err := os.ReadFile(filepath.Join(dataDir, "run", "shell.pid"))
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 0 {
		return
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	exe, _ := os.Executable()
	same := windows.QueryFullProcessImageName(h, 0, &buf[0], &n) == nil && sameProgram(windows.UTF16ToString(buf[:n]), exe)
	windows.CloseHandle(h)
	if same {
		waitPID(pid, 15*time.Second)
	}
}

// stopBackgroundServer is File, Stop Background Server: asked first, as on
// the Mac, then the server stops and the window quits.
func (a *App) stopBackgroundServer() {
	if _, ok := a.sup.(*hostServer); !ok {
		return
	}
	var answer string
	func() {
		defer holdFocus(a.cfg.FocusGuard, func(string) {})()
		answer, _ = wruntime.MessageDialog(a.ctx, wruntime.MessageDialogOptions{
			Type:    wruntime.QuestionDialog,
			Title:   "Stop the background server?",
			Message: windowTitle + " stops until you open it again.",
		})
	}()
	if answer != "Yes" {
		return
	}
	a.sup.Stop()
	stopBackground(a.cfg.DataDir, "")
	wruntime.Quit(a.ctx)
}

// hasBackground: the window follows a background server (the menu item).
func hasBackground(a *App) bool { _, ok := a.sup.(*hostServer); return ok }
