package main

// One shell per data folder. The first takes an exclusive lock on
// run/shell.lock and listens on a socket; a second finds the lock taken,
// asks the first over the socket to bring its window forward, and exits.
// The lock goes when the process does, however it ends, so a crash leaves
// nothing to clean up by hand. The socket is in the user's runtime folder
// (or the temporary one), since a socket path is limited to about a
// hundred characters and a data folder's can be longer.
//
// A shell whose window has closed keeps the lock until its process ends,
// after its server and the page's helper processes (seconds). Told so
// (MarkClosing), it answers a later launch "closing" instead of showing a
// window it no longer has, and that launch waits for the lock and opens
// the window itself. Otherwise it answers "shown". A shell of an earlier
// version closes the connection without a word, which a launch takes as
// shown, as before; one that neither answers nor closes it is stuck, and
// the launch says so.
//
// A closing shell writes what it still waits for in run/shell-closing
// (Stage), which a launch that waits for it logs. One that has not ended
// within closingWait is ended by that launch (endShell), which then opens
// its window: the window is gone from the screen as soon as it closes, so
// a stop that hangs would otherwise leave nothing to see or to close.

import (
	"bufio"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
)

// closingWait is how long a launch waits for a shell whose window is
// closing to end: its server's stop and the page's helpers take seconds,
// and a server that does not begin its stop is ended at stopNoStage.
// closingStaged is that wait once the server's stage (stopstage.go) shows
// it stopping, which the shell gives up to stopStaged.
var (
	closingWait   = 10 * time.Second
	closingStaged = 35 * time.Second
)

type instance struct {
	lock    *os.File
	sock    net.Listener
	sockDir string
	pidFile string
	// stageFile is run/shell-closing (Stage).
	stageFile string
	since     time.Time
	// closing: the window is gone and the process is ending (MarkClosing).
	closing atomic.Bool
}

// errStuck: the shell that holds the data folder took the request to show
// its window and neither answered nor ended the connection.
var errStuck = errors.New("ACTIVATE Studio is already open for this data folder but does not answer. Close its window, or end the process named activate-studio, and open it again.")

// errClosing is the launch's answer when the shell that holds the data
// folder had its window closed and did not end within closingWait.
var errClosing = errors.New("ACTIVATE Studio's last window is still closing and has not ended. Open it again in a moment. If it still does not open, end the process named activate-studio, or restart the computer.")

func socketPath(dataDir string) string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = os.TempDir()
	}
	sum := sha256.Sum256([]byte(dataDir))
	return filepath.Join(dir, fmt.Sprintf("activate-studio-%d-%x.sock", os.Getuid(), sum[:6]))
}

// acquireInstance takes the data folder's lock. other is true when another
// shell holds it; that shell was asked to show its window (via show, which
// the first shell runs).
func acquireInstance(dataDir string, show func()) (inst *instance, other bool, err error) {
	runDir := filepath.Join(dataDir, "run")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		return nil, false, err
	}
	f, err := os.OpenFile(filepath.Join(runDir, "shell.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, false, err
	}
	path := socketPath(dataDir)
	if lockFile(f) {
		return firstInstance(f, path, runDir, show)
	}
	// The first one may still be starting and not listening yet, or it may
	// have ended: Windows can take a moment after a process ends to drop
	// the lock it held, and leaves its socket file behind. Whichever comes
	// first, an answer or the lock, decides.
	var last error
	for i := 0; i < 100; i++ {
		c, err := net.DialTimeout("unix", path, time.Second)
		if err == nil {
			switch askShow(c) {
			case answerShown:
				f.Close()
				return nil, true, nil
			case answerNone:
				f.Close()
				if runtime.GOOS != "linux" {
					// macOS and Windows: taken as shown, as before.
					return nil, true, nil
				}
				return nil, false, errStuck
			}
			// Its window has closed: this launch opens once it is gone.
			return waitClosing(f, path, runDir, show)
		}
		last = err
		if lockFile(f) {
			return firstInstance(f, path, runDir, show)
		}
		time.Sleep(100 * time.Millisecond)
	}
	f.Close()
	return nil, false, errors.New("another ACTIVATE Studio window is using this data folder but did not answer: " + last.Error())
}

// What a shell answered a launch that asked it to show its window.
type answer int

const (
	answerShown   answer = iota // it shows its window (or, an earlier version, closed without a word)
	answerClosing               // its window has closed and it is ending
	answerNone                  // nothing within answerWait: it is stuck
)

// answerWait is how long a launch waits for the shell's answer. A shell
// answers before it shows its window, so this is only its own scheduling.
var answerWait = 2 * time.Second

// askShow asks the shell at c to show its window, and closes c.
func askShow(c net.Conn) answer {
	defer c.Close()
	if _, err := c.Write([]byte("show\n")); err != nil {
		return answerShown
	}
	_ = c.SetReadDeadline(time.Now().Add(answerWait))
	line, err := bufio.NewReader(c).ReadString('\n')
	switch {
	case strings.TrimSpace(line) == "closing":
		return answerClosing
	case line == "" && errors.Is(err, os.ErrDeadlineExceeded):
		return answerNone
	}
	return answerShown
}

