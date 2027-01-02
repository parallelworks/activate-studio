//go:build !windows

package transfers

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// anSSHD is an sshd the test runs on a loopback port, as one computer,
// logging each connection.
type anSSHD struct {
	t    *testing.T
	d    *exec.Cmd
	port int
	log  string
	keys string
}

// sshdConnRe is the line sshd writes once for each connection it takes;
// another that names the connection (ssh_dispatch_run_fatal: Connection
// from ..., as one ends before its login) does not count.
var sshdConnRe = regexp.MustCompile(`(?m)Connection from 127\.0\.0\.1 port \d+ on `)

// logins is how many connections it has taken: each a login, refused or
// not, since one riding on a master makes none.
func (s *anSSHD) logins() int {
	b, _ := os.ReadFile(s.log)
	return len(sshdConnRe.FindAll(b, -1))
}

// startAnSSHD starts one taking the key id.pub in dir, with the lines of
// its configuration in conf added. Skipped unless STUDIO_TEST_SSHD=1; run
// it in a network of its own (unshare -rn).
func startAnSSHD(t *testing.T, dir, name string, conf ...string) *anSSHD {
	t.Helper()
	sshd := ""
	for _, p := range []string{"/usr/sbin/sshd", "/usr/local/sbin/sshd"} {
		if _, err := os.Stat(p); err == nil {
			sshd = p
		}
	}
	if sshd == "" {
		t.Skip("no sshd on this host")
	}
	at := filepath.Join(dir, name)
	os.MkdirAll(at, 0o700)
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", filepath.Join(at, "host")).CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen: %v %s", err, out)
	}
	pub, _ := os.ReadFile(filepath.Join(dir, "id.pub"))
	keys := filepath.Join(at, "authorized_keys")
	os.WriteFile(keys, pub, 0o600)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	// A shaped link (shaped_sshd_test.go) is set on a port known first.
	if v := os.Getenv("STUDIO_TEST_SHAPED_PORT"); v != "" && name == "disk" {
		port, _ = strconv.Atoi(v)
	}
	confFile := filepath.Join(at, "sshd.conf")
	logf := filepath.Join(at, "sshd.log")
	os.WriteFile(confFile, []byte(fmt.Sprintf("Port %d\nListenAddress 127.0.0.1\nHostKey %s\nPidFile %s\nAuthorizedKeysFile %s\nPasswordAuthentication no\nKbdInteractiveAuthentication no\nPubkeyAuthentication yes\nUsePAM no\nStrictModes no\nMaxStartups 100\nLogLevel VERBOSE\n",
		port, filepath.Join(at, "host"), filepath.Join(at, "sshd.pid"), keys)+strings.Join(append(conf, ""), "\n")), 0o600)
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
	ready := 0
	for i := 0; i < 100; i++ {
		if c, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port)); err == nil {
			ready = c.LocalAddr().(*net.TCPAddr).Port
			c.Close()
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	// The dial above is a connection too, and sshd writes it down in its
	// own time. Its line is waited for here, so it is in any count a test
	// takes next: a sshd the test stops right away would write it only
	// once let go, among the test's own connections.
	knock := fmt.Sprintf("Connection from 127.0.0.1 port %d on ", ready)
	for end := time.Now().Add(10 * time.Second); ready != 0; time.Sleep(20 * time.Millisecond) {
		if b, _ := os.ReadFile(logf); strings.Contains(string(b), knock) {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("sshd did not write down the first connection to it")
		}
	}
	return &anSSHD{t: t, d: d, port: port, log: logf, keys: keys}
}

// refuse has the sshd refuse the key: it cannot read the keys file.
func (s *anSSHD) refuse() {
	if err := os.Chmod(s.keys, 0); err != nil {
		s.t.Fatal(err)
	}
}

// allow has it take the key again, as once a person puts it right.
func (s *anSSHD) allow() {
	if err := os.Chmod(s.keys, 0o600); err != nil {
		s.t.Fatal(err)
	}
}

// sshdRig is three saved locations on two computers, over plain ssh with
// connection sharing, as the Studio reaches them by default: File drop on
// one, Lab disk and Scratch on the other.
type sshdRig struct {
	s         *Service
	p         *remote.Pool
	box, disk *anSSHD
	data      string
}

// rigExtraEnv is added to the environment the rig's pool reads (a test
// sets it, and puts it back).
var rigExtraEnv map[string]string

