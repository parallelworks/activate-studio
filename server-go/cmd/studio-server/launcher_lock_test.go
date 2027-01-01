//go:build linux

package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestHelperLauncherServer is the stand-in server the launcher test's
// studio-run.sh runs: it answers /api/version on STUDIO_RUN_PORT until it
// is signalled.
func TestHelperLauncherServer(t *testing.T) {
	if os.Getenv("STUDIO_TEST_LAUNCHER_SERVER") != "1" {
		t.Skip("run by TestTheLinuxLauncherLockStaysWithTheLauncher")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:"+os.Getenv("STUDIO_RUN_PORT"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	_ = http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("{}")) }))
}

// The browser mode's launch takes run/launcher.lock so that two launches
// at the same moment start one server. Nothing it starts may keep that
// lock: a pw daemon the server started, left running after --stop, held
// it, and the next --browser waited in flock without end. The browser
// the launch opens is the same: it can stay open for days.
func TestTheLinuxLauncherLockStaysWithTheLauncher(t *testing.T) {
	for _, p := range []string{"flock", "setsid"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip(p + " is not installed")
		}
	}
	launcher, err := os.ReadFile("../../../desktop/linux/activate-studio")
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	tree := filepath.Join(home, "tree")
	data := filepath.Join(home, "data")
	pids := filepath.Join(home, "pids")
	for _, d := range []string{filepath.Join(tree, "bin"), data} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(tree, "bin", "activate-studio"), launcher, 0o755); err != nil {
		t.Fatal(err)
	}
	// The run loop's stand-in starts a daemon that outlives it, as the
	// server's pw daemon does, and then the server, which it waits for.
	run := `#!/bin/bash
sleep 300 &
echo $! >> '` + pids + `'
STUDIO_TEST_LAUNCHER_SERVER=1 '` + self + `' -test.run='^TestHelperLauncherServer$' &
s=$!
trap 'kill -TERM $s 2>/dev/null' TERM
wait $s
`
	if err := os.WriteFile(filepath.Join(tree, "studio-run.sh"), []byte(run), 0o755); err != nil {
		t.Fatal(err)
	}
	// A browser that stays open.
	browser := filepath.Join(home, "browser")
	if err := os.WriteFile(browser, []byte("#!/bin/bash\necho $$ >> '"+pids+"'\nexec sleep 300\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	if err := os.WriteFile(filepath.Join(data, "studio.env"), []byte(fmt.Sprintf("PORT=%d\n", port)), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		b, _ := os.ReadFile(pids)
		for _, f := range strings.Fields(string(b)) {
			if p, err := strconv.Atoi(f); err == nil && p > 1 {
				_ = syscall.Kill(p, syscall.SIGKILL)
			}
		}
	})
	env := []string{"HOME=" + home, "PATH=/usr/bin:/bin", "LANG=C.UTF-8", "STUDIO_DATA_DIR=" + data, "BROWSER=" + browser}
	launch := func(what string, args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "/bin/bash", append([]string{filepath.Join(tree, "bin", "activate-studio")}, args...)...)
		cmd.Env = env
		// Its output goes to a file, since a pipe would be held open by
		// what it leaves running.
		out, _ := os.Create(filepath.Join(home, "out"))
		cmd.Stdout, cmd.Stderr = out, out
		err := cmd.Run()
		out.Close()
		b, _ := os.ReadFile(filepath.Join(home, "out"))
		if ctx.Err() != nil {
			t.Fatalf("%s did not end within 30 s: %s", what, b)
		}
		if err != nil {
			t.Fatalf("%s: %v: %s", what, err, b)
		}
	}
	launch("the first --browser", "--browser")
	launch("--stop", "--stop")

	// The daemon and the browser are still running, and neither holds the
	// launcher's lock.
	lock := filepath.Join(data, "run", "launcher.lock")
	b, _ := os.ReadFile(pids)
	left := strings.Fields(string(b))
	if len(left) != 2 {
		t.Fatalf("want the daemon and the browser, got %q", left)
	}
	for _, p := range left {
		if err := syscall.Kill(atoi(p), 0); err != nil {
			t.Fatalf("process %s ended; the test needs it running", p)
		}
		fds, _ := filepath.Glob("/proc/" + p + "/fd/*")
		for _, fd := range fds {
			if to, _ := os.Readlink(fd); to == lock {
				t.Errorf("process %s holds the launcher's lock as fd %s", p, filepath.Base(fd))
			}
		}
	}
	// So the next --browser starts.
	launch("the --browser after --stop, with the daemon and the browser left running", "--browser")
	launch("the last --stop", "--stop")
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }
