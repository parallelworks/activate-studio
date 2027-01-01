package main

// The Studio's server as a child of the shell: started on 127.0.0.1, waited
// for until GET /api/version answers, started again when it asks for it
// (exit 75 after a settings change, exit 76 after an update), and reported
// as failed for any other exit, until Retry. Stop ends the server and every
// process it started: its process group on Linux and macOS, its Job Object
// on Windows (proc_unix.go, proc_windows.go).
//
// With a payload tree (the Linux app) the server is started through the
// tree's own run script, studio-run.sh --once, which sets up the payload's
// Node, Python, GUFI and tesseract, the login shell's PATH and the models
// exactly as the run loop does without a window; the shell does the
// restarting itself. A Windows tree has no run script (no bash): the
// supervisor sets up what the script would and starts the tree's Go server
// itself (payload.go). Without a tree (a checkout) it starts node directly.
//
// With GoServer set (STUDIO_GO_SERVER=1, see goServerPaths) the server is
// the Go front server (server-go/cmd/studio-server, docs/GO-PORT.md), which
// starts Node behind it on a loopback port (STUDIO_NODE_SPAWN=1) and passes
// on Node's exit status, so 75 and 76 work as before. With a tree the run
// script starts it (STUDIO_GO_SERVER_BIN, read from the tree at each start,
// since an update or a rollback replaces the tree); without one the
// supervisor does.
// SemanticMap, when set, is given to the server as STUDIO_SEMANTIC_MAP_BIN.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	exitRestart  = 75 // a setting changed; start again (deploy/mac/studio-run.sh)
	exitRelaunch = 76 // an update replaced the app; start again and reload

	// startupAttempts is how many launches one start gets: the first, then
	// one more after it did not answer. On a virtual machine under TCG a
	// launch that answered took 21 s, and launches that had bound the port at
	// 73 s and 95 s were killed by the old 90 s deadline before they
	// answered; a desktop takes about a second.
	startupAttempts = 2

	// healthTimeout is one /api/version request's limit. A server that has
	// bound its port may still be starting Node and the index behind it; the
	// request is also canceled by the startup deadline, so a shorter timeout
	// only abandons answers that were coming.
	healthTimeout = 10 * time.Second
)

// ServerEvent is what the supervisor tells the window.
type ServerEvent struct {
	Kind    string // "starting", "ready", "failed"
	Port    int
	Reason  string // why it (re)started: "launch", "exit-75", "exit-76", "relaunch", "retry", "startup-retry"
	RetryOf string // for "startup-retry": the reason it makes good on, whose page behavior the ready keeps
	Message string // for "failed": the end of the server's log
}

type Supervisor struct {
	RunScript   string // the payload's studio-run.sh; when set the server starts through it
	Tree        string // the payload tree (Windows has no run script; the shell sets its environment)
	Node        string // the node binary (no RunScript)
	Script      string // server/dist/main.js (no RunScript)
	GoServer    string // studio-server, the Go front server; empty: Node alone
	SemanticMap string // the Go semantic-map binary, for STUDIO_SEMANTIC_MAP_BIN; empty: the server's default
	AppDir      string // the Studio checkout or bundle (the server's working directory)
	DataDir     string // per-user data: studio.env, index, logs
	KBRoot      string // the documents folder
	Events      func(ServerEvent)
	Pause       time.Duration // the wait before starting again after an update's stop (default 2 s; tests shorten it)
	// StartupDeadline is how long a launch may take to answer /api/version
	// before it is stopped and tried again (default 5 min; tests shorten it).
	// A launch on a virtual machine under TCG answered in 21 s, and two that
	// had bound the port at 73 s and 95 s were killed by the old 90 s
	// deadline before they answered; a desktop takes about a second.
	StartupDeadline time.Duration
	// KeepAlive: a server that stops for any other reason is started again
	// after a pause, 2 s doubling to a minute and back to 2 s once one has
	// run a minute, as studio-run.sh's loop does under the Mac's
	// LaunchAgent; the window still shows the failure, with Try Again,
	// meanwhile. The Windows app's background server (bghost.go) sets it;
	// a window's own server waits for Try Again.
	KeepAlive bool

	mu       sync.Mutex
	child    *serverProcess
	port     int
	stopping bool
	restart  string // a restart the shell asked for, and its reason
	retry    chan string
	starts   int
	stops    []time.Time // stops of the server shortly after an update, for the rollback
}

