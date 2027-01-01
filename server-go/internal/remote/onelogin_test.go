//go:build !windows

package remote

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// realSSHD is an sshd run by the test on a loopback port, logging each
// connection, with a key of its own the test can refuse.
type realSSHD struct {
	t    *testing.T
	dir  string
	d    *exec.Cmd
	log  string
	keys string
	p    *Pool
	site string
}

// startSSHD starts one, and a pool reaching it over plain ssh with
// connection sharing, as the Studio does by default. Skipped unless
// STUDIO_TEST_SSHD=1; run it in a network of its own (unshare -rn).
func startSSHD(t *testing.T, extra ...string) *realSSHD {
	t.Helper()
	return startSSHDConf(t, nil, extra...)
}

// startSSHDConf is startSSHD with the lines in conf added to the sshd's
// configuration.
func startSSHDConf(t *testing.T, conf []string, extra ...string) *realSSHD {
	t.Helper()
	if os.Getenv("STUDIO_TEST_SSHD") != "1" {
		t.Skip("set STUDIO_TEST_SSHD=1 to start a local sshd")
	}
	sshd := ""
	for _, p := range []string{"/usr/sbin/sshd", "/usr/local/sbin/sshd"} {
		if _, err := os.Stat(p); err == nil {
			sshd = p
		}
	}
	if sshd == "" {
		t.Skip("no sshd on this host")
	}
	dir := t.TempDir()
	for _, f := range []string{"id", "host"} {
		if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", filepath.Join(dir, f)).CombinedOutput(); err != nil {
			t.Fatalf("ssh-keygen: %v %s", err, out)
		}
	}
	pub, _ := os.ReadFile(filepath.Join(dir, "id.pub"))
	keys := filepath.Join(dir, "authorized_keys")
	os.WriteFile(keys, pub, 0o600)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	confFile := filepath.Join(dir, "sshd.conf")
	logf := filepath.Join(dir, "sshd.log")
	os.WriteFile(confFile, []byte(fmt.Sprintf("Port %d\nListenAddress 127.0.0.1\nHostKey %s\nPidFile %s\nAuthorizedKeysFile %s\nPasswordAuthentication no\nKbdInteractiveAuthentication no\nPubkeyAuthentication yes\nUsePAM no\nStrictModes no\nMaxStartups 100\nLogLevel VERBOSE\n",
		port, filepath.Join(dir, "host"), filepath.Join(dir, "sshd.pid"), keys)+strings.Join(append(conf, ""), "\n")), 0o600)
	d := exec.Command(sshd, "-D", "-E", logf, "-f", confFile)
	if err := d.Start(); err != nil {
		t.Fatal(err)
	}
	// Only the daemon this test started is stopped, by its own number.
	t.Cleanup(func() {
		d.Process.Signal(syscall.SIGCONT)
		d.Process.Kill()
		d.Wait()
	})
	for i := 0; i < 100; i++ {
		if c, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port)); err == nil {
			c.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	run, err := os.MkdirTemp("", "rmssh-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(run) })
	os.WriteFile(filepath.Join(dir, "config"), nil, 0o600)
	env := map[string]string{"XDG_RUNTIME_DIR": run, "HOME": os.Getenv("HOME"), "PATH": os.Getenv("PATH")}
	for i := 0; i+1 < len(extra); i += 2 {
		env[extra[i]] = extra[i+1]
	}
	p := New(Options{IndexBase: dir, Getenv: func(k string) string { return env[k] }})
	t.Cleanup(func() {
		p.Shutdown()
		// The masters the test made end (each with its own -O exit), so
		// nothing of it is left running.
		socks, _ := filepath.Glob(filepath.Join(run, "activate-studio", "*"))
		for _, sock := range socks {
			exec.Command("ssh", "-F", "/dev/null", "-S", sock, "-O", "exit", "x").Run()
		}
	})
	opts := []string{"-F", filepath.Join(dir, "config"), "-i", filepath.Join(dir, "id"), "-o", "IdentitiesOnly=yes", "-o", "UserKnownHostsFile=" + filepath.Join(dir, "kh"), "-o", "StrictHostKeyChecking=no"}
	site, err := SSHSite(os.Getenv("USER")+"@127.0.0.1", port, opts)
	if err != nil {
		t.Fatal(err)
	}
	return &realSSHD{t: t, dir: dir, d: d, log: logf, keys: keys, p: p, site: site}
}

// refuse has the sshd refuse the key (it cannot read the keys file), or
// take it again.
func (s *realSSHD) refuse(on bool) {
	mode := os.FileMode(0o600)
	if on {
		mode = 0
	}
	if err := os.Chmod(s.keys, mode); err != nil {
		s.t.Fatal(err)
	}
}

var connRe = regexp.MustCompile(`(?m)Connection from 127\.0\.0\.1 port`)

// logins is how many connections the sshd has taken so far: each is a
// login, refused or not, since one riding on a master makes none.
func (s *realSSHD) logins() int {
	b, _ := os.ReadFile(s.log)
	return len(connRe.FindAll(b, -1))
}

// settled is logins once the count has stood still a while.
func (s *realSSHD) settled() int {
	n := s.logins()
	for i := 0; i < 20; i++ {
		time.Sleep(50 * time.Millisecond)
		if m := s.logins(); m != n {
			n, i = m, 0
		}
	}
	return n
}

var masterPidRe = regexp.MustCompile(`pid=(\d+)`)

// endMaster ends the master to the sshd: killed by its number, or told to
// exit (ssh -O exit), and waits until ssh finds none.
func (s *realSSHD) endMaster(kill bool) {
	s.t.Helper()
	check, _ := s.p.sshBase(s.site, "-O", "check")
	if kill {
		out, _ := exec.Command("ssh", check...).CombinedOutput()
		m := masterPidRe.FindSubmatch(out)
		if m == nil {
			s.t.Fatalf("no master: %s", out)
		}
		pid, _ := strconv.Atoi(string(m[1]))
		syscall.Kill(pid, syscall.SIGTERM)
	} else {
		exit, _ := s.p.sshBase(s.site, "-O", "exit")
		exec.Command("ssh", exit...).Run()
	}
	for end := time.Now().Add(5 * time.Second); exec.Command("ssh", check...).Run() == nil; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			s.t.Fatal("the master did not end")
		}
	}
}

