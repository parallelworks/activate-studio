//go:build !windows

package transfers

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// A transfer's mover that signs in on its own (a streamed command, rsync's
// -e) does not try a system the pool knows refused the sign-in: it is told
// what that try was told. (An sftp session asks the gate with its own
// call's context: TestAnSFTPOnlyHostThatRefusedIsTriedByAPressOnly.)
func TestAMoverOfItsOwnTriesNoSystemThatRefused(t *testing.T) {
	var logins atomic.Int32
	p := remote.New(remote.Options{IndexBase: t.TempDir(), Getenv: func(string) string { return "" }, Spawn: func(site, key, command string) *exec.Cmd {
		logins.Add(1)
		return exec.Command("bash", "-c", "echo 'ada@far.example.com: Permission denied (publickey).' >&2; exit 255")
	}})
	t.Cleanup(p.Close)
	site, err := remote.SSHSite("ada@far.example.com", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	run := PoolRunner{P: p}
	// Before any refusal each starts (nothing is run here).
	if _, err := run.Command(site, "", []string{"true"}); err != nil {
		t.Fatalf("Command before a refusal: %v", err)
	}
	if _, _, err := run.RemoteShell(site, ""); err != nil {
		t.Fatalf("RemoteShell before a refusal: %v", err)
	}
	if _, err := run.RunOnce(remote.Act(context.Background(), time.Now()), site, "", []string{"true"}, 10*time.Second, nil); err == nil {
		t.Fatal("the refused login went through")
	}
	was := logins.Load()
	refused := func(what string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "Permission denied") {
			t.Errorf("%s after the refusal: %v, want what the try was told", what, err)
		}
	}
	_, err = run.Command(site, "", []string{"true"})
	refused("Command", err)
	_, _, err = run.RemoteShell(site, "")
	refused("RemoteShell", err)
	if n := logins.Load(); n != was {
		t.Errorf("%d more logins", n-was)
	}
}

// gatedSFTP is an account that takes SFTP only, whose sftp logins go
// through a real pool's gate, and are refused while refuse is set.
type gatedSFTP struct {
	*sftpRunner
	run    PoolRunner
	refuse atomic.Bool
	logins atomic.Int32
	// slow, when set, holds a refused login until it is closed.
	slow chan struct{}
}

func (g *gatedSFTP) Subsystem(site, key, name string) (Cmd, error) {
	g.logins.Add(1)
	if g.refuse.Load() {
		return &refusedCmd{wait: g.slow, said: "drop@sftp.example.com: Permission denied (publickey).\n"}, nil
	}
	return g.sftpRunner.Subsystem(site, key, name)
}

func (g *gatedSFTP) BeginLogin(ctx context.Context, site, key string) (*remote.Login, error) {
	return g.run.BeginLogin(ctx, site, key)
}

func (g *gatedSFTP) NoteSaid(site, key, said string, sshEnded bool) {
	g.run.NoteSaid(site, key, said, sshEnded)
}

// refusedCmd is ssh whose login was refused: it says so on standard error
// and ends, having started no sftp server.
type refusedCmd struct {
	wait   chan struct{}
	said   string
	errw   io.Writer
	outR   *io.PipeReader
	outW   *io.PipeWriter
	done   chan struct{}
	killed sync.Once
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }
func (discard) Close() error                { return nil }

func (c *refusedCmd) StdinPipe() (io.WriteCloser, error) { return discard{}, nil }
func (c *refusedCmd) StdoutPipe() (io.ReadCloser, error) {
	c.outR, c.outW = io.Pipe()
	return c.outR, nil
}
func (c *refusedCmd) SetStderr(w io.Writer) { c.errw = w }
func (c *refusedCmd) Start() error {
	c.done = make(chan struct{})
	go func() {
		if c.wait != nil {
			<-c.wait
		}
		io.WriteString(c.errw, c.said)
		c.outW.Close()
		close(c.done)
	}()
	return nil
}
func (c *refusedCmd) Wait() error {
	<-c.done
	return exit255{}
}

// exit255 is how ssh ends when it could not sign in.
type exit255 struct{}