// Port is the port the server was last started on.
func (s *Supervisor) Port() int { s.mu.Lock(); defer s.mu.Unlock(); return s.port }

// Run starts the server and keeps it running until Stop. Call once, in its
// own goroutine.
func (s *Supervisor) Run() {
	s.mu.Lock()
	s.retry = make(chan string, 1)
	s.mu.Unlock()
	reason := "launch"
	retryOf := "" // the reason a startup-retry makes good on
	attempts := 0 // launches since the server last answered
	backoff := keepAliveFirst
	for {
		s.recoverTree()
		startedAt := time.Now()
		code, ready, err := s.runOnce(reason, retryOf)
		s.mu.Lock()
		stopping := s.stopping
		asked := s.restart
		s.restart = ""
		s.mu.Unlock()
		if stopping {
			return
		}
		if ready {
			attempts = 0
		} else {
			attempts++
		}
		switch {
		case asked != "":
			reason = asked
			retryOf = ""
			attempts = 0
		case err == nil && code == exitRestart:
			reason = "exit-75"
			retryOf = ""
			attempts = 0
		case err == nil && code == exitRelaunch && runtime.GOOS == "windows" && s.Tree != "":
			// The update is unpacked beside the app, and a helper outside it
			// waits for this window to end before it moves the folders and
			// opens the new copy: quit rather than start the old server
			// again.
			s.emit(ServerEvent{Kind: "relaunch", Reason: "exit-76"})
			return
		case err == nil && code == exitRelaunch:
			reason = "exit-76"
			retryOf = ""
			attempts = 0
		case !ready && attempts < startupAttempts:
			// The launch did not answer. On a slow machine that can be the
			// machine rather than the server, so try it once more the same
			// way before showing the failure. Keep the reason it makes good
			// on: the ready event keeps that launch's page behavior.
			if retryOf == "" {
				retryOf = reason
			}
			reason = "startup-retry"
			continue
		case s.RunScript != "" && err == nil && code != exitRestart && s.pendingUpdate():
			// Just after an update (updates/pending.json, written by the
			// server when it swaps the new payload in): as the run loop
			// does, start it again quietly, and after three stops within
			// two minutes put the previous payload back.
			if s.afterUpdateStop(startedAt) {
				reason = "rollback"
			} else {
				reason = "after-update"
			}
			retryOf = ""
		default:
			msg := fmt.Sprintf("The Studio's server stopped (exit status %d).", code)
			if err != nil {
				msg = "The Studio's server did not start: " + err.Error()
			}
			if tail := logTail(s.logFile(), 6); tail != "" {
				msg += "\n\n" + tail
			}
			s.emit(ServerEvent{Kind: "failed", Message: msg})
			// Wait for Retry (or Stop, which closes the channel). Try Again
			// gets the automatic retry too, rather than one attempt and a
			// failure because the failed launches used the budget.
			var after <-chan time.Time
			if s.KeepAlive {
				if time.Since(startedAt) > time.Minute {
					backoff = keepAliveFirst
				}
				s.logLine(fmt.Sprintf("the server stopped; starting it again in %s", backoff))
				after = time.After(backoff)
				backoff = min(backoff*2, keepAliveMost)
			}
			select {
			case r, ok := <-s.retry:
				if !ok {
					return
				}
				reason = r
			case <-after:
				reason = "keep-alive"
			}
			// A Stop that came as the pause ended may have lost the select
			// to the timer: not started again after it.
			s.mu.Lock()
			stopping := s.stopping
			s.mu.Unlock()
			if stopping {
				return
			}
			retryOf = ""
			attempts = 0
		}
	}
}

// recoverTree finishes or undoes an update that was cut off between its two
// directory moves, which leaves the payload at no path (studio-recover.sh,
// in the payload: see docs/LINUX-APP.md, Updates). It runs before every
// start of the server, and does nothing when the payload is there and the
// server left no swap file. The script is run from the payload, or, when
// that is gone, from the staged or the previous copy beside it.
func (s *Supervisor) recoverTree() {
	if s.RunScript == "" {
		return
	}
	if _, err := os.Stat(s.RunScript); err == nil {
		if _, err := os.Stat(filepath.Join(s.DataDir, "updates", "swap.json")); err != nil {
			return
		}
	}
	tree := filepath.Dir(s.RunScript)
	beside := filepath.Join(filepath.Dir(tree), "."+filepath.Base(tree))
	for _, dir := range []string{tree, beside + ".new", beside + ".previous"} {
		script := filepath.Join(dir, "studio-recover.sh")
		if _, err := os.Stat(script); err != nil {
			continue
		}
		_ = exec.Command("/bin/bash", script, tree, s.DataDir).Run()
		return
	}
	// A payload that predates the script: put the previous one back.
	if _, err := os.Stat(s.RunScript); err != nil {
		if _, err := os.Stat(beside + ".previous"); err == nil {
			_ = os.Rename(beside+".previous", tree)
		}
	}
}