// check is what one press of Check on libraries of one computer asks at
// once, each with its own key as libraries of different keys there do: a
// session's read, a call run once, and a person's reading. It says what
// each was told.
func (s *realSSHD) check(ctx context.Context) []error {
	calls := []func() error{
		func() error {
			_, err := s.p.Run(ctx, s.site, "one", []string{"echo", "x"}, 20*time.Second)
			return err
		},
		func() error {
			_, err := s.p.Run(ctx, s.site, "two", []string{"echo", "x"}, 20*time.Second)
			return err
		},
		func() error {
			_, err := s.p.Run(ctx, s.site, "three", []string{"echo", "x"}, 20*time.Second)
			return err
		},
		func() error {
			_, err := s.p.RunOnce(ctx, s.site, "four", []string{"echo", "x"}, 20*time.Second, nil)
			return err
		},
		func() error {
			_, err := s.p.Run(AsPersonReading(ctx), s.site, "five", []string{"echo", "x"}, 20*time.Second)
			return err
		},
	}
	errs := make([]error, len(calls))
	var wg sync.WaitGroup
	for i, f := range calls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = f()
		}()
	}
	wg.Wait()
	return errs
}

// up has every key's sessions open on a live master, with a press.
func (s *realSSHD) up() {
	s.t.Helper()
	s.refuse(false)
	for _, err := range s.check(Act(context.Background(), time.Now())) {
		if err != nil {
			s.t.Fatalf("with the key taken: %v", err)
		}
	}
}

// A refused Check after the master to a computer ended, with the key no
// longer taken there, is one refused login, however many libraries and
// kinds of call it asks at once: the computer had answered before, but
// with no live master every login signs in on its own, so the first goes
// alone and the others are told its refusal. Fifty rounds, the master
// killed or told to exit, the Check at once or a little after.
func TestARefusedCheckAfterTheMasterEndedIsOneLogin(t *testing.T) {
	s := startSSHD(t)
	bad := 0
	for round := 0; round < 50; round++ {
		s.up()
		s.refuse(true)
		s.endMaster(round%2 == 0)
		time.Sleep(time.Duration(round%5) * 25 * time.Millisecond)
		before := s.settled()
		errs := s.check(Act(context.Background(), time.Now()))
		n := s.settled() - before
		refused := 0
		for _, err := range errs {
			if err != nil && strings.Contains(err.Error(), "Permission denied") {
				refused++
			}
		}
		if n != 1 {
			bad++
			t.Errorf("round %d: %d logins for one refused Check (told: %v)", round, n, errs)
		}
		if refused == 0 {
			t.Errorf("round %d: no call was told the refusal: %v", round, errs)
		}
	}
	t.Logf("%d of 50 rounds made more than one login", bad)
}

// With the sshd stopped and the master gone, the logins a Check asks for
// do not queue at the sshd side by side: one does, and once the sshd goes
// on it signs in, and the others ride on its master; with the key refused
// the others are told the refusal. Either way, one login.
func TestLoginsQueuedOnAStoppedSSHDAreOne(t *testing.T) {
	s := startSSHD(t)
	for round := 0; round < 10; round++ {
		refused := round%2 == 1
		s.up()
		s.refuse(refused)
		s.endMaster(true)
		before := s.settled()
		s.d.Process.Signal(syscall.SIGSTOP)
		time.AfterFunc(1500*time.Millisecond, func() { s.d.Process.Signal(syscall.SIGCONT) })
		errs := s.check(Act(context.Background(), time.Now()))
		n := s.settled() - before
		if n != 1 {
			t.Errorf("round %d (refused %v): %d logins (told: %v)", round, refused, n, errs)
		}
		for _, err := range errs {
			if !refused && err != nil {
				t.Errorf("round %d: %v", round, err)
			}
		}
	}
}

