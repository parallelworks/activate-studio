package remote

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// loginStand is a host whose every login is a new one, with the groups
// groups(n) gives the nth: each session's commands print its login's
// number and groups.
type loginStand struct {
	mu    sync.Mutex
	born  map[int]time.Time
	cmds  map[int]*exec.Cmd
	n     int
	delay string
}

func (s *loginStand) pool(t *testing.T, groups func(int) string) *Pool {
	s.born, s.cmds = map[int]time.Time{}, map[int]*exec.Cmd{}
	p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.n++
		c := exec.Command("bash", "-c", "sleep "+s.delay+"; exec bash -c \"$0\"", command)
		c.Env = append(os.Environ(), "STAND_LOGIN="+strconv.Itoa(s.n), "STAND_GROUPS="+groups(s.n))
		s.born[s.n] = time.Now()
		s.cmds[s.n] = c
		return c
	}})
	t.Cleanup(p.Shutdown)
	return p
}

// read is one reading as the person: the login it ran on and its groups.
func (s *loginStand) read(p *Pool, cmd string, limit time.Duration) (int, string, error) {
	r, err := p.Run(AsPersonReading(context.Background()), "cluster", "k", []string{"bash", "-c", cmd}, limit)
	if err != nil {
		return 0, "", err
	}
	f := strings.Fields(r.Stdout)
	if len(f) != 2 {
		return 0, "", fmt.Errorf("answer %q, code %d, %q", r.Stdout, r.Code, r.Stderr)
	}
	n, _ := strconv.Atoi(f[0])
	return n, f[1], nil
}

var syscallZero = syscall.Signal(0)

// alive is whether login n's session still runs.
func (s *loginStand) alive(n int) bool {
	s.mu.Lock()
	c := s.cmds[n]
	s.mu.Unlock()
	return c != nil && c.Process != nil && c.Process.Signal(syscallZero) == nil
}

func (s *loginStand) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.n
}

func (s *loginStand) running() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.cmds {
		if c.Process != nil && c.Process.Signal(syscallZero) == nil {
			n++
		}
	}
	return n
}

func withLoginAge(t *testing.T, d time.Duration) {
	saved := personLoginAge
	personLoginAge = d
	t.Cleanup(func() { personLoginAge = saved })
}

const standRead = `echo "$STAND_LOGIN $STAND_GROUPS"`

// A person's groups that change on the system, both ways, under readings
// made all along: no reading is made over a login older than its age, so
// each change is read within it, and both are seen.
func TestAGroupChangeIsReadWithinTheLoginsAge(t *testing.T) {
	age := time.Second
	withLoginAge(t, age)
	s := &loginStand{delay: "0.2"}
	p := s.pool(t, func(n int) string {
		if n%2 == 1 {
			return "lab"
		}
		return "none"
	})
	seen := map[string]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	end := time.Now().Add(4500 * time.Millisecond)
	for w := 0; w < 3; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for time.Now().Before(end) {
				t0 := time.Now()
				n, g, err := s.read(p, standRead, 10*time.Second)
				if err != nil {
					t.Errorf("a reading: %v", err)
					return
				}
				s.mu.Lock()
				born := s.born[n]
				s.mu.Unlock()
				if old := t0.Sub(born); old > age+50*time.Millisecond {
					t.Errorf("a reading made over login %d, %s old", n, old.Round(10*time.Millisecond))
				}
				mu.Lock()
				seen[g] = true
				mu.Unlock()
				time.Sleep(50 * time.Millisecond)
			}
		}()
	}
	wg.Wait()
	if !seen["lab"] || !seen["none"] || s.count() < 4 {
		t.Errorf("groups seen %v over %d logins", seen, s.count())
	}
}

