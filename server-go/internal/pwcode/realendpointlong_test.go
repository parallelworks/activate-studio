//go:build !windows

package pwcode_test

import (
	"context"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// TestRealEndpointDaemonLongFolder starts the endpoint daemon with a real pw
// (PIKO_REAL_PW, or PIKO_REAL_PLATFORM to install one) for a Studio whose
// folder and home both have too long a path for its socket: it starts
// through the short link, and the Studio's own client reads its session
// list. It then measures, on this system, the longest socket path a
// program binds and the longest XDG_STATE_HOME pw's daemon starts with,
// and holds the Studio's bound to them. No sign-in is used or made; on
// Linux, run it in a network of its own.
func TestRealEndpointDaemonLongFolder(t *testing.T) {
	pw := os.Getenv("PIKO_REAL_PW")
	if host := os.Getenv("PIKO_REAL_PLATFORM"); pw == "" && host != "" {
		pw = installReal(t, host)
	}
	if pw == "" {
		t.Skip("neither PIKO_REAL_PW nor PIKO_REAL_PLATFORM is set")
	}
	out, _ := exec.Command(pw, "--version").CombinedOutput()
	t.Logf("pw: %s", strings.TrimSpace(string(out)))
	base, err := os.MkdirTemp("/tmp", "pl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		filepath.Walk(base, func(p string, fi os.FileInfo, err error) error {
			if err == nil && fi.IsDir() {
				os.Chmod(p, 0o700)
			}
			return nil
		})
		os.RemoveAll(base)
	})
	// A home as a site with long account names has, and the Studio's
	// folder in it.
	home := filepath.Join(base, "home", "jonathan.alexander.smith-the-third@research.example.org")
	ix := filepath.Join(home, ".local", "share", "activate-studio", "index")
	os.MkdirAll(ix, 0o700)
	t.Setenv("HOME", home)
	env := map[string]string{"STUDIO_PIKO_SETUP": "on", "PW_CLI": pw, "HOME": home, "PATH": "/usr/bin:/bin", "LANG": "C.UTF-8"}
	s := pwcode.New(platform.New(platform.Options{IndexBase: ix, Home: home,
		LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }}))
	if !s.EndpointsOn() {
		t.Skip("no endpoint daemon on this system")
	}
	max := pwcode.MaxOwnState()
	state := filepath.Join(ix, "piko", "endpoint")
	t.Logf("host key %q: a state folder may have %d characters; the Studio's is %d, the home's %d", pwcode.HostKey(), max, len(state), len(filepath.Join(home, ".pw-studio", "e01234567")))
	if len(state) <= max {
		t.Fatalf("the Studio's folder fits (%d of %d): not the case tried", len(state), max)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	st, err := s.EnsureEndpoint(ctx)
	if err != nil {
		t.Fatalf("the daemon: %v", err)
	}
	t.Cleanup(func() { s.Endpoint().Call(context.Background(), http.MethodPost, "/v1/shutdown", nil, 10*time.Second) })
	link := linkOf(t, filepath.Join(state, "pw"))
	t.Cleanup(func() { os.Remove(link) })
	t.Logf("started: pid %d, through %s (%d characters) to %s", int(jsonNum(st, "pid")), link, len(link), state)
	list, err := pwcode.ListSessions(ctx, s.Endpoint())
	if err != nil {
		t.Fatalf("the Studio's client read no session list: %v", err)
	}
	t.Logf("the session list through the link: %v", list)
	if _, err := os.Stat(filepath.Join(state, "pw")); err != nil {
		t.Errorf("its state is not in the Studio's folder: %v", err)
	}

	// The limits on this system.
	bind := longestBind(t, base)
	sock := len("/pw/code-" + pwcode.HostKey() + ".sock")
	start := longestStart(t, pw, base, home)
	t.Logf("this system binds a socket path of %d bytes at most; pw's daemon starts with an XDG_STATE_HOME of %d at most (a socket path of %d); the Studio allows %d (%d)", bind, start, start+sock, max, max+sock)
	if max > start {
		t.Errorf("the Studio allows a state folder of %d, and pw starts with %d at most", max, start)
	}
}

// linkOf is the short link to the state folder the daemon was started
// through: the XDG_STATE_HOME its pw folder is reached by.
func linkOf(t *testing.T, pwDir string) string {
	t.Helper()
	dirs, _ := filepath.Glob(filepath.Join("/tmp", "pws-*", "e*"))
	for _, d := range dirs {
		if to, err := filepath.EvalSymlinks(filepath.Join(d, "pw")); err == nil {
			if want, _ := filepath.EvalSymlinks(pwDir); to == want {
				return d
			}
		}
	}
	t.Fatalf("no short link leads to %s", pwDir)
	return ""
}

// longestBind is the longest socket path this system binds.
func longestBind(t *testing.T, base string) int {
	dir := filepath.Join(base, "b")
	os.MkdirAll(dir, 0o700)
	best := 0
	for n := len(dir) + 2; n <= 120; n++ {
		p := filepath.Join(dir, strings.Repeat("s", n-len(dir)-1))
		l, err := net.Listen("unix", p)
		if err != nil {
			break
		}
		l.Close()
		os.Remove(p)
		best = n
	}
	return best
}

// longestStart is the longest XDG_STATE_HOME pw's daemon starts with here,
// each one it started stopped again.
func longestStart(t *testing.T, pw, base, home string) int {
	ns := filepath.Join(base, "ns")
	os.Mkdir(ns, 0o500)
	try := func(n int) bool {
		d := filepath.Join(base, "x")
		d += strings.Repeat("x", max(0, n-len(d)))
		os.MkdirAll(d, 0o700)
		env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "LANG=C.UTF-8", "XDG_STATE_HOME=" + d, "PW_CREDENTIALS_DIR=" + ns}
		c := exec.Command(pw, "code", "daemon", "start")
		c.Env = env
		out, _ := c.CombinedOutput()
		ok := strings.Contains(string(out), "Daemon started")
		if ok {
			stop := exec.Command(pw, "code", "daemon", "stop")
			stop.Env = env
			stop.Run()
		}
		os.RemoveAll(d)
		return ok
	}
	lo, hi := len(base)+2, 120
	if !try(lo) {
		t.Fatalf("pw's daemon does not start with an XDG_STATE_HOME of %d", lo)
	}
	for hi-lo > 1 {
		if m := (lo + hi) / 2; try(m) {
			lo = m
		} else {
			hi = m
		}
	}
	return lo
}