// With a live master, calls start side by side and none waits for a try:
// a Check, a search and a list on a computer whose sessions are open, and
// new sessions opened beside them, make no login and take as long as
// before (timings logged for the PR); and a first login with five
// libraries of different keys on one computer makes one login.
func TestALiveMasterMakesNoLoginAndNoWait(t *testing.T) {
	s := startSSHD(t)
	s.up()
	before := s.settled()
	var took []time.Duration
	for i := 0; i < 30; i++ {
		at := time.Now()
		for _, err := range s.check(Act(context.Background(), time.Now())) {
			if err != nil {
				t.Fatal(err)
			}
		}
		took = append(took, time.Since(at))
	}
	if n := s.settled() - before; n != 0 {
		t.Errorf("%d logins with a live master", n)
	}
	t.Logf("five calls at once on open sessions: %s", spread(took))
	// New sessions beside the open ones ride on the master.
	took = nil
	for i := 0; i < 10; i++ {
		var wg sync.WaitGroup
		at := time.Now()
		for k := 0; k < 3; k++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := s.p.Run(context.Background(), s.site, "busy", []string{"sleep", "0.2"}, 20*time.Second); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		took = append(took, time.Since(at))
	}
	if n := s.settled() - before; n != 0 {
		t.Errorf("%d logins opening sessions beside a live master", n)
	}
	t.Logf("three 0.2 s commands at once, sessions opened as needed: %s", spread(took))
	// A first login, five libraries of different keys at once.
	took = nil
	for i := 0; i < 5; i++ {
		s.p.Close()
		s.endMaster(false)
		before := s.settled()
		at := time.Now()
		var wg sync.WaitGroup
		for k := 0; k < 5; k++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := s.p.Run(Act(context.Background(), time.Now()), s.site, "lib"+strconv.Itoa(k), []string{"echo", "x"}, 20*time.Second); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		took = append(took, time.Since(at))
		if n := s.settled() - before; n != 1 {
			t.Errorf("first login of five libraries: %d logins", n)
		}
	}
	t.Logf("first login, five libraries at once: %s", spread(took))
}

// spread is the least, middle and most of ds.
func spread(ds []time.Duration) string {
	s := append([]time.Duration(nil), ds...)
	for i := range s {
		for j := i + 1; j < len(s); j++ {
			if s[j] < s[i] {
				s[i], s[j] = s[j], s[i]
			}
		}
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "least %s, middle %s, most %s (n=%d)", s[0].Round(time.Millisecond), s[len(s)/2].Round(time.Millisecond), s[len(s)-1].Round(time.Millisecond), len(s))
	return b.String()
}

// Where ssh cannot keep its socket (here it is removed as soon as it is
// made, as a policy might; a folder that takes no sockets, or a full or
// read only one, is the same to ssh, which goes on without a master), five
// calls at once that are each quiet for 3 s before their first line take
// about one call's time once the computer has answered, as on main: no
// login waits for a master that does not come. Timings logged for the PR.
func TestFiveQuietCallsWithSharingBroken(t *testing.T) {
	// No persist: each master is its own ssh and ends with it.
	s := startSSHD(t, "STUDIO_SSH_PERSIST", "0")
	base, _ := s.p.sshBase(s.site)
	out, err := exec.Command("ssh", append([]string{"-G"}, base...)...).Output()
	if err != nil {
		t.Fatal(err)
	}
	sock := ""
	for _, l := range strings.Split(string(out), "\n") {
		if v, ok := strings.CutPrefix(l, "controlpath "); ok {
			sock = v
		}
	}
	if sock == "" {
		t.Fatal("no control path")
	}
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Millisecond):
				os.Remove(sock)
			}
		}
	}()
	if _, err := s.p.RunOnce(Act(context.Background(), time.Now()), s.site, "", []string{"echo", "x"}, 20*time.Second, nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	var took []time.Duration
	for round := 0; round < 3; round++ {
		before := s.settled()
		at := time.Now()
		var wg sync.WaitGroup
		for i := 0; i < 5; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := s.p.RunOnce(context.Background(), s.site, "", []string{"sh", "-c", "sleep 3; echo x"}, 60*time.Second, nil); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		took = append(took, time.Since(at))
		if n := s.settled() - before; n != 5 {
			t.Errorf("round %d: %d logins, want one each", round, n)
		}
	}
	t.Logf("five calls quiet for 3 s, at once, sharing broken: %s", spread(took))
	if took[len(took)/2] > 6*time.Second {
		t.Errorf("five quiet calls took %s, want about one's time", took[len(took)/2])
	}
}
