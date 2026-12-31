//go:build !windows

package remote

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// standIn is ssh with connection sharing, played here: a login started
// while a master listens on the socket rides on it and signs in nowhere;
// one started with none signs in (counted), and, where the key is taken,
// becomes the master a moment later, as ssh opens its socket once the
// login is through.
type standIn struct {
	t      *testing.T
	sock   string
	mu     sync.Mutex
	l      net.Listener
	logins atomic.Int32
	refuse atomic.Bool
	// endNext: the next login that finds a master sees it end at once, so
	// it signs in itself (the master ending between the look and ssh's
	// connect), and is refused slowly.
	endNext atomic.Bool
	// broken: a login that is through makes no master (ssh could not
	// make its socket).
	broken atomic.Bool
	p      *Pool
	site   string
}

func newStandIn(t *testing.T) *standIn {
	t.Helper()
	dir, err := os.MkdirTemp("", "si-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	s := &standIn{t: t, sock: filepath.Join(dir, "m")}
	s.p = New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: s.spawn})
	s.p.socks = func(site, login string) string { return s.sock }
	t.Cleanup(func() {
		s.p.Shutdown()
		s.end()
	})
	site, err := SSHSite("ada@far.example.com", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.site = site
	return s
}

const slowRefusal = "sleep 0.3; echo 'ada@far.example.com: Permission denied (publickey).' >&2; exit 255; "

func (s *standIn) spawn(site, key, command string) *exec.Cmd {
	if masterLive(s.sock) && !s.endNext.Swap(false) {
		return exec.Command("bash", "-c", command)
	}
	s.end()
	s.logins.Add(1)
	if s.refuse.Load() {
		return exec.Command("bash", "-c", slowRefusal)
	}
	if !s.broken.Load() {
		time.AfterFunc(50*time.Millisecond, s.listen)
	}
	return exec.Command("bash", "-c", "sleep 0.05; "+command)
}

// listen makes the master, where none listens.
func (s *standIn) listen() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.l != nil {
		return
	}
	os.Remove(s.sock)
	l, err := net.Listen("unix", s.sock)
	if err != nil {
		return
	}
	s.l = l
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
}

// end ends the master.
func (s *standIn) end() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.l != nil {
		s.l.Close()
		s.l = nil
	}
}

// endWithSessions ends the master and the sessions riding on it, as a
// master's end does, and waits until the pool has seen them end.
func (s *standIn) endWithSessions() {
	s.end()
	s.endSessions()
}

// endSessions ends the pool's sessions, and waits until it has seen them
// end.
func (s *standIn) endSessions() {
	s.p.mu.Lock()
	for _, cs := range s.p.channels {
		for _, c := range cs {
			c.kill()
		}
	}
	s.p.mu.Unlock()
	for end := time.Now().Add(5 * time.Second); live(s.p) > 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			s.t.Fatal("the sessions did not end")
		}
	}
}