func (s *Supervisor) pendingFile() string { return filepath.Join(s.DataDir, "updates", "pending.json") }

func (s *Supervisor) pendingUpdate() bool {
	_, err := os.Stat(s.pendingFile())
	return err == nil
}

// afterUpdateStop handles a stop of the server while an update is pending
// (the rules of studio-run.sh's loop). It reports whether the previous
// payload was put back.
func (s *Supervisor) afterUpdateStop(started time.Time) (rolledBack bool) {
	now := time.Now()
	if now.Sub(started) > 60*time.Second {
		// It stayed up a minute: the update is good.
		_ = os.Remove(s.pendingFile())
		s.stops = nil
		return false
	}
	recent := []time.Time{now}
	for _, t := range s.stops {
		if now.Sub(t) <= 2*time.Minute {
			recent = append(recent, t)
		}
	}
	s.stops = recent
	if len(recent) >= 3 {
		s.stops = nil
		_ = exec.Command("/bin/bash", s.RunScript, "--rollback", s.DataDir, strconv.Itoa(len(recent))).Run()
		return true
	}
	time.Sleep(s.afterUpdatePause())
	return false
}

func (s *Supervisor) afterUpdatePause() time.Duration {
	if s.Pause != 0 {
		return s.Pause
	}
	return 2 * time.Second
}

// Restart stops the running server and starts it again (the page's
// relaunch request). The window reloads once it answers.
func (s *Supervisor) Restart(reason string) {
	s.mu.Lock()
	s.restart = reason
	c := s.child
	s.mu.Unlock()
	if c != nil {
		c.stop()
	}
}

// Retry starts the server again after it failed.
func (s *Supervisor) Retry() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.retry != nil && !s.stopping {
		select {
		case s.retry <- "retry":
		default:
		}
	}
}

// Stop ends the server and everything it started, and the loop with it.
func (s *Supervisor) Stop() {
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		return
	}
	s.stopping = true
	c := s.child
	if s.retry != nil {
		close(s.retry)
	}
	s.mu.Unlock()
	if c != nil {
		c.stop()
	}
}

// endSession stops the server and waits for it to end, also where a stop
// was already under way, when Stop returns at once (sessionend.go).
func (s *Supervisor) endSession() {
	s.Stop()
	s.mu.Lock()
	c := s.child
	s.mu.Unlock()
	if c == nil {
		return
	}
	select {
	case <-c.done:
	case <-time.After(sessionEndLimit):
	}
}

func (s *Supervisor) emit(e ServerEvent) {
	if s.Events != nil {
		s.Events(e)
	}
}

func (s *Supervisor) logFile() string { return filepath.Join(s.DataDir, "logs", "studio.log") }

// The pauses before a stopped server is started again under KeepAlive.
var keepAliveFirst, keepAliveMost = 2 * time.Second, time.Minute

// logLine adds one of the shell's lines to the server's log.
func (s *Supervisor) logLine(msg string) { shellLog(s.DataDir, msg) }

