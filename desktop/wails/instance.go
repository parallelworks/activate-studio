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
// and stopping a server has limits of its own well inside this.
var closingWait = 30 * time.Second

type instance struct {
	lock    *os.File
	sock    net.Listener
	sockDir string
	pidFile string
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
	for end := time.Now().Add(closingWait); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if lockFile(f) {
			return firstInstance(f, path, runDir, show)
		}
		if c, err := net.DialTimeout("unix", path, time.Second); err == nil && askShow(c) == answerShown {
			f.Close()
			return nil, true, nil
		}
	}
	f.Close()
	return nil, false, errClosing
}

// firstInstance listens on the socket for later launches, holding the lock f.
// Without the socket (Windows before 10 version 1803, and Windows Server 2016,
// have no Unix-domain sockets) the lock still keeps this the one shell; a
// second launch then reports that this one did not answer.
func firstInstance(f *os.File, path, runDir string, show func()) (*instance, bool, error) {
	i := &instance{lock: f, pidFile: filepath.Join(runDir, "shell.pid")}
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
	_ = i.lock.Close()
	i.lock = nil
}
