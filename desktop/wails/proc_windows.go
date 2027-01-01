package main

// The server runs in a Job Object that kills every process in it when the
// job's last handle closes. The Supervisor's process holds that handle (the
// background server, bghost.go, or a window running its own server), so the
// server and everything it started end when it is stopped, and also when
// that process dies without stopping it. The server is created suspended,
// put in the job, then resumed, so not even its first child can start
// outside the job.
//
// The stop is the end of a pipe: the server's stdin is the read end, with
// STUDIO_STOP_ON_STDIN=1, and the shell closes its write end to stop it. The
// server drains as it does on SIGTERM elsewhere and writes its stage, and the
// shell waits for it as on Linux and macOS (waitStopped), then ends the job.
// The pipe is made with handles no process inherits: a copy of the write end
// in another program (WebView2's processes, a terminal started from the
// Studio, anything started with inheritance on and no handle list) would keep
// the pipe open, and the stop would never come. Go's exec gives the server a
// copy of the read end, and only the server.

import (
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// stopOnStdinEnv tells the server to stop when its stdin ends
// (server-go/cmd/studio-server, stopstdin.go).
const stopOnStdinEnv = "STUDIO_STOP_ON_STDIN"

type serverProcess struct {
	cmd  *exec.Cmd
	job  windows.Handle
	done chan struct{}
	// stdin is the pipe's write end; closing it is the stop.
	stdin     *os.File
	closeOnce sync.Once
	// stage is the file the server says its stop in (stopstage.go), and
	// since when the process was started.
	stage string
	since time.Time
}

// stopPipe is a pipe whose two handles no process inherits.
func stopPipe() (r, w *os.File, err error) {
	var rh, wh windows.Handle
	if err := windows.CreatePipe(&rh, &wh, nil, 0); err != nil {
		return nil, nil, fmt.Errorf("CreatePipe: %w", err)
	}
	return os.NewFile(uintptr(rh), "|0"), os.NewFile(uintptr(wh), "|1"), nil
}

// inherited: a process started with inheritance on would get a copy of h.
func inherited(h windows.Handle) bool {
	var flags uint32
	r, _, _ := procGetHandleInformation.Call(uintptr(h), uintptr(unsafe.Pointer(&flags)))
	return r == 0 || flags&windows.HANDLE_FLAG_INHERIT != 0
}

var procGetHandleInformation = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetHandleInformation")

func startServerProcess(cmd *exec.Cmd, stage string) (*serverProcess, error) {
	r, w, err := stopPipe()
	if err != nil {
		return nil, err
	}
	if inherited(windows.Handle(w.Fd())) {
		r.Close()
		w.Close()
		return nil, fmt.Errorf("the stop pipe's write end would be inherited")
	}
	cmd.Stdin = r
	if cmd.Env == nil {
		cmd.Env = os.Environ()
	}
	cmd.Env = append(envWithout(cmd.Env, stopOnStdinEnv), stopOnStdinEnv+"=1")
	p, err := startInJob(cmd)
	// The server has its copy of the read end now; this one would only
	// keep the pipe from breaking if the server died.
	r.Close()
	if err != nil {
		w.Close()
		return nil, err
	}
	p.stdin, p.stage = w, stage
	return p, nil
}

func startInJob(cmd *exec.Cmd) (*serverProcess, error) {
	since := time.Now()
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("CreateJobObject: %w", err)
	}
	// BREAKAWAY_OK: the updater's helper asks to leave the job, so it
	// outlives the window that holds it; nothing else does.
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK,
		},
	}
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return nil, fmt.Errorf("SetInformationJobObject: %w", err)
	}
	// No console window for node.exe (the shell is a GUI program), and
	// suspended until it is in the job.
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_SUSPENDED,
	}
	if err := cmd.Start(); err != nil {
		windows.CloseHandle(job)
		return nil, err
	}
	p := &serverProcess{cmd: cmd, job: job, done: make(chan struct{}), since: since}
	pid := uint32(cmd.Process.Pid)
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, pid)
	if err == nil {
		err = windows.AssignProcessToJobObject(job, h)
		windows.CloseHandle(h)
	}
	if err != nil {
		_ = cmd.Process.Kill()
		windows.CloseHandle(job)
		return nil, fmt.Errorf("AssignProcessToJobObject: %w", err)
	}
	if err := resumeProcess(pid); err != nil {
		_ = cmd.Process.Kill()
		windows.CloseHandle(job)
		return nil, err
	}
	return p, nil
}

// resumeProcess resumes the threads of a process created suspended (Go's
// exec does not hand back the main thread's handle).
func resumeProcess(pid uint32) error {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return fmt.Errorf("CreateToolhelp32Snapshot: %w", err)
	}
	defer windows.CloseHandle(snap)
	var te windows.ThreadEntry32
	te.Size = uint32(unsafe.Sizeof(te))
	resumed := 0
	for err = windows.Thread32First(snap, &te); err == nil; err = windows.Thread32Next(snap, &te) {
		if te.OwnerProcessID != pid {
			continue
		}
		th, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, te.ThreadID)
		if err != nil {
			continue
		}
		if _, err := windows.ResumeThread(th); err == nil {
			resumed++
		}
		windows.CloseHandle(th)
	}
	if resumed == 0 {
		return fmt.Errorf("could not resume the server (pid %d)", pid)
	}
	return nil
}

func (p *serverProcess) exited() { close(p.done) }

// stop closes the pipe (the server drains and stops), then ends what is
// left: after stopNoStage where the server wrote no stage by then, else
// after stopStaged (waitStopped), as on Linux and macOS.
func (p *serverProcess) stop() {
	term := time.Now()
	p.closeStdin()
	waitStopped(p.done, p.stage, p.since, term)
	p.killTree()
}

func (p *serverProcess) closeStdin() {
	p.closeOnce.Do(func() {
		if p.stdin != nil {
			p.stdin.Close()
		}
	})
}

func (p *serverProcess) killTree() { _ = windows.TerminateJobObject(p.job, 1) }

func (p *serverProcess) close() {
	p.closeStdin()
	if p.job != 0 {
		windows.CloseHandle(p.job)
		p.job = 0
	}
}

// The Job Object does what the Linux guard does.
func maybeRunGuard() bool { return false }