func (exit255) Error() string { return "exit status 255" }
func (exit255) ExitCode() int { return 255 }
func (c *refusedCmd) Kill()   { c.killed.Do(func() { c.outW.Close() }) }

func gatedSFTPFS(t *testing.T) (*RemoteFS, *gatedSFTP, *remote.Pool) {
	t.Helper()
	fs, run, _ := sftpFS(t)
	write(t, filepath.Join(fs.Dir, "a.txt"), "alpha")
	p := remote.New(remote.Options{IndexBase: t.TempDir(), Getenv: func(string) string { return "" }, Spawn: func(site, key, command string) *exec.Cmd {
		t.Error("the pool started a login of its own")
		return exec.Command("false")
	}})
	t.Cleanup(p.Close)
	g := &gatedSFTP{sftpRunner: run, run: PoolRunner{P: p}}
	fs.R = g
	return fs, g, p
}

func readAll(ctx context.Context, fs *RemoteFS) (string, error) {
	rc, err := fs.Read(ctx, "a.txt")
	if err != nil {
		return "", err
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	return string(b), err
}

// On a host that takes SFTP only, a refused sign-in is kept: the page's
// own reads make no login there, a press makes one, and once it goes
// through the page reads again.
func TestAnSFTPOnlyHostThatRefusedIsTriedByAPressOnly(t *testing.T) {
	fs, g, p := gatedSFTPFS(t)
	press := func() context.Context { return remote.Act(context.Background(), time.Now()) }
	page := remote.Auto(context.Background())
	g.refuse.Store(true)
	if _, err := readAll(press(), fs); err == nil || !strings.Contains(err.Error(), "Permission denied") {
		t.Fatalf("a press, refused: %v", err)
	}
	if n := g.logins.Load(); n != 1 {
		t.Fatalf("a press, refused: %d logins, want 1", n)
	}
	if _, ok := p.Unreached(fs.SiteID, ""); !ok {
		t.Fatal("the refusal is not kept in the gate")
	}
	for i := range 2 {
		if _, err := readAll(page, fs); err == nil || !strings.Contains(err.Error(), "Permission denied") {
			t.Errorf("the page's read %d: %v, want what the try was told", i+1, err)
		}
	}
	if n := g.logins.Load(); n != 1 {
		t.Errorf("the page's reads, twice: %d logins in all, want 1", n)
	}
	// Put right: a press tries, and then the page reads.
	g.refuse.Store(false)
	if got, err := readAll(press(), fs); err != nil || got != "alpha" {
		t.Fatalf("a press, put right: %q %v", got, err)
	}
	if n := g.logins.Load(); n != 2 {
		t.Errorf("a press, put right: %d logins in all, want 2", n)
	}
	if _, ok := p.Unreached(fs.SiteID, ""); ok {
		t.Error("the gate still keeps the refusal after a session went through")
	}
	if got, err := readAll(page, fs); err != nil || got != "alpha" {
		t.Errorf("the page's read after: %q %v", got, err)
	}
}

// Two sessions opened at once on a host not yet answered make one login:
// the second waits for the first, and is told what it was told.
func TestTwoSFTPSessionsAtOnceMakeOneLogin(t *testing.T) {
	fs, g, _ := gatedSFTPFS(t)
	g.refuse.Store(true)
	g.slow = make(chan struct{})
	at := remote.Act(context.Background(), time.Now())
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range 2 {
		wg.Go(func() { _, errs[i] = readAll(at, fs) })
	}
	time.Sleep(300 * time.Millisecond)
	close(g.slow)
	wg.Wait()
	for i, err := range errs {
		if err == nil || !strings.Contains(err.Error(), "Permission denied") {
			t.Errorf("session %d: %v", i+1, err)
		}
	}
	if n := g.logins.Load(); n != 1 {
		t.Errorf("%d logins, want 1", n)
	}
}

// helperRunner runs every command as script, here, and keeps what it said
// in a real pool's gate.
type helperRunner struct {
	run    PoolRunner
	script string
}

func (h helperRunner) RunOnce(ctx context.Context, site, key string, argv []string, timeout time.Duration, input io.Reader) (remote.Result, error) {
	return remote.Result{}, errors.New("not used")
}

func (h helperRunner) Command(site, key string, argv []string) (Cmd, error) {
	return &execCmd{exec.Command("bash", "-c", h.script)}, nil
}

func (h helperRunner) NoteSaid(site, key, said string, sshEnded bool) {
	h.run.NoteSaid(site, key, said, sshEnded)
}

func helperFS(t *testing.T, site, script string) (*RemoteFS, *remote.Pool) {
	t.Helper()
	p := remote.New(remote.Options{IndexBase: t.TempDir(), Getenv: func(string) string { return "" }})
	t.Cleanup(p.Close)
	return &RemoteFS{R: helperRunner{run: PoolRunner{P: p}, script: script}, SiteID: site, Dir: "/data", Name: "Box"}, p
}

// A write whose helper ends 1 saying "Connection timed out" (a network
// folder there that did not answer) leaves the system reached: over ssh
// only ssh's own exit 255 counts. The same words with 255 do.
func TestAWriteHelpersOwnTimeoutIsNoRefusal(t *testing.T) {
	site, _ := remote.SSHSite("ada@far.example.com", 0, nil)
	for _, c := range []struct {
		code int
		kept bool
	}{{1, false}, {255, true}} {
		fs, p := helperFS(t, site, "cat >/dev/null; echo 'write: /net/scratch/a.txt: Connection timed out' >&2; exit "+itoa(c.code))
		if _, err := fs.Write(context.Background(), "a.txt", strings.NewReader("alpha"), 0, 0o644); err == nil {
			t.Fatalf("exit %d: the write went through", c.code)
		}
		_, kept := p.Unreached(site, "")
		if kept != c.kept {
			t.Errorf("exit %d: kept as not reached %v, want %v", c.code, kept, c.kept)
		}
		if may := p.MayTry(remote.Auto(context.Background()), site, "") == nil; may == c.kept {
			t.Errorf("exit %d: the page may try it %v", c.code, may)
		}
	}
}

// Over pw ssh the words decide, but not for a command that had begun to
// answer: it was signed in.
func TestOverPwSSHACommandThatAnsweredIsNoRefusal(t *testing.T) {
	for _, c := range []struct {
		name, script string
		kept         bool
	}{
		{"answered", "echo banner; echo 'Connection reset by peer' >&2; exit 1", false},
		{"nothing came", "echo 'Connection reset by peer' >&2; exit 1", true},
	} {
		fs, p := helperFS(t, "gpu-cluster", c.script)
		if rc, err := fs.Read(context.Background(), "a.txt"); err == nil {
			rc.Close()
			t.Fatalf("%s: the read went through", c.name)
		}
		if _, kept := p.Unreached("gpu-cluster", ""); kept != c.kept {
			t.Errorf("%s: kept as not reached %v, want %v", c.name, kept, c.kept)
		}
	}
}

// rsync's remote shell: the far rsync's own lines are not ssh's, and a run
// that moved files was signed in.
func TestTheFarRsyncsOwnTimeoutIsNoRefusal(t *testing.T) {
	site, _ := remote.SSHSite("ada@far.example.com", 0, nil)
	far := "rsync: [receiver] write failed on \"/net/scratch/a.txt\": Connection timed out (110)\nrsync error: error in file IO (code 11) at receiver.c(381)\n"
	ssh := "ssh: connect to host far.example.com port 22: Connection timed out\n"
	for _, c := range []struct {
		name, said  string
		moved, kept bool
	}{
		{"the far rsync's, after files moved", far, true, false},
		{"the far rsync's, nothing moved", far, false, false},
		{"ssh's, after files moved", ssh, true, false},
		{"ssh's, nothing moved", ssh, false, true},
	} {
		p := remote.New(remote.Options{IndexBase: t.TempDir(), Getenv: func(string) string { return "" }})
		noteRsh(PoolRunner{P: p}, site, "", c.said, c.moved)
		if _, kept := p.Unreached(site, ""); kept != c.kept {
			t.Errorf("%s: kept as not reached %v, want %v", c.name, kept, c.kept)
		}
		p.Close()
	}
}
