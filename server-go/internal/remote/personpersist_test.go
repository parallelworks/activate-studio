package remote

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// sshdStand starts a real sshd on this host's loopback for the account
// running the test, with an ssh on PATH that knows its keys, and returns
// its site. Skipped where there is no sshd. Run it in a network of its
// own (gotest-nonet.sh).
func sshdStand(t *testing.T) string {
	t.Helper()
	sshd, err := exec.LookPath("sshd")
	if err != nil {
		if _, err := os.Stat("/usr/sbin/sshd"); err != nil {
			t.Skip("no sshd here")
		}
		sshd = "/usr/sbin/sshd"
	}
	for _, x := range []string{"ssh", "ssh-keygen"} {
		if _, err := exec.LookPath(x); err != nil {
			t.Skipf("no %s here", x)
		}
	}
	user := os.Getenv("USER")
	if user == "" || os.Geteuid() == 0 {
		t.Skip("an account of its own is needed")
	}
	dir := t.TempDir()
	f := func(n string) string { return filepath.Join(dir, n) }
	for _, k := range []string{"hostkey", "id"} {
		if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", f(k)).CombinedOutput(); err != nil {
			t.Skipf("ssh-keygen: %v %s", err, out)
		}
	}
	pub, _ := os.ReadFile(f("id.pub"))
	os.WriteFile(f("auth"), pub, 0o600)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no loopback: %v", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	os.WriteFile(f("sshd.conf"), []byte(fmt.Sprintf("Port %d\nListenAddress 127.0.0.1\nHostKey %s\nAuthorizedKeysFile %s\nStrictModes no\nUsePAM no\nPidFile %s\nPasswordAuthentication no\n",
		port, f("hostkey"), f("auth"), f("sshd.pid"))), 0o600)
	os.WriteFile(f("config"), []byte(fmt.Sprintf("Host *\n  IdentityFile %s\n  IdentitiesOnly yes\n  UserKnownHostsFile %s\n  StrictHostKeyChecking accept-new\n  BatchMode yes\n",
		f("id"), f("known"))), 0o600)
	bin := f("bin")
	os.MkdirAll(bin, 0o755)
	real, _ := exec.LookPath("ssh")
	os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\nexec "+real+" -F "+f("config")+" \"$@\"\n"), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	d := exec.Command(sshd, "-D", "-e", "-f", f("sshd.conf"))
	d.Stderr, _ = os.Create(f("sshd.log"))
	if err := d.Start(); err != nil {
		t.Skipf("sshd: %v", err)
	}
	t.Cleanup(func() { d.Process.Kill(); d.Wait() })
	for i := 0; ; i++ {
		c, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err == nil {
			c.Close()
			break
		}
		if i == 50 {
			log, _ := os.ReadFile(f("sshd.log"))
			t.Skipf("sshd did not start: %s", log)
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Sprintf("%s%s@127.0.0.1:%d", SSHScheme, user, port)
}

// A person's download, preview or zip rides on their young login's
// connection. It finishes whole however the session that opened that
// connection ends meanwhile: retired at the login's age, given up on (a
// reading that does not stop), or swept as idle. And once all is done no
// connection is left.
func TestADownloadFinishesOverTheLoginItBeganOn(t *testing.T) {
	site := sshdStand(t)
	savedAge, savedGrace, savedPersist := personLoginAge, stopGrace, personPersist
	t.Cleanup(func() { personLoginAge, stopGrace, personPersist = savedAge, savedGrace, savedPersist })
	stopGrace, personPersist = 500*time.Millisecond, 2*time.Second
	xdg := t.TempDir()
	os.Chmod(xdg, 0o700)
	person := AsPersonReading(context.Background())
	// Sockets of others in the shared folder are left out.
	var last *Pool
	var made []string
	before := map[string]bool{}
	{
		p := New(Options{Getenv: func(k string) string {
			if k == "XDG_RUNTIME_DIR" {
				return xdg
			}
			return ""
		}, IndexBase: t.TempDir()})
		all, _ := filepath.Glob(filepath.Join(SocketDir(p.SocketDirs(), os.Getuid()), "p-*"))
		for _, x := range all {
			before[x] = true
		}
		p.Shutdown()
	}
	const long = "for i in 1 2 3 4 5 6; do echo part$i; sleep 1; done; echo end"
	for _, c := range []struct {
		name string
		age  time.Duration
		end  func(p *Pool)
	}{
		{"retired", 2 * time.Second, func(p *Pool) {}},
		{"given up on", time.Hour, func(p *Pool) {
			_, err := p.Run(person, site, "", []string{"bash", "-c", "trap '' TERM; sleep 20 & wait; sleep 20"}, time.Second)
			t.Logf("given up on: %v", err)
		}},
		{"swept", time.Hour, func(p *Pool) { p.sweepOnce(0) }},
	} {
		personLoginAge = c.age
		p := New(Options{Getenv: func(k string) string {
			if k == "XDG_RUNTIME_DIR" {
				return xdg
			}
			return ""
		}, IndexBase: t.TempDir()})
		if r, err := p.Run(person, site, "", []string{"echo", "first"}, 10*time.Second); err != nil || r.Stdout != "first\n" {
			p.Shutdown()
			t.Fatalf("%s: a first reading: %q %v", c.name, r.Stdout, err)
		}
		now := newSocks(p, before)
		made = append(made, now...)
		if len(now) == 0 {
			t.Errorf("%s: no connection of the login's own in %s", c.name, SocketDir(p.SocketDirs(), os.Getuid()))
		}
		done := make(chan struct{})
		var r Result
		var err error
		t0 := time.Now()
		go func() {
			defer close(done)
			r, err = p.RunOnce(person, site, "", []string{"bash", "-c", long}, 30*time.Second, nil)
		}()
		time.Sleep(700 * time.Millisecond)
		c.end(p)
		<-done
		took := time.Since(t0)
		if err != nil || r.Code != 0 || strings.Count(r.Stdout, "part") != 6 || !strings.HasSuffix(r.Stdout, "end\n") {
			t.Errorf("%s: after %s, code %d, %d parts, %q, %v", c.name, took.Round(100*time.Millisecond), r.Code, strings.Count(r.Stdout, "part"), r.Stderr, err)
		}
		last = p
		p.Shutdown()
	}
	// The connections end personPersist after their last session: no
	// socket, and no process with one of them, is left.
	deadline := time.Now().Add(personPersist + 5*time.Second)
	for {
		socks := newSocks(last, before)
		ps, _ := exec.Command("ps", "-eo", "args").Output()
		for _, x := range made {
			if strings.Contains(string(ps), filepath.Base(x)) {
				socks = append(socks, "process of "+x)
			}
		}
		if len(socks) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Errorf("connections left after all ended: %q", socks)
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// newSocks is the person's logins' connections in p's socket folder that
// are not in before.
func newSocks(p *Pool, before map[string]bool) []string {
	all, _ := filepath.Glob(filepath.Join(SocketDir(p.SocketDirs(), os.Getuid()), "p-*"))
	var out []string
	for _, x := range all {
		if !before[x] {
			out = append(out, x)
		}
	}
	return out
}
