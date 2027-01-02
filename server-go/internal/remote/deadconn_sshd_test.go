//go:build !windows

package remote

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// dropOld stops every process under the sshd but the sshd itself, by
// their numbers: the connections open now say nothing more, as after a
// laptop slept and woke or changed network, and a new connection is taken
// at once. It gives back what lets them go on.
func (s *realSSHD) dropOld() (thaw func()) {
	s.t.Helper()
	pids := treeOf(s.d.Process.Pid)[1:]
	if len(pids) == 0 {
		s.t.Fatal("no live connection under the sshd")
	}
	for _, p := range pids {
		syscall.Kill(p, syscall.SIGSTOP)
	}
	thawed := false
	thaw = func() {
		if thawed {
			return
		}
		thawed = true
		for _, p := range pids {
			syscall.Kill(p, syscall.SIGCONT)
		}
	}
	s.t.Cleanup(thaw)
	return thaw
}

var acceptedRe = regexp.MustCompile(`(?m)Accepted publickey for `)

// signIns is how many sign-ins the sshd has let through so far.
func (s *realSSHD) signIns() int {
	b, _ := os.ReadFile(s.log)
	return len(acceptedRe.FindAll(b, -1))
}

// masterOf is the pid the shared connection's master says it has, "" for
// none.
func (s *realSSHD) masterOf() string {
	check, _ := s.p.sshBase(s.site, "-O", "check")
	out, _ := exec.Command("ssh", check...).CombinedOutput()
	if m := masterPidRe.FindSubmatch(out); m != nil {
		return string(m[1])
	}
	return ""
}

// quick makes a proof's waits short for a test, and puts them back;
// STUDIO_TEST_REAL_WAITS=1 keeps the Studio's own (to measure).
func quick(t *testing.T) {
	if os.Getenv("STUDIO_TEST_REAL_WAITS") == "1" {
		return
	}
	was := [...]time.Duration{silentMin, oldAlone, deadQuiet, proofMax}
	silentMin, oldAlone, deadQuiet, proofMax = time.Second, 500*time.Millisecond, 1500*time.Millisecond, 4*time.Second
	t.Cleanup(func() { silentMin, oldAlone, deadQuiet, proofMax = was[0], was[1], was[2], was[3] })
}

func press() context.Context { return Act(context.Background(), time.Now()) }

// up makes the shared connection with one call, and gives its master.
func (s *realSSHD) shareUp() string {
	s.t.Helper()
	if r, err := s.p.RunOnce(press(), s.site, "", []string{"echo", "x"}, 20*time.Second, nil); err != nil || strings.TrimSpace(r.Stdout) != "x" {
		s.t.Fatalf("first call: %+v %v", r, err)
	}
	m := s.masterOf()
	if m == "" {
		s.t.Fatal("no master")
	}
	return m
}

// quiet is a call the Studio makes by itself over a dead connection: it
// ends at its own 2 s, having heard nothing.
func (s *realSSHD) quiet() {
	s.t.Helper()
	wait := 2 * time.Second
	if os.Getenv("STUDIO_TEST_REAL_WAITS") == "1" {
		// Past the Studio's own 5 s of silence.
		wait = 6 * time.Second
	}
	if _, err := s.p.RunOnce(Auto(context.Background()), s.site, "", []string{"echo", "q"}, wait, nil); err == nil || !strings.Contains(err.Error(), "did not answer in "+strconv.Itoa(int(wait/time.Second))+" seconds") {
		s.t.Fatalf("a call over the dead connection: %v", err)
	}
}