// shellLog adds one of the shell's lines to the server's log in dataDir.
func shellLog(dataDir, msg string) {
	f, err := os.OpenFile(filepath.Join(dataDir, "logs", "studio.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s shell: %s\n", time.Now().Format(time.RFC3339), msg)
}

// startupDeadline: five minutes, since launches on a slow virtual machine have
// needed more than the old 90 s where a desktop takes about a second, unless a
// test shortened it.
func (s *Supervisor) startupDeadline() time.Duration {
	if s.StartupDeadline > 0 {
		return s.StartupDeadline
	}
	return 5 * time.Minute
}

// runOnce starts one server, reports it ready, and waits for it to exit. ready
// is false when the server did not answer before the deadline or exited
// first; Run starts it once more in that case.
func (s *Supervisor) runOnce(reason, retryOf string) (code int, ready bool, err error) {
	settings := readSettings(filepath.Join(s.DataDir, "studio.env"))
	port := s.choosePort(settings)
	s.emit(ServerEvent{Kind: "starting", Port: port, Reason: reason, RetryOf: retryOf})

	if err := os.MkdirAll(filepath.Join(s.DataDir, "logs"), 0o755); err != nil {
		return -1, false, err
	}
	if s.payload() {
		// The run script keeps one previous log; here the shell does.
		rotateLog(s.logFile(), 10<<20)
	}
	log, err := os.OpenFile(s.logFile(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return -1, false, err
	}
	defer log.Close()
	fmt.Fprintf(log, "%s shell: starting the server on http://127.0.0.1:%d/ (%s)\n", time.Now().Format(time.RFC3339), port, reason)

	cmd := s.command(port, settings)
	cmd.Stdout = log
	cmd.Stderr = log
	// Where the server says that its stop has begun, and what it waits for
	// (stopstage.go), beside the shell's own files.
	stage := stageFile(s.DataDir)
	_ = os.MkdirAll(filepath.Dir(stage), 0o755)
	if cmd.Env == nil {
		cmd.Env = os.Environ()
	}
	cmd.Env = append(envWithout(cmd.Env, stageEnv), stageEnv+"="+stage)
	child, err := startServerProcess(cmd, stage)
	if err != nil {
		return -1, false, err
	}
	s.mu.Lock()
	s.child = child
	s.port = port
	s.starts++
	s.mu.Unlock()

	var waitErr error
	go func() { waitErr = cmd.Wait(); child.exited() }()

	ctx, cancel := context.WithTimeout(context.Background(), s.startupDeadline())
	readyErr := waitForServer(ctx, port, child.done)
	cancel()
	if readyErr == nil {
		s.emit(ServerEvent{Kind: "ready", Port: port, Reason: reason, RetryOf: retryOf})
	} else {
		fmt.Fprintf(log, "%s shell: %v\n", time.Now().Format(time.RFC3339), readyErr)
		child.stop()
	}
	<-child.done
	// Whatever the server left behind (a build it started, a helper) goes
	// with it, so a restart starts clean.
	child.killTree()
	child.close()
	s.mu.Lock()
	s.child = nil
	s.mu.Unlock()

	code = cmd.ProcessState.ExitCode()
	fmt.Fprintf(log, "%s shell: the server exited with status %d\n", time.Now().Format(time.RFC3339), code)
	if readyErr != nil && code == 0 {
		return -1, false, readyErr
	}
	var exitErr *exec.ExitError
	if waitErr != nil && !errors.As(waitErr, &exitErr) {
		return code, readyErr == nil, waitErr
	}
	return code, readyErr == nil, nil
}

// command is the process that runs the server on port: the payload's run
// script for one start, or node itself.
func (s *Supervisor) command(port int, settings map[string]string) *exec.Cmd {
	if s.RunScript != "" {
		cmd := exec.Command("/bin/bash", s.RunScript, "--once", s.DataDir)
		cmd.Dir = s.DataDir
		// studio.env still wins over STUDIO_RUN_PORT, as choosePort expects.
		// Which server runs is the shell's choice, not an inherited variable's.
		cmd.Env = append(envWithout(os.Environ(), "STUDIO_GO_SERVER_BIN"), "STUDIO_RUN_PORT="+strconv.Itoa(port))
		if s.KBRoot != "" {
			cmd.Env = append(cmd.Env, "STUDIO_DEFAULT_KB="+s.KBRoot)
		}
		// Read from the tree as it is now, not as it was at launch: an
		// update or a rollback replaces it under the running shell, and a
		// payload without app/bin (a Node release put back) must not be
		// handed a Go server that is no longer there.
		goServer, semanticMap := goServerPaths(os.Getenv, filepath.Dir(s.RunScript), s.AppDir)
		if goServer != "" {
			cmd.Env = append(cmd.Env, "STUDIO_GO_SERVER_BIN="+goServer)
			if semanticMap != "" {
				cmd.Env = append(envWithout(cmd.Env, "STUDIO_SEMANTIC_MAP_BIN"), "STUDIO_SEMANTIC_MAP_BIN="+semanticMap)
			}
		}
		return cmd
	}
	if s.payload() {
		return s.payloadCommand(port, settings)
	}
	if s.GoServer != "" {
		cmd := exec.Command(s.GoServer)
		cmd.Dir = s.AppDir
		env := append(s.serverEnv(port, settings), "STUDIO_PROJECT_ROOT="+s.AppDir)
		// As the payload's run script does: Node behind the Go server when
		// the tree has a real one, and STUDIO_NODE=off when it has none (a
		// Go-only payload), so the server neither spawns Node nor expects it.
		if s.realNode() {
			env = append(env, "STUDIO_NODE_SPAWN=1", "STUDIO_NODE_BIN="+s.Node,
				"STUDIO_NODE_MAIN="+s.Script)
		} else {
			env = append(env, "STUDIO_NODE=off")
		}
		cmd.Env = env
		if s.SemanticMap != "" {
			cmd.Env = append(envWithout(cmd.Env, "STUDIO_SEMANTIC_MAP_BIN"), "STUDIO_SEMANTIC_MAP_BIN="+s.SemanticMap)
		}
		return cmd
	}
	cmd := exec.Command(s.Node, s.Script)
	cmd.Dir = s.AppDir
	cmd.Env = s.serverEnv(port, settings)
	return cmd
}

// envWithout is env less the variables named.
func envWithout(env []string, names ...string) []string {
	out := make([]string, 0, len(env))
next:
	for _, kv := range env {
		for _, n := range names {
			if strings.HasPrefix(kv, n+"=") {
				continue next
			}
		}
		out = append(out, kv)
	}
	return out
}

// binName is a payload program's file name on goos. The host system is not
// enough: a test on a Windows runner asks for the Linux rules, and the
// names must follow the system asked for.
func binName(goos, name string) string {
	if goos == "windows" {
		return name + ".exe"
	}
	return name
}

// goServerPaths: the Go front server and the Go semantic map, from the tree
// (app/bin/) or a checkout (server-go/bin/), or STUDIO_GO_SERVER_BIN and
// STUDIO_SEMANTIC_MAP_BIN when set. The switch is STUDIO_GO_SERVER: 1 turns
// the Go server on, 0 off, and unset it is on for a Go release, a tree whose
// manifest.json says "server": "go" (docs/UPDATES.md, "The Go version").
// A tree without a Node (node/PLACEHOLDER) runs Go whatever the switch says.
// Empty when it is off or studio-server is not there, which leaves Node alone.
func goServerPaths(getenv func(string) string, tree, appDir string) (server, semanticMap string) {
	return goServerPathsFor(runtime.GOOS, getenv, tree, appDir)
}

func goServerPathsFor(goos string, getenv func(string) string, tree, appDir string) (server, semanticMap string) {
	on := getenv("STUDIO_GO_SERVER") == "1"
	if tree != "" && !on {
		goRelease, noNode := treeServer(tree)
		on = noNode || (goRelease && getenv("STUDIO_GO_SERVER") != "0")
	}
	if !on {
		return "", ""
	}
	dir := filepath.Join(appDir, "server-go", "bin")
	if tree != "" {
		dir = filepath.Join(tree, "app", "bin")
	}
	return serverPrograms(goos, getenv, dir)
}

// serverPrograms: studio-server and semantic-map in dir, or the files
// STUDIO_GO_SERVER_BIN and STUDIO_SEMANTIC_MAP_BIN name, each as a program
// file on goos (programFile). server is empty when it is not there, and
// semanticMap likewise.
func serverPrograms(goos string, getenv func(string) string, dir string) (server, semanticMap string) {
	server = getenv("STUDIO_GO_SERVER_BIN")
	if server == "" {
		server = filepath.Join(dir, binName(goos, "studio-server"))
	}
	if server = programFile(goos, server); server == "" {
		return "", ""
	}
	semanticMap = getenv("STUDIO_SEMANTIC_MAP_BIN")
	if semanticMap == "" {
		semanticMap = filepath.Join(dir, binName(goos, "semantic-map"))
	}
	return server, programFile(goos, semanticMap)
}

// programFile is the program at path, or "" when there is none: the file
// itself, or on Windows, where os.Stat does not add the .exe that running a
// program does, path.exe.
func programFile(goos, path string) string {
	if st, err := os.Stat(path); err == nil && !st.IsDir() {
		return path
	}
	if goos == "windows" && !strings.EqualFold(filepath.Ext(path), ".exe") {
		if st, err := os.Stat(path + ".exe"); err == nil && !st.IsDir() {
			return path + ".exe"
		}
	}
	return ""
}

// treeServer reads what a payload tree says about its server: a Go release
// ("server": "go" in manifest.json), and no Node of its own (node/PLACEHOLDER,
// the stand-in kept for older updaters' checks).
func treeServer(tree string) (goRelease, noNode bool) {
	if b, err := os.ReadFile(filepath.Join(tree, "manifest.json")); err == nil {
		var m struct {
			Server string `json:"server"`
		}
		goRelease = json.Unmarshal(b, &m) == nil && m.Server == "go"
	}
	_, err := os.Stat(filepath.Join(tree, "node", "PLACEHOLDER"))
	return goRelease, err == nil
}

// choosePort: the port studio.env names (Settings, Server saves one there),
// else the port used last, remembered in the data folder so the window's
// address (and with it the page's saved settings) stays the same from one
// launch to the next, if it is still free, else 4180 if free, else a free
// one.
func (s *Supervisor) choosePort(settings map[string]string) int {
	if p, err := strconv.Atoi(settings["PORT"]); err == nil && p >= 1024 && p <= 65535 {
		return p
	}
	file := filepath.Join(s.DataDir, "run", "server-port")
	s.mu.Lock()
	last := s.port
	s.mu.Unlock()
	if last == 0 {
		last = readPort(file)
	}
	for _, p := range []int{last, 4180} {
		if p != 0 && portFree(p) {
			writePort(file, p)
			return p
		}
	}
	p := freePort()
	writePort(file, p)
	return p
}

// readPort and writePort keep a port number in a small file.
func readPort(file string) int {
	b, err := os.ReadFile(file)
	if err != nil {
		return 0
	}
	p, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || p < 1024 || p > 65535 {
		return 0
	}
	return p
}

func writePort(file string, p int) {
	_ = os.MkdirAll(filepath.Dir(file), 0o755)
	_ = os.WriteFile(file, []byte(strconv.Itoa(p)+"\n"), 0o644)
}

// serverEnv is the environment deploy/mac/studio-run.sh gives the server
// (its macOS parts, the system proxy and the login shell's PATH, excepted),
// then studio.env on top.
func (s *Supervisor) serverEnv(port int, settings map[string]string) []string {
	return s.serverEnvFor(runtime.GOOS, os.Environ(), port, settings)
}

// serverEnvFor is serverEnv for goos and environ, so a test can ask for
// Windows' rules on any system. On Windows an environment's keys match
// whatever their case: the inherited one is usually Path, and a lookup for
// PATH in a case-sensitive map misses it, so the child would get only the
// tree's folders and lose the inherited PATH (C:\Windows among it), which
// tesseract and GUFI's programs are found by.
func (s *Supervisor) serverEnvFor(goos string, environ []string, port int, settings map[string]string) []string {
	env := newEnvList(goos, environ)
	env.unset("KB_ROOT")
	env.set("INDEX_BASE", filepath.Join(s.DataDir, "index"))
	env.set("NODE_ENV", "production")
	env.setDefault("AI_ENABLED", "0")
	// The payload's own GUFI, tesseract and modules, as the run script gives
	// them (a Windows tree has no run script; the shell stands in for it).
	if s.Tree != "" {
		tree := s.Tree
		if dirExists(filepath.Join(tree, "gufi", "bin")) {
			env.setDefault("STUDIO_GUFI_PREFIX", filepath.Join(tree, "gufi"))
			env.setDefault("GUFI_BIN", filepath.Join(tree, "gufi", "bin"))
		}
		if dirExists(filepath.Join(tree, "ocr", "share", "tessdata")) {
			env.setDefault("TESSDATA_PREFIX", filepath.Join(tree, "ocr", "share", "tessdata"))
		}
		if fileExists(filepath.Join(tree, "app", "occt", "occt-import-js.wasm")) {
			env.setDefault("STUDIO_OCCT_WASM", filepath.Join(tree, "app", "occt", "occt-import-js.wasm"))
		}
		var front []string
		if s.realNode() {
			front = append(front, filepath.Dir(s.Node))
		}
		front = append(front, filepath.Join(tree, "ocr", "bin"), filepath.Join(tree, "gufi", "bin"))
		path, _ := env.get("PATH")
		env.set("PATH", strings.Join(front, string(os.PathListSeparator))+
			string(os.PathListSeparator)+path)
	}
	// studio.env on top, in a fixed order so the child's environment is the
	// same from one start to the next.
	keys := make([]string, 0, len(settings))
	for k := range settings {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		env.set(k, settings[k])
	}
	// The embedding models ship with the payload; the index refers to them.
	if s.Tree != "" {
		if base, _ := env.get("INDEX_BASE"); base != "" {
			linkModel(filepath.Join(s.Tree, "models", "minilm-l6"), filepath.Join(base, "models", "minilm-l6"))
			linkModel(filepath.Join(s.Tree, "models", "minilm384.gguf"), filepath.Join(base, "models", "minilm384.gguf"))
		}
	}
	if kb, _ := env.get("KB_ROOT"); kb == "" {
		env.set("KB_ROOT", s.KBRoot)
		_ = os.MkdirAll(s.KBRoot, 0o755)
	} else if _, set := env.get("KB_STARTER_DIRS"); !set {
		// A folder the person chose holds their own material.
		env.set("KB_STARTER_DIRS", "")
	}
	// Not settings: loopback only, the restart and settings-file contract.
	env.set("PORT", strconv.Itoa(port))
	env.set("HOST", "127.0.0.1")
	env.set("STUDIO_CONFIG_FILE", filepath.Join(s.DataDir, "studio.env"))
	env.set("STUDIO_RESTARTABLE", "1")
	env.set("STUDIO_DATA_DIR", s.DataDir)
	return env.list()
}

// realNode reports whether the payload has a Node to run behind the Go
// server: a Go-only tree has node/PLACEHOLDER and no server/dist/main.js.
func (s *Supervisor) realNode() bool {
	if s.Node == "" || s.Script == "" {
		return false
	}
	// A checkout's node and script are given by the environment and the
	// checkout, as before.
	if s.Tree == "" {
		return true
	}
	if fileExists(filepath.Join(s.Tree, "node", "PLACEHOLDER")) {
		return false
	}
	return fileExists(s.Node) && fileExists(s.Script)
}

// dirExists and linkModel stand in for the run script's mkdir and ln.
func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// linkModel points the index's models at the payload's copy, when the index
// has none there yet (an existing folder or link is left alone).
func linkModel(src, dst string) {
	if _, err := os.Stat(src); err != nil {
		return
	}
	if _, err := os.Lstat(dst); err == nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return
	}
	if err := os.Symlink(src, dst); err != nil && runtime.GOOS == "windows" {
		if st, err := os.Stat(src); err == nil && st.IsDir() {
			_ = exec.Command("cmd", "/c", "mklink", "/J", dst, src).Run()
		}
	}
}

// readSettings reads studio.env: KEY='value' lines, single-quoted as
// server/src/lifecycle.ts writes them.
func readSettings(file string) map[string]string {
	out := map[string]string{}
	f, err := os.Open(file)
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if !ok || k == "" || strings.HasPrefix(k, "#") {
			continue
		}
		if strings.HasPrefix(v, "'") && strings.HasSuffix(v, "'") && len(v) >= 2 {
			v = strings.ReplaceAll(v[1:len(v)-1], `'\''`, "'")
		}
		out[k] = v
	}
	return out
}

// waitForServer polls GET /api/version until it answers 200, the server
// exits, or the context ends. A request is bound to the context, so the
// deadline ends the wait even while one is in flight, and healthTimeout gives
// a first answer that a slow machine delays time to arrive instead of
// abandoning it.
func waitForServer(ctx context.Context, port int, exited <-chan struct{}) error {
	url := fmt.Sprintf("http://127.0.0.1:%d/api/version", port)
	client := &http.Client{Timeout: healthTimeout}
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return err
		}
		if res, err := client.Do(req); err == nil {
			res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-exited:
			return errors.New("the server exited before it answered")
		case <-ctx.Done():
			return errors.New("the server did not answer in time")
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func freePort() int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 4180
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func portFree(p int) bool {
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
	if err != nil {
		return false
	}
	l.Close()
	return true
}

// logTail is the last n non-empty lines of a file.
func logTail(file string, n int) string {
	b, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	return lastLines(string(b), n)
}

// lastLines is the last n non-empty lines of s.
func lastLines(s string, n int) string {
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