// waitClosing waits, up to closingWait, for a shell whose window has closed
// to end, and then becomes the first. Another launch waiting with it (a
// double click) may take the lock first: once the shell there answers that
// it shows its window, this launch is done, as when it found one running.
func waitClosing(f *os.File, path, runDir string, show func()) (*instance, bool, error) {
	dataDir, start := filepath.Dir(runDir), time.Now()
	shellLog(dataDir, "a launch waits for the last window's shell to end: "+closingStage(runDir))
	staged := false
	// After noticeAfter, a small window says what it waits for.
	notice := newStopNotice(noticeWindowFor(), func() string {
		s, ok := readStage(stageFile(dataDir), time.Time{})
		return stopWords(stopClosing, s, ok)
	})
	defer notice.close()
	got := false
	gone := func() bool { got = got || lockFile(f); return got }
	opened := func(after string) (*instance, bool, error) {
		notice.close()
		shellLog(dataDir, after)
		return firstInstance(f, path, runDir, show)
	}
	for end := start.Add(closingWait); time.Now().Before(end); notice.wait(100 * time.Millisecond) {
		if !staged {
			if s, ok := readStage(stageFile(dataDir), time.Time{}); ok {
				staged, end = true, start.Add(closingStaged)
				shellLog(dataDir, "its server is stopping, so this launch waits up to "+closingStaged.String()+": it waits for "+stageWords(s))
			}
		}
		if gone() {
			return opened(fmt.Sprintf("the last window's shell ended after %.1f s of waiting; this launch opens the window", time.Since(start).Seconds()))
		}
		if c, err := net.DialTimeout("unix", path, time.Second); err == nil && askShow(c) == answerShown {
			f.Close()
			return nil, true, nil
		}
		if notice.update(gone) {
			return opened(fmt.Sprintf("the last window's shell ended after %.1f s of waiting, as the small window opened; this launch opens the window", time.Since(start).Seconds()))
		}
	}
	// It has not ended: it is ended, and this launch opens the window.
	stage := closingStage(runDir)
	if pid, ok := endShell(runDir); ok {
		shellLog(dataDir, fmt.Sprintf("the last window's shell (PID %d) had not ended after %.0f s of waiting (%s); this launch ended it", pid, time.Since(start).Seconds(), stage))
		for end := time.Now().Add(endedWait); time.Now().Before(end); notice.wait(100 * time.Millisecond) {
			if gone() {
				return opened("this launch opens the window")
			}
		}
	}
	shellLog(dataDir, fmt.Sprintf("the last window's shell had not ended after %.0f s of waiting (%s); this launch gives up", time.Since(start).Seconds(), stage))
	f.Close()
	return nil, false, errClosing
}

// noticeWindowFor is the small window a waiting launch shows; tests put
// their own in its place.
var noticeWindowFor = newNoticeWindow

// endedWait is how long a launch waits for the lock of a shell it ended.
var endedWait = 5 * time.Second

// firstInstance listens on the socket for later launches, holding the lock f.
// Without the socket (Windows before 10 version 1803, and Windows Server 2016,
// have no Unix-domain sockets) the lock still keeps this the one shell; a
// second launch then reports that this one did not answer.
func firstInstance(f *os.File, path, runDir string, show func()) (*instance, bool, error) {
	i := &instance{lock: f, pidFile: filepath.Join(runDir, "shell.pid"), stageFile: filepath.Join(runDir, "shell-closing")}
	_ = os.WriteFile(i.pidFile, []byte(fmt.Sprintf("%d\n", os.Getpid())), 0o644)
	_ = os.Remove(path)
	l, err := net.Listen("unix", path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "the shell could not listen on %s (%v); a second launch cannot bring this window forward\n", path, err)
		return i, false, nil
	}
	_ = os.Chmod(path, 0o600)
	i.sock, i.sockDir = l, path
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				line, _ := bufio.NewReader(c).ReadString('\n')
				if strings.TrimSpace(line) != "show" {
					return
				}
				if i.closing.Load() {
					_, _ = c.Write([]byte("closing\n"))
					return
				}
				_, _ = c.Write([]byte("shown\n"))
				show()
			}()
		}
	}()
	return i, false, nil
}

// MarkClosing: the window is gone and this process is ending, so a later
// launch is told to wait for it rather than that its window was shown.
func (i *instance) MarkClosing() {
	if i != nil {
		i.closing.Store(true)
	}
}

// Stage records, for a launch that waits for this closing shell, what it
// still waits for.
func (i *instance) Stage(what string) {
	if i == nil || i.stageFile == "" {
		return
	}
	if i.since.IsZero() {
		i.since = time.Now()
	}
	tmp := i.stageFile + ".tmp"
	if os.WriteFile(tmp, []byte(fmt.Sprintf("%s\n%d\n", what, i.since.UnixMilli())), 0o644) == nil {
		_ = os.Rename(tmp, i.stageFile)
	}
}

// closingStage is what the closing shell in runDir last said it waits
// for, and for how long it has been closing.
func closingStage(runDir string) string {
	b, err := os.ReadFile(filepath.Join(runDir, "shell-closing"))
	what, ms, _ := strings.Cut(strings.TrimSpace(string(b)), "\n")
	if err != nil || what == "" {
		return "it did not say what it waits for"
	}
	var since int64
	if _, err := fmt.Sscan(ms, &since); err == nil && since > 0 {
		return fmt.Sprintf("it waits for %s, closing for %.1f s", what, time.Since(time.UnixMilli(since)).Seconds())
	}
	return "it waits for " + what
}

// Release drops the lock, the socket and the pid file.
func (i *instance) Release() {
	if i == nil || i.lock == nil {
		return
	}
	if i.sock != nil {
		_ = i.sock.Close()
		_ = os.Remove(i.sockDir)
	}
	_ = os.Remove(i.pidFile)
	if i.stageFile != "" {
		_ = os.Remove(i.stageFile)
	}
	_ = i.lock.Close()
	i.lock = nil
}