// After the connection died under a live master, the first press after a
// silent call goes over a new connection within a few seconds: one more
// sign-in than before, none by the Studio itself, and the old master is
// ended. Before, each press waited out its own time until ssh gave up.
func TestAPressAfterASilenceEndsADeadConnection(t *testing.T) {
	quick(t)
	s := startSSHD(t)
	old := s.shareUp()
	before := s.signIns()
	s.dropOld()
	s.quiet()
	s.quiet()
	if n := s.signIns(); n != before {
		t.Fatalf("calls the Studio made by itself signed in: %d, was %d", n, before)
	}
	began := time.Now()
	r, err := s.p.RunOnce(press(), s.site, "", []string{"echo", "y"}, 10*time.Second, nil)
	took := time.Since(began)
	if err != nil || strings.TrimSpace(r.Stdout) != "y" {
		t.Fatalf("the press: %+v %v after %v", r, err, took)
	}
	if limit := 4 * time.Second; took > limit && (os.Getenv("STUDIO_TEST_REAL_WAITS") != "1" || took > 6*time.Second) {
		t.Fatalf("the press took %v", took)
	}
	if n := s.signIns(); n != before+2 {
		t.Fatalf("sign-ins: %d, want %d (the proof's and the new master's)", n, before+2)
	}
	if m := s.masterOf(); m == "" || m == old {
		t.Fatalf("master %q, the old one was %s", m, old)
	}
	// The next call rides on the new master, and a second press proves
	// nothing again.
	if _, err := s.p.RunOnce(press(), s.site, "", []string{"echo", "z"}, 5*time.Second, nil); err != nil {
		t.Fatal(err)
	}
	if n := s.signIns(); n != before+2 {
		t.Fatalf("sign-ins after: %d, want %d", n, before+2)
	}
	t.Logf("the press listed in %v", took.Round(10*time.Millisecond))
}

