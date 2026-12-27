package memlimit

import (
	"bytes"
	"log/slog"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// leftTermWait is how long a program left behind has between TERM and
// KILL.
var leftTermWait = time.Second

// EndLeftIndexWriters ends the index writers of the data folder indexBase
// that a Studio no longer running left behind (leftIndexWriters), where
// own also those of this server that lost their parent: TERM, then KILL
// after leftTermWait, each signal only while the process still started
// when it was read. It says what it ended in one log line, names and
// count, and returns how many. macOS alone: Linux ends them with their
// parent (Pdeathsig), and on Windows the window's job object ends the
// server's whole tree.
func EndLeftIndexWriters(log *slog.Logger, indexBase string, own bool) int {
	procs, err := darwinProcs()
	if err != nil || indexBase == "" {
		return 0
	}
	targets := leftIndexWriters(procs, environ, serverRunning, ownID(), IndexWriterMark(indexBase), own,
		os.Getuid(), os.Getpid(), syscall.Getpgrp())
	if len(targets) == 0 {
		return 0
	}
	signal := func(sig syscall.Signal) []leftTarget {
		var sent []leftTarget
		for _, t := range targets {
			// The pid may be another program's by now.
			if s, gone, err := procStartOf(t.pid); err != nil || gone || s != t.start {
				continue
			}
			pid := t.pid
			if t.group {
				pid = -t.pid
			}
			if syscall.Kill(pid, sig) == nil {
				sent = append(sent, t)
			}
		}
		return sent
	}
	ended := signal(syscall.SIGTERM)
	if len(ended) == 0 {
		return 0
	}
	time.Sleep(leftTermWait)
	signal(syscall.SIGKILL)
	what := "what a Studio that ended left running"
	if own {
		what = "programs of this Studio's that lost their parent"
	}
	log.Info("index: ended "+what, "programs", leftSummary(ended), "count", len(ended))
	return len(ended)
}

// serverRunning is whether the server id names runs: a server whose id or
// process cannot be read counts as running.
func serverRunning(id string) bool {
	pid, start, ok := serverIDParts(id)
	if !ok {
		return true
	}
	s, gone, err := procStartOf(pid)
	if err != nil {
		return true
	}
	return !gone && s == start
}

// procStartOf is pid's start, in microseconds; gone where no process has
// that pid.
func procStartOf(pid int) (start uint64, gone bool, err error) {
	ks, err := unix.SysctlKinfoProcSlice("kern.proc.pid", pid)
	if err != nil {
		return 0, false, err
	}
	if len(ks) == 0 || int(ks[0].Proc.P_pid) != pid {
		return 0, true, nil
	}
	tv := ks[0].Proc.P_starttime
	return uint64(tv.Sec)*1_000_000 + uint64(tv.Usec), false, nil
}

func procStart(pid int) uint64 {
	s, _, _ := procStartOf(pid)
	return s
}

// darwinProcs is the process table.
func darwinProcs() ([]procEntry, error) {
	ks, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, err
	}
	out := make([]procEntry, 0, len(ks))
	for _, k := range ks {
		tv := k.Proc.P_starttime
		name := k.Proc.P_comm[:]
		if i := bytes.IndexByte(name, 0); i >= 0 {
			name = name[:i]
		}
		out = append(out, procEntry{
			pid: int(k.Proc.P_pid), ppid: int(k.Eproc.Ppid), pgid: int(k.Eproc.Pgid), uid: int(k.Eproc.Ucred.Uid),
			start: uint64(tv.Sec)*1_000_000 + uint64(tv.Usec), name: string(name),
			zombie: k.Proc.P_stat == 5, // SZOMB
		})
	}
	return out, nil
}

// environ is pid's environment, as kern.procargs2 gives it for a process
// of this account.
func environ(pid int) map[string]string {
	b, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return nil
	}
	return parseProcArgs(b)
}

// SelfRSS is 0 here: workers take new files without looking at memory,
// as the Governor, which needs the process tree, runs on Linux alone.
func SelfRSS() uint64 { return 0 }

// Snapshot is not read here.
func Snapshot(root int) (self uint64, below []Proc, ok bool) { return 0, nil, false }

func cmdline(pid int) []string { return nil }
