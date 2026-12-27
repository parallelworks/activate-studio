//go:build linux

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// WebKitGTK runs the page in helper processes (WebKitWebProcess,
// WebKitNetworkProcess, WebKitGPUProcess), children of the shell, which end
// on their own once the window is gone. reapWebKit waits for them, up to
// wait, then sends TERM and after a second KILL to any left, so the shell
// exits only after they have: an update or a reinstall started right after
// the window closes does not find them still running from the old copy.
func reapWebKit(wait time.Duration) {
	end := time.Now().Add(wait)
	for time.Now().Before(end) {
		if len(webKitChildren(os.Getpid())) == 0 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		left := webKitChildren(os.Getpid())
		if len(left) == 0 {
			return
		}
		for _, pid := range left {
			_ = syscall.Kill(pid, sig)
		}
		for i := 0; i < 10 && len(webKitChildren(os.Getpid())) > 0; i++ {
			time.Sleep(100 * time.Millisecond)
		}
	}
}

// pageGrace is how long the network process gets, after the page's own
// process has ended, to take what that process sent it last.
var pageGrace = 200 * time.Millisecond

// networkWait is how long the network process gets to finish its writes
// and end on its own once its connection to the shell is closed, before
// it is sent TERM; on a slow disk the writes take longer.
var networkWait = 5 * time.Second

// endWebKit ends the page's helper processes once the window is gone, in
// place of waiting for them to end on their own, which they do not while
// the shell runs. The page's own process and the GPU process are sent
// TERM at once. The network process writes the page's localStorage and
// cookies a moment after the page sets them, and TERM would end it
// without that, so its connection to the shell is closed instead
// (closeConnectionTo): it finishes the writes and ends, as when the shell
// itself ends. TERM, then KILL, only after networkWait. It runs beside the
// server's stop (App.shutdown) and says what happened, for the log.
func endWebKit() string {
	me := os.Getpid()
	endAll(webKitProcs(me, false))
	net := webKitProcs(me, true)
	if len(net) == 0 {
		return "WebKit's processes ended"
	}
	time.Sleep(pageGrace)
	start := time.Now()
	closed := 0
	var why error
	for _, pid := range net {
		n, err := closeConnectionTo(pid)
		closed += n
		if err != nil {
			why = err
		}
	}
	if closed == 0 {
		// Nothing to close it by: it is sent TERM after networkWait as before.
		msg := "the network process's connection was not found"
		if why != nil {
			msg += " (" + why.Error() + ")"
		}
		waitGone(net, networkWait)
		endAll(net)
		return msg + "; it was sent TERM"
	}
	if waitGone(net, networkWait) {
		return fmt.Sprintf("the network process finished its writes and ended %d ms after its connection was closed", time.Since(start).Milliseconds())
	}
	endAll(net)
	return fmt.Sprintf("the network process had not ended %.0f s after its connection was closed; it was sent TERM", networkWait.Seconds())
}

// waitGone waits up to d for pids to end, and says whether they did.
func waitGone(pids []int, d time.Duration) bool {
	for end := time.Now().Add(d); anyAlive(pids); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			return false
		}
	}
	return true
}

// endAll sends TERM to pids, and KILL to those left after a second.
func endAll(pids []int) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		var left []int
		for _, pid := range pids {
			if procLive(pid) {
				_ = syscall.Kill(pid, sig)
				left = append(left, pid)
			}
		}
		pids = left
		for i := 0; i < 20 && anyAlive(pids); i++ {
			time.Sleep(50 * time.Millisecond)
		}
	}
}

func anyAlive(pids []int) bool {
	for _, p := range pids {
		if procLive(p) {
			return true
		}
	}
	return false
}

// procLive: pid runs and is not a zombie.
func procLive(pid int) bool {
	_, _, state, _, ok := readStat("/proc/" + strconv.Itoa(pid) + "/stat")
	return ok && state != "Z"
}

// webKitChildren are the live processes whose parent is ppid and whose name
// starts with WebKit.
func webKitChildren(ppid int) []int {
	return webKitWhere(ppid, func(string) bool { return true })
}

// webKitProcs are ppid's live WebKit children: the network process
// (WebKitNetworkProcess) when network is true, the others when false.
func webKitProcs(ppid int, network bool) []int {
	return webKitWhere(ppid, func(comm string) bool { return strings.HasPrefix(comm, "WebKitNetwork") == network })
}

func webKitWhere(ppid int, keep func(comm string) bool) []int {
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	var out []int
	for _, st := range stats {
		pid, comm, state, parent, ok := readStat(st)
		if ok && parent == ppid && state != "Z" && strings.HasPrefix(comm, "WebKit") && keep(comm) {
			out = append(out, pid)
		}
	}
	return out
}

// readStat reads /proc/PID/stat: pid (comm) state ppid ...; comm may hold
// spaces and parentheses, so it ends at the last ")".
func readStat(path string) (pid int, comm, state string, ppid int, ok bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	s := string(b)
	open, close := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if open < 0 || close < open {
		return
	}
	pid, err = strconv.Atoi(strings.TrimSpace(s[:open]))
	if err != nil {
		return
	}
	comm = s[open+1 : close]
	f := strings.Fields(s[close+1:])
	if len(f) < 2 {
		return
	}
	state = f[0]
	ppid, err = strconv.Atoi(f[1])
	return pid, comm, state, ppid, err == nil
}
