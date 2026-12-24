package ursa

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/memlimit"
)

const (
	// modelKeyEnv is the variable the dashboard reads the relay's key from;
	// it keeps it from the agents it runs.
	modelKeyEnv = "STUDIO_MODEL_KEY"
	// startWait is how long a dashboard may take to answer.
	startWait = 90 * time.Second
	// keyLife is how long a dashboard runs before one that has no turn is
	// started again with a new key, well inside the key's own life.
	keyLife = 10 * 24 * time.Hour
)

// service runs the Studio's own dashboard.
type service struct {
	dir      string
	modelKey func() (string, error)
	log      *slog.Logger

	// starting is held while one starts, so that two chats start one.
	starting sync.Mutex
	mu       sync.Mutex
	run      *running
}

// running is a dashboard as it runs.
type running struct {
	bin   string
	c     *client
	cmd   *exec.Cmd
	since time.Time
	// gone is closed once it has ended.
	gone chan struct{}
}

func newService(dir string, modelKey func() (string, error), log *slog.Logger) *service {
	return &service{dir: dir, modelKey: modelKey, log: log}
}

func newClient(base, bearer string) *client {
	return &client{base: strings.TrimRight(base, "/"), bearer: bearer, http: &http.Client{
		// Straight to it: a proxy in the environment is for the network.
		Transport: &http.Transport{Proxy: nil, MaxIdleConnsPerHost: 4},
	}}
}