// newSSHDRig is the rig, with diskConf added to Lab disk's sshd.
func newSSHDRig(t *testing.T, diskConf ...string) *sshdRig {
	t.Helper()
	if os.Getenv("STUDIO_TEST_SSHD") != "1" {
		t.Skip("set STUDIO_TEST_SSHD=1 to start local sshds")
	}
	dir := t.TempDir()
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", filepath.Join(dir, "id")).CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen: %v %s", err, out)
	}
	r := &sshdRig{box: startAnSSHD(t, dir, "box"), disk: startAnSSHD(t, dir, "disk", diskConf...), data: filepath.Join(dir, "data")}
	os.MkdirAll(filepath.Join(r.data, "f"), 0o755)
	os.MkdirAll(filepath.Join(r.data, "in"), 0o755)
	os.WriteFile(filepath.Join(r.data, "f", "a.txt"), []byte("a"), 0o644)
	os.MkdirAll(filepath.Join(dir, "home", "Downloads"), 0o755)
	os.WriteFile(filepath.Join(dir, "config"), nil, 0o600)
	run, err := os.MkdirTemp("", "xfssh-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(run) })
	env := map[string]string{"XDG_RUNTIME_DIR": run, "HOME": os.Getenv("HOME"), "PATH": os.Getenv("PATH")}
	for k, v := range rigExtraEnv {
		env[k] = v
	}
	p := remote.New(remote.Options{IndexBase: filepath.Join(dir, "pool"), Getenv: func(k string) string { return env[k] }})
	r.p = p
	t.Cleanup(func() {
		p.Shutdown()
		// The masters the test made end, each with its own -O exit.
		socks, _ := filepath.Glob(filepath.Join(run, "activate-studio", "*"))
		for _, sock := range socks {
			exec.Command("ssh", "-F", "/dev/null", "-S", sock, "-O", "exit", "x").Run()
		}
	})
	opts := strings.Join([]string{"-F", filepath.Join(dir, "config"), "-i", filepath.Join(dir, "id"), "-o", "IdentitiesOnly=yes", "-o", "UserKnownHostsFile=" + filepath.Join(dir, "kh"), "-o", "StrictHostKeyChecking=no"}, " ")
	user := os.Getenv("USER") + "@127.0.0.1"
	set := DefaultSettings()
	set.SavedLocations = []SavedLocation{
		{ID: "drop", Label: "File drop", Host: user, Port: r.box.port, Root: r.data, SSHOptions: opts},
		{ID: "disk", Label: "Lab disk", Host: user, Port: r.disk.port, Root: r.data, SSHOptions: opts},
		{ID: "scratch", Label: "Scratch", Host: user, Port: r.disk.port, Root: r.data, SSHOptions: opts},
	}
	r.s = New(Deps{
		IndexBase: filepath.Join(dir, "ix"),
		Getenv:    func(k string) string { return env[k] },
		Runner:    PoolRunner{P: p},
		Shell:     PoolRunner{P: p}.RemoteShell,
		Libraries: func(ctx context.Context, v Viewer) []LibraryLoc { return nil },
		Clusters:  func(ctx context.Context, v Viewer) ([]string, error) { return nil, nil },
		Settings:  &MemorySettings{S: set},
		Index:     &recIndex{},
		Home:      filepath.Join(dir, "home"),
	})
	return r
}

// settledLogins is each computer's logins once the counts stand still.
func (r *sshdRig) settledLogins() (box, disk int) {
	box, disk = r.box.logins(), r.disk.logins()
	for i := 0; i < 20; i++ {
		time.Sleep(50 * time.Millisecond)
		if b, d := r.box.logins(), r.disk.logins(); b != box || d != disk {
			box, disk, i = b, d, 0
		}
	}
	return box, disk
}