// The same over the Studio's kept session: a request that heard nothing,
// then a press, which goes over a new session on a new connection.
func TestAPressAfterASilenceOnAKeptSession(t *testing.T) {
	quick(t)
	s := startSSHD(t)
	if _, err := s.p.Run(press(), s.site, "", []string{"echo", "x"}, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	old := s.masterOf()
	before := s.signIns()
	s.dropOld()
	if _, err := s.p.Run(Auto(context.Background()), s.site, "", []string{"echo", "q"}, 2*time.Second); err == nil {
		t.Fatal("a request over the dead connection answered")
	}
	began := time.Now()
	r, err := s.p.Run(press(), s.site, "", []string{"echo", "y"}, 10*time.Second)
	if took := time.Since(began); err != nil || strings.TrimSpace(r.Stdout) != "y" || took > 4*time.Second {
		t.Fatalf("the press: %+v %v after %v", r, err, took)
	}
	if n := s.signIns(); n != before+2 {
		t.Fatalf("sign-ins: %d, want %d", n, before+2)
	}
	if m := s.masterOf(); m == old {
		t.Fatal("the old master is still there")
	}
}

// A slow computer, with the connection fine: a call that heard nothing in
// its time, then a press. Data moving on the connection (a transfer)
// proves it at once; with nothing moving, a command over the old
// connection answers. Nothing is ended and nothing signs in.
func TestASlowComputerKeepsItsConnection(t *testing.T) {
	quick(t)
	s := startSSHD(t)
	old := s.shareUp()
	before := s.signIns()

	// A transfer riding on the connection, moving all the time.
	var moved atomic.Int64
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	ended := make(chan error, 1)
	go func() {
		_, err := s.p.RunTo(Auto(ctx), s.site, "", []string{"sh", "-c", "while :; do echo x; sleep 0.2; done"}, time.Minute, writerFunc(func(b []byte) (int, error) {
			moved.Add(int64(len(b)))
			return len(b), nil
		}))
		ended <- err
	}()
	for moved.Load() == 0 {
		time.Sleep(20 * time.Millisecond)
	}
	// A listing slower than its time.
	if _, err := s.p.RunOnce(Auto(context.Background()), s.site, "", []string{"sleep", "5"}, 2*time.Second, nil); err == nil {
		t.Fatal("the slow listing answered")
	}
	began := time.Now()
	if _, err := s.p.RunOnce(press(), s.site, "", []string{"echo", "y"}, 10*time.Second, nil); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took > time.Second {
		t.Fatalf("the press with a transfer moving took %v", took)
	}
	at := moved.Load()
	time.Sleep(time.Second)
	if moved.Load() == at {
		t.Fatal("the transfer stopped")
	}
	stop()
	<-ended

	// Nothing moving: the old connection answers the proof.
	if _, err := s.p.RunOnce(Auto(context.Background()), s.site, "", []string{"sleep", "5"}, 2*time.Second, nil); err == nil {
		t.Fatal("the slow listing answered")
	}
	began = time.Now()
	if _, err := s.p.RunOnce(press(), s.site, "", []string{"echo", "y"}, 10*time.Second, nil); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took > 2*time.Second {
		t.Fatalf("the press with nothing moving took %v", took)
	}
	if n := s.signIns(); n != before {
		t.Fatalf("sign-ins: %d, want %d", n, before)
	}
	if m := s.masterOf(); m != old {
		t.Fatalf("master %q, was %s", m, old)
	}
}

// A computer that froze answers neither over the old connection nor a new
// one: the press ends at its own time, as before, nothing is ended, and
// nothing signs in. Once it goes on, the old connection is used again.
func TestAFrozenComputerKeepsItsConnection(t *testing.T) {
	quick(t)
	s := startSSHD(t)
	old := s.shareUp()
	before := s.signIns()
	thaw := s.freeze()
	s.quiet()
	began := time.Now()
	_, err := s.p.RunOnce(press(), s.site, "", []string{"echo", "y"}, 6*time.Second, nil)
	took := time.Since(began)
	if err == nil || !strings.Contains(err.Error(), "did not answer in 6 seconds") || took > 7500*time.Millisecond {
		t.Fatalf("the press: %v after %v", err, took)
	}
	if m := s.masterOf(); m != old {
		t.Fatalf("master %q, was %s", m, old)
	}
	thaw()
	if _, err := s.p.RunOnce(press(), s.site, "", []string{"echo", "z"}, 10*time.Second, nil); err != nil {
		t.Fatal(err)
	}
	if m := s.masterOf(); m != old {
		t.Fatalf("after: master %q, was %s", m, old)
	}
	if n := s.signIns(); n != before {
		t.Fatalf("sign-ins: %d, want %d", n, before)
	}
}

// A computer that refuses the key by the time of the press: the proof's
// sign-in is its one refused try, the old connection is ended, the press
// is told the refusal, and the refusal is kept: a call the Studio makes by
// itself tries nothing.
func TestARefusalAfterASilenceIsOneTry(t *testing.T) {
	quick(t)
	s := startSSHD(t)
	s.shareUp()
	s.dropOld()
	s.quiet()
	s.refuse(true)
	before := s.settled()
	_, err := s.p.RunOnce(press(), s.site, "", []string{"echo", "y"}, 10*time.Second, nil)
	if err == nil || !SignInText(err.Error()) {
		t.Fatalf("the press: %v", err)
	}
	if n := s.settled(); n != before+1 {
		t.Fatalf("connections: %d, want %d", n, before+1)
	}
	if m := s.masterOf(); m != "" {
		t.Fatalf("the old master %s is still there", m)
	}
	if _, err := s.p.RunOnce(Auto(context.Background()), s.site, "", []string{"echo", "q"}, 5*time.Second, nil); err == nil || !SignInText(err.Error()) {
		t.Fatalf("a call by the Studio itself: %v", err)
	}
	if n := s.settled(); n != before+1 {
		t.Fatalf("connections after: %d, want %d", n, before+1)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }

// A search still waiting on the dead connection (a kept session's request
// with a long time) when the person presses again: the second press
// proves the connection, the first ends then with the session's end, and
// the second answers over a new connection.
func TestASecondPressDuringAHungRequest(t *testing.T) {
	quick(t)
	s := startSSHD(t)
	if _, err := s.p.Run(press(), s.site, "", []string{"echo", "x"}, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	before := s.signIns()
	s.dropOld()
	began := time.Now()
	type answer struct {
		err  error
		took time.Duration
	}
	first := make(chan answer, 1)
	go func() {
		_, err := s.p.Run(press(), s.site, "", []string{"echo", "a"}, 60*time.Second)
		first <- answer{err, time.Since(began)}
	}()
	time.Sleep(silentMin + 500*time.Millisecond)
	r, err := s.p.Run(press(), s.site, "", []string{"echo", "b"}, 10*time.Second)
	if err != nil || strings.TrimSpace(r.Stdout) != "b" {
		t.Fatalf("the second press: %+v %v", r, err)
	}
	var a answer
	select {
	case a = <-first:
	case <-time.After(10 * time.Second):
		t.Fatal("the first request still waits")
	}
	if a.err == nil || a.took > 8*time.Second {
		t.Fatalf("the first request: %v after %v", a.err, a.took)
	}
	if n := s.signIns(); n != before+2 {
		t.Fatalf("sign-ins: %d, want %d", n, before+2)
	}
	t.Logf("the first request: %v after %v; the second answered after %v", a.err, a.took.Round(10*time.Millisecond), time.Since(began).Round(10*time.Millisecond))
}

// Output a program riding on the shared connection says it heard
// (Pool.Heard: the terminal's shell, a transfer's command, rsync) ends a
// silence: the next press proves nothing.
func TestWhatIsHeardEndsASilence(t *testing.T) {
	p := New(Options{Getenv: func(string) string { return "" }})
	defer p.Close()
	sock := filepath.Join(t.TempDir(), "sock")
	p.socks = func(site, login string) string { return sock }
	site, _ := SSHSite("someone@lab-host", 0, nil)
	p.noteSilent(sock, time.Now().Add(-10*time.Second), silentMin)
	p.Heard(site)()
	p.proveShared(press(), site, "")
	p.staleMu.Lock()
	_, still := p.silent[sock]
	p.staleMu.Unlock()
	if still {
		t.Fatal("the silence is still marked")
	}
}

// slowShell is an sshd whose every command waits secs first while the file
// slow is in dir (a busy login node, a home folder on a slow file system,
// a long profile), before any shell runs: the session itself is confirmed
// at once.
func slowShell(t *testing.T, dir string, secs int) []string {
	w := filepath.Join(dir, "wrap.sh")
	script := "#!/bin/sh\n[ -e " + filepath.Join(dir, "slow") + " ] && sleep " + strconv.Itoa(secs) + "\nexec \"${SHELL:-/bin/sh}\" -c \"$SSH_ORIGINAL_COMMAND\"\n"
	if err := os.WriteFile(w, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return []string{"ForceCommand " + w}
}

// A login whose shell takes 8 s, and a new sign-in refused (a ticket run
// out, a code typed once in the terminal): a silent call, then a press.
// The old connection works, so it is kept: the press answers as it always
// did, with at most one refused connection, and that refusal is not kept,
// so the Studio's own calls go on using the connection.
func TestASlowShellWithARefusedNewSignInKeepsItsConnection(t *testing.T) {
	quick(t)
	dir := t.TempDir()
	s := startSSHDConf(t, slowShell(t, dir, 8))
	old := s.shareUp()
	os.WriteFile(filepath.Join(dir, "slow"), nil, 0o644)
	s.refuse(true)
	before := s.settled()
	s.quiet()
	began := time.Now()
	r, err := s.p.RunOnce(press(), s.site, "", []string{"echo", "y"}, 10*time.Second, nil)
	took := time.Since(began)
	if err != nil || strings.TrimSpace(r.Stdout) != "y" {
		t.Fatalf("the press: %v after %v; %d more connections, master %q (was %s)", err, took, s.settled()-before, s.masterOf(), old)
	}
	if m := s.masterOf(); m != old {
		t.Fatalf("master %q, was %s", m, old)
	}
	if n := s.settled(); n > before+1 {
		t.Fatalf("connections: %d, at most %d", n, before+1)
	}
	if err, ok := s.p.Unreached(s.site, ""); ok {
		t.Fatalf("a refusal is kept: %v", err)
	}
	if _, err := s.p.RunOnce(Auto(context.Background()), s.site, "", []string{"echo", "z"}, 10*time.Second, nil); err != nil {
		t.Fatalf("a call by the Studio itself: %v", err)
	}
	if m := s.masterOf(); m != old {
		t.Fatalf("after: master %q, was %s", m, old)
	}
	t.Logf("the press answered after %v, %d more connections", took.Round(100*time.Millisecond), s.settled()-before)
}

// A login whose shell takes 6 s, the key taken: a silent call, then a press
// with 10 s. The proof takes one round trip, so the press answers, with no
// sign-in and the old master kept.
func TestASlowShellKeepsItsConnectionAndThePressItsTime(t *testing.T) {
	quick(t)
	dir := t.TempDir()
	s := startSSHDConf(t, slowShell(t, dir, 6))
	old := s.shareUp()
	os.WriteFile(filepath.Join(dir, "slow"), nil, 0o644)
	before := s.signIns()
	s.quiet()
	began := time.Now()
	r, err := s.p.RunOnce(press(), s.site, "", []string{"echo", "y"}, 10*time.Second, nil)
	if err != nil || strings.TrimSpace(r.Stdout) != "y" {
		t.Fatalf("the press: %v after %v; %d sign-ins, master %q (was %s)", err, time.Since(began), s.signIns()-before, s.masterOf(), old)
	}
	if n := s.signIns(); n != before {
		t.Fatalf("sign-ins: %d, want %d", n, before)
	}
	if m := s.masterOf(); m != old {
		t.Fatalf("master %q, was %s", m, old)
	}
	t.Logf("the press answered after %v", time.Since(began).Round(100*time.Millisecond))
}