// check is one press's calls at once on libraries of different keys on
// the computer.
func (s *standIn) check(ctx context.Context, argv ...string) []error {
	if len(argv) == 0 {
		argv = []string{"echo", "x"}
	}
	calls := []func() error{}
	for _, k := range []string{"one", "two", "three"} {
		calls = append(calls, func() error {
			_, err := s.p.Run(ctx, s.site, k, argv, 10*time.Second)
			return err
		})
	}
	calls = append(calls, func() error {
		_, err := s.p.RunOnce(ctx, s.site, "four", argv, 10*time.Second, nil)
		return err
	})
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

// The computer answered before, its master ended with the sessions on it,
// and the key is no longer taken: a press of Check asking four things at
// once is one refused login, and each is told the refusal. A first login
// with the key taken is one login, the others riding on it.
func TestNoLiveMasterTheFirstLoginGoesAloneAfterAnAnswer(t *testing.T) {
	s := newStandIn(t)
	for round := 0; round < 20; round++ {
		s.refuse.Store(false)
		was := s.logins.Load()
		for _, err := range s.check(Act(context.Background(), time.Now())) {
			if err != nil {
				t.Fatalf("round %d, key taken: %v", round, err)
			}
		}
		if n := s.logins.Load() - was; n != 1 {
			t.Fatalf("round %d: %d logins with the key taken, want 1", round, n)
		}
		s.endWithSessions()
		s.refuse.Store(true)
		was = s.logins.Load()
		for _, err := range s.check(Act(context.Background(), time.Now())) {
			if !refusedSaid(err) {
				t.Errorf("round %d: told %v, want the refusal", round, err)
			}
		}
		if n := s.logins.Load() - was; n != 1 {
			t.Fatalf("round %d: %d refused logins for one Check, want 1", round, n)
		}
		s.endWithSessions()
	}
}

// With a live master, logins start side by side and ride on it: new
// sessions opened at once, and calls run once, make no login and wait for
// nothing.
func TestALiveMasterHasLoginsRideSideBySide(t *testing.T) {
	s := newStandIn(t)
	if errs := s.check(Act(context.Background(), time.Now())); errs[0] != nil {
		t.Fatal(errs[0])
	}
	was := s.logins.Load()
	for i := 0; i < 5; i++ {
		at := time.Now()
		for _, err := range s.check(context.Background(), "sleep", "0.3") {
			if err != nil {
				t.Fatal(err)
			}
		}
		// Four 0.3 s commands side by side, not one after another.
		if d := time.Since(at); d > 900*time.Millisecond {
			t.Errorf("four commands at once took %s", d)
		}
	}
	if n := s.logins.Load() - was; n != 0 {
		t.Errorf("%d logins with a live master", n)
	}
}

// A master that ends between a login's look and its start leaves that
// login to sign in by itself; the logins that look after the end find no
// master and wait for it, so they are told its refusal and make none.
func TestAMasterEndingAfterTheLookLeavesOneLogin(t *testing.T) {
	s := newStandIn(t)
	if errs := s.check(Act(context.Background(), time.Now())); errs[0] != nil {
		t.Fatal(errs[0])
	}
	for round := 0; round < 5; round++ {
		// The sessions are gone, the master still listens.
		s.endSessions()
		s.refuse.Store(true)
		s.endNext.Store(true)
		was := s.logins.Load()
		act := Act(context.Background(), time.Now())
		first := make(chan error, 1)
		go func() {
			_, err := s.p.RunOnce(act, s.site, "four", []string{"echo", "x"}, 10*time.Second, nil)
			first <- err
		}()
		time.Sleep(100 * time.Millisecond)
		for _, err := range s.check(act) {
			if !refusedSaid(err) {
				t.Errorf("round %d: told %v, want the refusal", round, err)
			}
		}
		if err := <-first; !refusedSaid(err) {
			t.Errorf("round %d: the first was told %v", round, err)
		}
		if n := s.logins.Load() - was; n != 1 {
			t.Errorf("round %d: %d logins, want 1", round, n)
		}
		// Back to a live master and sessions on it.
		s.endWithSessions()
		s.refuse.Store(false)
		if errs := s.check(Act(context.Background(), time.Now())); errs[0] != nil {
			t.Fatal(errs[0])
		}
	}
}

// Where logins share nothing (pw ssh, sharing switched off, Windows), each
// signs in, and side by side is the only way to do things at once there:
// once the system has answered, logins start side by side. A refusal is
// kept as it ends, so a call of the same press not yet started then is
// told it and makes no login.
func TestWhereLoginsShareNothingARefusalStopsThoseNotStarted(t *testing.T) {
	var logins atomic.Int32
	var refuse atomic.Bool
	p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		logins.Add(1)
		if refuse.Load() {
			return exec.Command("bash", "-c", slowRefusal)
		}
		return exec.Command("bash", "-c", command)
	}})
	t.Cleanup(p.Shutdown)
	site, err := SSHSite("ada@far.example.com", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.sockFor(site, "") != "" {
		t.Fatal("a stand-in for ssh shares a connection")
	}
	if _, err := p.RunOnce(Act(context.Background(), time.Now()), site, "", []string{"true"}, 10*time.Second, nil); err != nil {
		t.Fatal(err)
	}
	// Side by side once answered: three calls run at once take one call's
	// time.
	at := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.RunOnce(context.Background(), site, "", []string{"sleep", "0.3"}, 10*time.Second, nil)
		}()
	}
	wg.Wait()
	if d := time.Since(at); d > 900*time.Millisecond {
		t.Errorf("three calls at once took %s", d)
	}
	refuse.Store(true)
	act := Act(context.Background(), time.Now())
	if _, err := p.RunOnce(act, site, "", []string{"true"}, 10*time.Second, nil); !refusedSaid(err) {
		t.Fatalf("refused: %v", err)
	}
	was := logins.Load()
	for _, k := range []string{"", "two"} {
		if _, err := p.RunOnce(act, site, k, []string{"true"}, 10*time.Second, nil); !refusedSaid(err) {
			t.Errorf("after the refusal: %v", err)
		}
	}
	if n := logins.Load() - was; n != 0 {
		t.Errorf("%d logins after the refusal, from the same press", n)
	}
}