// Over real sshds, each press asks only the computers it names, and the
// list asks the one that refused no more after its first answer. Run in
// a network of its own: STUDIO_TEST_SSHD=1 unshare -rn go test -run
// TestEachPressOverRealSSHD -v ./internal/transfers
func TestEachPressOverRealSSHD(t *testing.T) {
	r := newSSHDRig(t)
	r.box.refuse()
	pull := filepath.Join(t.TempDir(), "copy")
	os.MkdirAll(pull, 0o755)
	presses := []struct {
		name  string
		names bool // it names the refusing computer's location
		f     func() error
	}{
		{"Transfers opened (the list)", false, func() error { r.s.Locations(press(), single); return nil }},
		{"Transfers opened again", false, func() error { r.s.Locations(press(), single); return nil }},
		{"Lab disk chosen (a browse)", false, func() error { _, err := r.s.Browse(press(), single, "saved:disk", nil); return err }},
		{"the movers, Lab disk to Scratch", false, func() error { _, err := r.s.Movers(press(), single, "saved:disk", "saved:scratch"); return err }},
		{"a plan, Lab disk to Scratch", false, func() error {
			_, err := r.s.Plan(press(), single, req(ActionCopy, "saved:disk", []string{"f"}, "saved:scratch", "in"))
			return err
		}},
		{"Update now of a copy of Lab disk", false, func() error {
			_, err := r.s.Pull(press(), single, PullRequest{Location: "saved:disk", Path: "f", LibraryID: "copy", Label: "Copy", Dir: pull})
			return err
		}},
		{"Transfers opened a third time", false, func() error { r.s.Locations(press(), single); return nil }},
		{"File drop chosen (a browse)", true, func() error { r.s.Browse(press(), single, "saved:drop", nil); return nil }},
	}
	t.Logf("%-36s %s  %s", "press", "logins at the refusing computer", "at the other")
	for i, p := range presses {
		b0, d0 := r.settledLogins()
		if err := p.f(); err != nil {
			t.Fatalf("%s: %v", p.name, err)
		}
		b1, d1 := r.settledLogins()
		t.Logf("%-36s %d  %d", p.name, b1-b0, d1-d0)
		want := 0
		if p.names || i == 0 {
			// The first list asks a computer it has no answer from.
			want = 1
		}
		if b1-b0 != want {
			t.Errorf("%s: %d logins at the refusing computer, want %d", p.name, b1-b0, want)
		}
	}
	ls := r.s.Locations(press(), single)
	if l := byID(ls, "saved:drop"); l.Available || !strings.Contains(l.Why, "Permission denied") {
		t.Errorf("the refusing location: %+v", l)
	}
	for _, id := range []string{"saved:disk", "saved:scratch"} {
		if l := byID(ls, id); !l.Available {
			t.Errorf("%s: %+v", id, l)
		}
	}

	// The key is put right. The list still has File drop as refused, and
	// asks nobody; choosing it asks once, and finds it.
	r.box.allow()
	b0, _ := r.settledLogins()
	if l := byID(r.s.Locations(press(), single), "saved:drop"); l.Available || !strings.Contains(l.Why, "Permission denied") {
		t.Errorf("the list once the key is right: %+v", l)
	}
	b1, _ := r.settledLogins()
	if _, err := r.s.Browse(press(), single, "saved:drop", nil); err != nil {
		t.Errorf("choosing File drop once the key is right: %v", err)
	}
	b2, _ := r.settledLogins()
	l := byID(r.s.Locations(press(), single), "saved:drop")
	b3, _ := r.settledLogins()
	t.Logf("key put right: the list %d logins, still refused; File drop chosen %d, listed; the next list %d, available %v", b1-b0, b2-b1, b3-b2, l.Available)
	if b1 != b0 || b2-b1 != 1 || !l.Available || l.Why != "" {
		t.Errorf("key put right: list %d, chosen %d, next list %d, %+v", b1-b0, b2-b1, b3-b2, l)
	}
}

// The list with one computer that does not answer (its sshd stopped: the
// connection is taken, and nothing is said) takes no longer than its wait,
// and shows the locations of the other as they are.
func TestTheListWithAComputerThatDoesNotAnswerOverRealSSHD(t *testing.T) {
	r := newSSHDRig(t)
	// The rig's own check that the sshd listens is one connection.
	b0, _ := r.settledLogins()
	r.box.d.Process.Signal(syscall.SIGSTOP)
	for i := 0; i < 3; i++ {
		t0 := time.Now()
		ls := r.s.Locations(press(), single)
		took := time.Since(t0)
		t.Logf("list %d: %v; File drop available %v, why %q", i+1, took.Round(time.Millisecond), byID(ls, "saved:drop").Available, byID(ls, "saved:drop").Why)
		if took > 4*time.Second {
			t.Errorf("list %d took %v", i+1, took)
		}
		for _, id := range []string{"saved:disk", "saved:scratch"} {
			if l := byID(ls, id); !l.Available {
				t.Errorf("list %d, %s: %+v", i+1, id, l)
			}
		}
		if byID(ls, "saved:drop").Available {
			t.Errorf("list %d: the quiet location is available", i+1)
		}
	}
	// Once its ask has ended, the list says what it was told.
	time.Sleep(probeWait + time.Second)
	t0 := time.Now()
	l := byID(r.s.Locations(press(), single), "saved:drop")
	t.Logf("list after %v: %v; File drop available %v, why %q", probeWait+time.Second, time.Since(t0).Round(time.Millisecond), l.Available, l.Why)
	if l.Available || l.Why == "" {
		t.Errorf("after its ask ended: %+v", l)
	}
	// Within the minute it is not asked again: once the sshd goes on, it
	// has taken the one connection of one ask for all those lists. The
	// ask's calls after its time was up start no ssh.
	for i := 0; i < 3; i++ {
		r.s.Locations(press(), single)
	}
	r.box.d.Process.Signal(syscall.SIGCONT)
	b, _ := r.settledLogins()
	b -= b0
	t.Logf("the quiet computer took %d connections for seven lists", b)
	if b > 1 {
		t.Errorf("the quiet computer took %d connections for seven lists, more than one ask makes", b)
	}
	// A plan from it, stopped again, says what to do as for a computer
	// that timed out, though its ask ended before ssh said so.
	r.box.d.Process.Signal(syscall.SIGSTOP)
	_, err := r.s.Plan(press(), single, req(ActionCopy, "saved:drop", []string{"f"}, "saved:scratch", "in"))
	r.box.d.Process.Signal(syscall.SIGCONT)
	t.Logf("a plan from it: %v", err)
	if msg := messageOf(err); !strings.Contains(msg, "did not answer in 10 seconds") || !strings.Contains(msg, "Make the plan again once it answers") {
		t.Errorf("a plan from the quiet computer: %q", msg)
	}
}
