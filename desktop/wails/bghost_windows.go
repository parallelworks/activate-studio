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
	"golang.org/x/sys/windows/registry"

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
	startAtSignIn(exe)
	return newHostServer(cfg.DataDir, exe, func() error { return startServerHost(exe, cfg.DataDir) }, waitPID, events)
}

// The Run value that starts the background server at sign-in, as the
// installers write it (install.ps1, installer.iss).
const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func runCommand(exe string) string { return `"` + exe + `" --background` }

// startAtSignIn writes the Run value when an installed copy's window opens.
// The installers write it, but an update from inside the app runs neither,
// so a copy updated from a version without the background server would
// otherwise never start it at sign-in; and File, Stop Background Server
// removes it, as the Mac's disables its LaunchAgent, until the app is opened
// again. Turning it off in Task Manager's Startup apps is kept apart
// (StartupApproved\Run), so writing the value again does not undo that.
func startAtSignIn(exe string) {
	if !installedAt(filepath.Dir(exe)) {
		return
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	if v, _, err := k.GetStringValue(windowTitle); err == nil && v == runCommand(exe) {
		return
	}
	_ = k.SetStringValue(windowTitle, runCommand(exe))
}

// notAtSignIn removes the Run value when it is this copy's.
func notAtSignIn(exe string) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	if v, _, err := k.GetStringValue(windowTitle); err == nil && strings.Contains(strings.ToLower(v), strings.ToLower(exe)) {
		_ = k.DeleteValue(windowTitle)
	}
}

// installedAt: dir is where Setup or install.ps1 put the app, by the
// uninstall entry each writes; a copy run from anywhere else (an unpacked zip
// not yet installed) is not started at sign-in.
func installedAt(dir string) bool {
	for _, key := range []string{
		`Software\Microsoft\Windows\CurrentVersion\Uninstall\ActivateStudio`,
		`Software\Microsoft\Windows\CurrentVersion\Uninstall\{A7C4E2B1-3F5D-4B8E-9C2A-6D1F0E9B4A77}_is1`,
	} {
		k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		loc, _, err := k.GetStringValue("InstallLocation")
		k.Close()
		if err == nil && loc != "" && sameProgram(strings.TrimRight(loc, `\`), dir) {
			return true
		}
	}
	return false
}

// A program started by its short (8.3) path, as an old shortcut can name it,
// is the same program as the long path names.
func init() {
	longPath = func(p string) string {
		in, err := windows.UTF16FromString(p)
		if err != nil {
			return p
		}
		buf := make([]uint16, windows.MAX_LONG_PATH)
		n, err := windows.GetLongPathName(&in[0], &buf[0], uint32(len(buf)))
		if err != nil || n == 0 || int(n) > len(buf) {
			return p
		}
		return windows.UTF16ToString(buf[:n])
	}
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
		why, app := stopArgs(os.Args[2:])
		stopBackground(envOr("STUDIO_DATA_DIR", defaultDataDir()), why, app)
		return 0, true
	}
	return 0, false
}

// stopArgs reads --stop's command line: "install" (Setup) or "uninstall"
// (the uninstaller) also closes the open window rather than leave it saying
// the server was stopped; --app names the installed program to recognise
// when it is not this one, as for Setup, which runs this program from its
// temporary folder.
func stopArgs(args []string) (why, app string) {
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "install", "uninstall":
			why = args[i]
		case "--app":
			if i+1 < len(args) {
				app = args[i+1]
				i++
			}
		}
	}
	if app == "" {
		app, _ = os.Executable()
	}
	return why, app
}

// stopBackground ends the background server of dataDir, if one runs. One
// that does not answer is ended by its pid, when that is program (the
// installed app's) and it started before it wrote that pid.
func stopBackground(dataDir, why, program string) {
	if stopHost(hostSocketPath(dataDir), why, waitPID) {
		if why != "" {
			waitWindow(dataDir, program)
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
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil || !sameProgram(windows.UTF16ToString(buf[:n]), program) {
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
// close (--stop install or uninstall): Setup then finds its files free rather
// than ask to close it. run\shell.pid names the window while it runs; a pid
// whose program is not program is another process's now.
func waitWindow(dataDir, program string) {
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
	same := windows.QueryFullProcessImageName(h, 0, &buf[0], &n) == nil && sameProgram(windows.UTF16ToString(buf[:n]), program)
	windows.CloseHandle(h)
	if same {
		ended := waitPID(pid, 15*time.Second)
		hostLog(dataDir, "--stop: waited for the window (pid %d) to close: closed %v", pid, ended)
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
	exe, _ := os.Executable()
	stopBackground(a.cfg.DataDir, "", exe)
	notAtSignIn(exe)
	wruntime.Quit(a.ctx)
}

// hasBackground: the window follows a background server (the menu item).
func hasBackground(a *App) bool { _, ok := a.sup.(*hostServer); return ok }
