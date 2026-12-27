package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestHelperPipeServer is the real server the stdin tests run as a process.
// With STUDIO_TEST_PIPE_CHILD=1 it first starts a long-lived child that has
// the same stdin, as a program the server starts could: a copy of the pipe's
// read end must not keep the server from seeing the pipe's end.
func TestHelperPipeServer(t *testing.T) {
	if os.Getenv("STUDIO_TEST_PIPE_SERVER") != "1" {
		t.Skip("run by the stdin tests")
	}
	if os.Getenv("STUDIO_TEST_PIPE_CHILD") == "1" {
		self, _ := os.Executable()
		c := exec.Command(self, "-test.run=^TestHelperPipeSleeper$")
		c.Env = append(os.Environ(), "STUDIO_TEST_PIPE_SLEEPER=1")
		c.Stdin = os.Stdin
		if err := c.Start(); err == nil {
			_ = os.WriteFile(os.Getenv("STUDIO_TEST_PIPE_CHILD_PID"), []byte(strconv.Itoa(c.Process.Pid)), 0o644)
		}
	}
	os.Exit(run())
}

// TestHelperPipeSleeper is that child: it lives for a minute.
func TestHelperPipeSleeper(t *testing.T) {
	if os.Getenv("STUDIO_TEST_PIPE_SLEEPER") != "1" {
		t.Skip("started by TestHelperPipeServer")
	}
	time.Sleep(time.Minute)
	os.Exit(0)
}

// pipeServer is one real server for the stdin tests.
type pipeServer struct {
	cmd   *exec.Cmd
	port  int
	log   string
	ended chan struct{}
}