// The socket a site's logins share is the one ssh itself says it uses
// (%C expanded, ~/.ssh/config applied): none where the site's own options
// turn sharing off, which come before the Studio's.
func TestTheSharedSocketIsWhereSSHPutsIt(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("no ssh")
	}
	// Short, so the socket's name is ssh's %C.
	run, err := os.MkdirTemp("", "s")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(run) })
	dir := t.TempDir()
	conf := filepath.Join(dir, "config")
	os.WriteFile(conf, nil, 0o600)
	env := map[string]string{"XDG_RUNTIME_DIR": run}
	p := New(Options{IndexBase: t.TempDir(), Getenv: func(k string) string { return env[k] }})
	t.Cleanup(p.Shutdown)
	on, _ := SSHSite("ada@far.example.com", 2222, []string{"-F", conf})
	sock := p.sockFor(on, "")
	if !strings.HasPrefix(sock, filepath.Join(run, "activate-studio")+"/") || strings.Contains(sock, "%") {
		t.Errorf("socket %q, want one under the runtime folder with %%C expanded", sock)
	}
	if h, _ := ParseSSHSite(on); !strings.Contains(strings.Join(p.ControlArgs(*h), " "), "%C") {
		t.Errorf("the Studio's ControlPath has no %%C here: %v", p.ControlArgs(*h))
	}
	own, _ := SSHSite("ada@far.example.com", 0, []string{"-F", conf, "-o", "ControlMaster=no"})
	if s := p.sockFor(own, ""); s != "" {
		t.Errorf("socket %q where the site's own options turn sharing off", s)
	}
	env["STUDIO_SSH_SHARE"] = "0"
	if s := p.sockFor(on, ""); s != "" {
		t.Errorf("socket %q with sharing switched off", s)
	}
	cluster := "pw-cluster"
	if s := p.sockFor(cluster, ""); s != "" {
		t.Errorf("socket %q over pw ssh", s)
	}
}

// A login that is through and leaves no master listening (ssh could not
// make its socket, and went on without one) has the site go by the rule of
// one that shares nothing: five calls at once, each quiet for a while
// before its first line, start side by side as on a site that answered,
// not one after another each waiting for a master that does not come.
func TestALoginThroughWithoutAMasterLeavesLoginsSideBySide(t *testing.T) {
	s := newStandIn(t)
	s.broken.Store(true)
	if _, err := s.p.RunOnce(Act(context.Background(), time.Now()), s.site, "", []string{"echo", "x"}, 10*time.Second, nil); err != nil {
		t.Fatal(err)
	}
	// The look for the master ends a little after the first byte.
	time.Sleep(2 * masterLate)
	was := s.logins.Load()
	at := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.p.RunOnce(context.Background(), s.site, "", []string{"sh", "-c", "sleep 1; echo x"}, 20*time.Second, nil); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if d := time.Since(at); d > 2500*time.Millisecond {
		t.Errorf("five quiet calls at once took %s, want about one's time", d)
	}
	if n := s.logins.Load() - was; n != 5 {
		t.Errorf("%d logins, want one each where nothing is shared", n)
	}
	// A refusal there still stops the logins not yet started.
	s.refuse.Store(true)
	act := Act(context.Background(), time.Now())
	if _, err := s.p.RunOnce(act, s.site, "", []string{"true"}, 10*time.Second, nil); !refusedSaid(err) {
		t.Fatalf("refused: %v", err)
	}
	was = s.logins.Load()
	if _, err := s.p.RunOnce(act, s.site, "two", []string{"true"}, 10*time.Second, nil); !refusedSaid(err) {
		t.Errorf("after the refusal: %v", err)
	}
	if n := s.logins.Load() - was; n != 0 {
		t.Errorf("%d logins after the refusal", n)
	}
}

// A path ssh -G prints that a look could not find (%C left as it is, or a
// relative one) is taken as none, so the site shares nothing.
func TestAnUnexpandedControlPathIsNone(t *testing.T) {
	for out, want := range map[string]string{
		"controlmaster auto\ncontrolpath /run/user/1000/activate-studio/abc123\n": "/run/user/1000/activate-studio/abc123",
		"controlmaster auto\ncontrolpath /run/user/1000/activate-studio/%C\n":     "",
		"controlmaster auto\ncontrolpath activate-studio/abc123\n":                "",
		"controlmaster no\ncontrolpath /run/user/1000/activate-studio/abc123\n":   "",
		"controlmaster auto\ncontrolpath none\n":                                  "",
	} {
		if got := sockOfConfig([]byte(out)); got != want {
			t.Errorf("%q: %q, want %q", out, got, want)
		}
	}
}