// A reading that runs over its login's age finishes on it, within its own
// limit, while the next login takes the readings after it; the old login
// then ends. A reading at the change does not wait for the next login.
func TestAReadingRunsOverTheChange(t *testing.T) {
	age := time.Second
	withLoginAge(t, age)
	s := &loginStand{delay: "0.5"}
	p := s.pool(t, func(n int) string { return "g" + strconv.Itoa(n) })
	if n, _, err := s.read(p, standRead, 10*time.Second); err != nil || n != 1 {
		t.Fatalf("first: %d %v", n, err)
	}
	s.mu.Lock()
	born1 := s.born[1]
	s.mu.Unlock()
	time.Sleep(time.Until(born1.Add(age * 17 / 20)))
	t0 := time.Now()
	n, _, err := s.read(p, standRead, 10*time.Second)
	t.Logf("a reading at the change, the next login taking 0.5 s: %s", time.Since(t0).Round(time.Millisecond))
	if err != nil || n != 1 || time.Since(t0) > 300*time.Millisecond {
		t.Errorf("a reading at the change: login %d %v after %s", n, err, time.Since(t0))
	}
	long := make(chan string, 1)
	go func() {
		n, _, err := s.read(p, "sleep 0.8; "+standRead, 10*time.Second)
		long <- fmt.Sprint(n, err)
	}()
	time.Sleep(time.Until(born1.Add(age + 100*time.Millisecond)))
	if n, _, err := s.read(p, standRead, 10*time.Second); err != nil || n != 2 {
		t.Errorf("a reading past the age: login %d %v", n, err)
	}
	if got := <-long; got != "1 <nil>" {
		t.Errorf("the reading over the change: %s", got)
	}
	for end := time.Now().Add(3 * time.Second); s.alive(1) && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
	}
	if s.alive(1) {
		t.Error("the old login did not end")
	}
}

// No login is made for someone who does nothing, and none is left behind
// after a hundred changes.
func TestNoLoginIsLeftBehind(t *testing.T) {
	age := 150 * time.Millisecond
	withLoginAge(t, age)
	s := &loginStand{delay: "0"}
	p := s.pool(t, func(int) string { return "lab" })
	for s.count() < 100 {
		if _, _, err := s.read(p, standRead, 10*time.Second); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(age + 1500*time.Millisecond)
	made := s.count()
	if r := s.running(); r != 0 {
		t.Errorf("%d of %d logins still running", r, made)
	}
	time.Sleep(3 * age)
	if n := s.count(); n != made {
		t.Errorf("%d logins made with nothing asked", n-made)
	}
}

// Over plain ssh, a person's login has a shared connection of its own,
// named for it and kept 15 s past its last session; every other session's
// options and socket are as before.
func TestAPersonsLoginHasItsOwnConnection(t *testing.T) {
	// A folder of its own under /tmp: one under a long TMPDIR leaves no
	// room in a socket's path, and the Studio's fallback is taken.
	xdg, err := os.MkdirTemp("/tmp", "x")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(xdg) })
	p := New(Options{Getenv: func(k string) string {
		if k == "XDG_RUNTIME_DIR" {
			return xdg
		}
		return ""
	}, IndexBase: t.TempDir()})
	t.Cleanup(p.Shutdown)
	site := SSHScheme + "ada@cluster.example"
	plain, err := p.SSHArgv(site, "true")
	if err != nil {
		t.Fatal(err)
	}
	h, _ := ParseSSHSite(site)
	shared := p.ControlArgs(*h)
	if len(shared) != 6 || !strings.HasPrefix(shared[3], `ControlPath="`+filepath.Join(xdg, "activate-studio")+"/") {
		t.Fatalf("the shared connection: %q", shared)
	}
	want := append(append([]string{"-T", "-o", "BatchMode=yes", "-o", "ConnectTimeout=15", "-o", "ServerAliveInterval=30", "-o", "Compression=yes"},
		"-o", "ControlMaster=auto", "-o", shared[3], "-o", "ControlPersist=600"), "ada@cluster.example", "true")
	if strings.Join(plain, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("an ordinary session's ssh: %q", plain)
	}
	a, _ := p.personSSHArgv(site, "true", "l1")
	b, _ := p.personSSHArgv(site, "true", "l2")
	path := func(argv []string) string {
		for _, x := range argv {
			if strings.HasPrefix(x, "ControlPath=") {
				return x
			}
		}
		return ""
	}
	if path(a) == "" || path(a) == path(b) || path(a) == path(plain) || !strings.Contains(strings.Join(a, " "), "ControlPersist=15") {
		t.Errorf("a person's logins: %q and %q", a, b)
	}
}