// startPipeServer starts the real server with extra in its environment and
// stdin as the test gives it (nil: the null device), in a home and data
// folder of its own.
func startPipeServer(t *testing.T, dir string, extra []string, stdin func(*exec.Cmd)) *pipeServer {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"kb", "web", "home", "data/index", "data/run", "tmp"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(dir, "web", "index.html"), []byte("<html></html>"), 0o644)
	port := pipeTestPort(t)
	home := filepath.Join(dir, "home")
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "USERPROFILE=" + home, "APPDATA=" + home, "LOCALAPPDATA=" + home,
		"TEMP=" + filepath.Join(dir, "tmp"), "TMP=" + filepath.Join(dir, "tmp"), "STUDIO_TEST_PIPE_SERVER=1",
		"KB_ROOT=" + filepath.Join(dir, "kb"), "INDEX_BASE=" + filepath.Join(dir, "data", "index"), "GUFI_BIN=" + filepath.Join(dir, "no-gufi"),
		"STUDIO_NODE=off", "HOST=127.0.0.1", "PORT=" + strconv.Itoa(port), "STUDIO_WEB_DIST=" + filepath.Join(dir, "web"),
		"STUDIO_UPDATE_URL=http://127.0.0.1:1", "AI_ENABLED=0"}
	// Windows: what its network and process calls need from the system.
	for _, k := range []string{"SystemRoot", "SYSTEMROOT", "windir", "ComSpec", "PATHEXT"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	cmd := exec.Command(self, "-test.run=^TestHelperPipeServer$")
	cmd.Env = append(env, extra...)
	logPath := filepath.Join(dir, "server.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { logFile.Close() })
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if stdin != nil {
		stdin(cmd)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	s := &pipeServer{cmd: cmd, port: port, log: logPath, ended: make(chan struct{})}
	go func() { cmd.Wait(); close(s.ended) }()
	t.Cleanup(func() {
		select {
		case <-s.ended:
		default:
			cmd.Process.Kill()
			<-s.ended
		}
	})
	for end := time.Now().Add(60 * time.Second); !s.answers(); time.Sleep(100 * time.Millisecond) {
		select {
		case <-s.ended:
			b, _ := os.ReadFile(logPath)
			t.Fatalf("the server ended before it answered:\n%s", b)
		default:
		}
		if time.Now().After(end) {
			t.Fatal("the server did not answer in 60 s")
		}
	}
	return s
}

func (s *pipeServer) answers() bool {
	r, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/version", s.port))
	if err != nil {
		return false
	}
	r.Body.Close()
	return true
}

func (s *pipeServer) logText() string { b, _ := os.ReadFile(s.log); return string(b) }

// The real server given a pipe as stdin and STUDIO_STOP_ON_STDIN=1: the
// pipe's end stops it the way SIGTERM does (the stage it writes at the
// start of Drain, then an empty one), and it exits 0. A long-lived child
// holding a copy of the read end does not keep it running.
func TestTheServerStopsWhenItsStdinEnds(t *testing.T) {
	dir := t.TempDir()
	stage := filepath.Join(dir, "data", "run", "server-stopping.json")
	childPID := filepath.Join(dir, "child.pid")
	var w io.WriteCloser
	s := startPipeServer(t, dir, []string{"STUDIO_STOP_ON_STDIN=1", "STUDIO_STOP_STAGE=" + stage,
		"STUDIO_TEST_PIPE_CHILD=1", "STUDIO_TEST_PIPE_CHILD_PID=" + childPID}, func(c *exec.Cmd) {
		var err error
		if w, err = c.StdinPipe(); err != nil {
			t.Fatal(err)
		}
	})
	var pid int
	for end := time.Now().Add(10 * time.Second); pid == 0 && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		b, _ := os.ReadFile(childPID)
		pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
	}
	if pid == 0 {
		t.Fatal("the server's child did not start")
	}
	if p, err := os.FindProcess(pid); err == nil {
		t.Cleanup(func() { p.Kill() })
	}
	// Still running a moment later: an open pipe is not an end.
	time.Sleep(time.Second)
	if !s.answers() {
		t.Fatal("the server stopped with its stdin still open")
	}
	closed := time.Now()
	w.Close()
	select {
	case <-s.ended:
	case <-time.After(20 * time.Second):
		t.Fatalf("the server did not stop in 20 s after its stdin ended:\n%s", s.logText())
	}
	took := time.Since(closed)
	if code := s.cmd.ProcessState.ExitCode(); code != 0 {
		t.Fatalf("exit %d, want 0:\n%s", code, s.logText())
	}
	if !strings.Contains(s.logText(), "the shell closed the server's stdin") {
		t.Fatalf("the log does not say why it stopped:\n%s", s.logText())
	}
	b, err := os.ReadFile(stage)
	if err != nil {
		t.Fatalf("no stage: the stop did not go through Drain: %v", err)
	}
	if !strings.Contains(string(b), fmt.Sprintf(`"pid":%d`, s.cmd.Process.Pid)) || !strings.Contains(string(b), `"left":[]`) {
		t.Fatalf("stage %s", b)
	}
	t.Logf("stopped %v after its stdin ended", took.Round(10*time.Millisecond))
}

// A server started by hand, without the variable, keeps running whatever its
// stdin is: the null device, or a pipe closed at once. With the variable but
// a stdin that is not a pipe it keeps running too, and says why.
func TestAServerStartedByHandDoesNotStopWhenItsStdinEnds(t *testing.T) {
	for _, c := range []struct {
		name  string
		extra []string
		pipe  bool
		says  string
	}{
		{name: "null", extra: nil},
		{name: "closed", extra: nil, pipe: true},
		{name: "variable", extra: []string{"STUDIO_STOP_ON_STDIN=1"}, says: "stdin is not a pipe"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var w io.WriteCloser
			s := startPipeServer(t, t.TempDir(), c.extra, func(cmd *exec.Cmd) {
				if c.pipe {
					var err error
					if w, err = cmd.StdinPipe(); err != nil {
						t.Fatal(err)
					}
				}
			})
			if w != nil {
				w.Close()
			}
			time.Sleep(3 * time.Second)
			select {
			case <-s.ended:
				t.Fatalf("the server stopped:\n%s", s.logText())
			default:
			}
			if !s.answers() {
				t.Fatalf("the server does not answer:\n%s", s.logText())
			}
			if strings.Contains(s.logText(), "the shell closed the server's stdin") {
				t.Fatalf("the server began a stop:\n%s", s.logText())
			}
			if c.says != "" && !strings.Contains(s.logText(), c.says) {
				t.Fatalf("the log does not say %q:\n%s", c.says, s.logText())
			}
		})
	}
}

func pipeTestPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}