// IsCommand says whether a setting names an ursa-dashboard command, the
// one program the Studio runs for URSA.
func IsCommand(set string) bool {
	base := set[strings.LastIndexAny(set, `/\`)+1:]
	return base == "ursa-dashboard" || strings.EqualFold(base, "ursa-dashboard.exe")
}

// find is the ursa-dashboard command: the one set, else the one on the
// PATH, else the one in the installs people make of a Python program. why
// says what to do where there is none.
func find(set string) (bin, why string) {
	if set != "" {
		if !IsCommand(set) {
			return "", "URSA's command is ursa-dashboard, and Settings, Feature previews names another program."
		}
		p := set
		if rest, ok := strings.CutPrefix(p, "~/"); ok {
			if home, err := os.UserHomeDir(); err == nil {
				p = filepath.Join(home, rest)
			}
		}
		if got, err := exec.LookPath(p); err == nil {
			return got, ""
		}
		return "", "URSA is not at " + set + ", which Settings, Feature previews names."
	}
	name := "ursa-dashboard"
	if got, err := exec.LookPath(name); err == nil {
		return got, ""
	}
	if home, err := os.UserHomeDir(); err == nil {
		sub := "bin"
		if runtime.GOOS == "windows" {
			sub, name = "Scripts", name+".exe"
		}
		for _, dir := range []string{
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".ursa", "venv", sub),
			filepath.Join(home, "ursa", "venv", sub),
			filepath.Join(home, "ursa", ".venv", sub),
		} {
			if got, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
				return got, ""
			}
		}
	}
	return "", "URSA is not installed here. Settings, Feature previews says how to install it."
}

// client is the dashboard's, started (or started again) where it is not
// running.
func (s *service) client(ctx context.Context, bin string) (*client, error) {
	s.starting.Lock()
	defer s.starting.Unlock()
	if r := s.live(); r != nil {
		if r.bin == bin && time.Since(r.since) < keyLife {
			return r.c, nil
		}
		s.stop()
	}
	if err := s.start(ctx, bin); err != nil {
		return nil, err
	}
	if r := s.live(); r != nil {
		return r.c, nil
	}
	return nil, errors.New("URSA's dashboard stopped as it started")
}

// live is the dashboard that runs now, or nil.
func (s *service) live() *running {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.run == nil {
		return nil
	}
	select {
	case <-s.run.gone:
		s.run = nil
		return nil
	default:
		return s.run
	}
}

func (s *service) start(ctx context.Context, bin string) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	// Its sessions hold the token of the Studio's tools.
	if err := os.Chmod(s.dir, 0o700); err != nil {
		return err
	}
	s.stopLeft()
	key, err := s.modelKey()
	if err != nil {
		return err
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	bearer := hex.EncodeToString(b)
	port, err := freePort()
	if err != nil {
		return err
	}
	logFile, err := os.OpenFile(filepath.Join(s.dir, "dashboard.log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer logFile.Close()
	cmd := exec.Command(bin, "--host", "127.0.0.1", "--port", strconv.Itoa(port))
	cmd.Dir = s.dir
	cmd.Env = append(cleanEnv(os.Environ()),
		"URSA_CACHE_HOME="+filepath.Join(s.dir, "cache"),
		"URSA_DASHBOARD_WORKSPACE_ROOT="+filepath.Join(s.dir, "dashboard"),
		// Every request needs the bearer: another account on this computer
		// reaches its loopback too.
		"URSA_DASHBOARD_MODE=remote", "URSA_DASHBOARD_TOKEN="+bearer,
		"URSA_COMMAND_TIMEOUT_SECONDS="+orEnv("URSA_COMMAND_TIMEOUT_SECONDS", "600"),
		// No key ring: one may ask the person to unlock it.
		"PYTHON_KEYRING_BACKEND=keyring.backends.null.Keyring",
		// Its own Python first, with the packages it came with, so that the
		// code its agents write finds one.
		"PATH="+besideIt(bin)+string(os.PathListSeparator)+os.Getenv("PATH"),
		modelKeyEnv+"="+key)
	cmd.Stdout, cmd.Stderr = logFile, logFile
	ownGroup(cmd)
	memlimit.Prepare(cmd, memlimit.Service)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("URSA's dashboard could not start: %w", err)
	}
	memlimit.Mark(cmd.Process.Pid, memlimit.Service)
	r := &running{bin: bin, cmd: cmd, since: time.Now(), gone: make(chan struct{}), c: newClient("http://127.0.0.1:"+strconv.Itoa(port), bearer)}
	_ = os.WriteFile(s.pidFile(), []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
	go func() {
		err := cmd.Wait()
		s.log.Info("URSA's dashboard ended", "err", err)
		close(r.gone)
	}()
	s.mu.Lock()
	s.run = r
	s.mu.Unlock()
	s.log.Info("URSA's dashboard started", "command", bin, "port", port, "pid", cmd.Process.Pid)

	wctx, cancel := context.WithTimeout(ctx, startWait)
	defer cancel()
	for {
		if _, err := r.c.agents(wctx); err == nil {
			return nil
		}
		select {
		case <-r.gone:
			return errors.New("URSA's dashboard did not start: " + s.said())
		case <-wctx.Done():
			s.stop()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("URSA's dashboard did not answer in " + startWait.String())
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// stop ends the dashboard and the agents it runs.
func (s *service) stop() {
	s.mu.Lock()
	r := s.run
	s.run = nil
	s.mu.Unlock()
	if r == nil {
		return
	}
	endGroup(r.cmd.Process.Pid, false)
	select {
	case <-r.gone:
	case <-time.After(5 * time.Second):
	}
	// The agents it ran are in its group.
	endGroup(r.cmd.Process.Pid, true)
	_ = os.Remove(s.pidFile())
}

func (s *service) pidFile() string { return filepath.Join(s.dir, "dashboard.pid") }

// stopLeft ends a dashboard a Studio that was killed left running.
func (s *service) stopLeft() {
	b, err := os.ReadFile(s.pidFile())
	if err != nil {
		return
	}
	_ = os.Remove(s.pidFile())
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid < 2 || !isDashboard(pid) {
		return
	}
	s.log.Info("ending the URSA dashboard an earlier Studio left running", "pid", pid)
	endGroup(pid, false)
	time.Sleep(500 * time.Millisecond)
	endGroup(pid, true)
}

// said is the last line of the dashboard's log.
func (s *service) said() string {
	b, _ := os.ReadFile(filepath.Join(s.dir, "dashboard.log"))
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	if last == "" {
		return "it said nothing"
	}
	if r := []rune(last); len(r) > 300 {
		last = string(r[:300])
	}
	return last
}

// besideIt is the folder of the program a command runs.
func besideIt(bin string) string {
	if p, err := filepath.EvalSymlinks(bin); err == nil {
		bin = p
	}
	return filepath.Dir(bin)
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func orEnv(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

// secretWords mark a variable that holds a secret, which URSA, and the code
// it writes and runs, do without.
var secretWords = []string{"KEY", "TOKEN", "SECRET", "PASSWORD", "PASSWD", "CREDENTIAL", "BEARER"}

// cleanEnv is the Studio's environment without its secrets, and without
// what would point URSA at another configuration.
func cleanEnv(env []string) []string {
	out := make([]string, 0, len(env))
next:
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		up := strings.ToUpper(name)
		for _, w := range secretWords {
			if strings.Contains(up, w) {
				continue next
			}
		}
		// The launcher's settings of this Studio's own Python.
		if strings.HasPrefix(up, "URSA_DASHBOARD_") || up == "PYTHONPATH" || up == "PYTHONHOME" {
			continue
		}
		out = append(out, kv)
	}
	return out
}
