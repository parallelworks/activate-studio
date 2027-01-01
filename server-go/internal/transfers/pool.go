package transfers

import (
	"context"
	"io"
	"os/exec"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// PoolRunner is a Runner over the server's shared ssh pool.
type PoolRunner struct{ P *remote.Pool }

func (p PoolRunner) RunOnce(ctx context.Context, site, key string, argv []string, timeout time.Duration, input io.Reader) (remote.Result, error) {
	return p.P.RunOnce(ctx, site, key, argv, timeout, input)
}

// Run sends argv over the session the pool keeps open to the site.
func (p PoolRunner) Run(ctx context.Context, site, key string, argv []string, timeout time.Duration) (remote.Result, error) {
	return p.P.Run(ctx, site, key, argv, timeout)
}

// Command and RemoteShell start a program that signs in on its own,
// after the plan's calls over the pool: a system that refused the sign-in
// since, or did not answer, is not tried again by them
// (remote.Pool.MayTry), whatever press started the transfer. An sftp
// session asks the gate itself, with its call's own context (BeginLogin).
//
// A command's login is one of the pool's tries (remote.Pool.BeginLogin):
// where no login there can ride on one that is through, the transfer's
// commands started at once make one login, and the others wait for it
// and ride on it, or are told its refusal. It is through at the first
// byte the command writes, once the master it made listens, or as it ends
// well; it failed as it ends otherwise, with what ssh said. The login
// begins as the command starts: one made and never started holds nothing.
func (p PoolRunner) Command(site, key string, argv []string) (Cmd, error) {
	if err := p.P.MayTry(remote.Auto(context.Background()), site, key); err != nil {
		return nil, err
	}
	c, err := p.P.Command(site, key, argv)
	if err != nil {
		return nil, err
	}
	h := remote.Hold(c)
	// Data moving on it shows a shared connection works.
	h.Moved = p.P.Heard(site)
	lc := &loginCmd{execCmd: execCmd{h}, p: p.P, site: site, key: key}
	c.Stderr = &lc.said
	return lc, nil
}

// loginCmd is a command whose login is a Login, begun as it starts:
// through at its first byte of output, or as it ends well; failed as it
// ends otherwise.
type loginCmd struct {
	execCmd
	p         *remote.Pool
	site, key string
	l         *remote.Login
	said      tailWriter
}

func (c *loginCmd) SetStderr(w io.Writer) { c.Held.Stderr = io.MultiWriter(w, &c.said) }

func (c *loginCmd) StdoutPipe() (io.ReadCloser, error) {
	r, err := c.Held.StdoutPipe()
	if err != nil {
		return nil, err
	}
	return &firstRead{ReadCloser: r, f: func() { c.l.Reached() }}, nil
}

func (c *loginCmd) Start() error {
	l, err := c.p.BeginLogin(remote.Auto(context.Background()), c.site, c.key)
	if err != nil {
		return err
	}
	c.l = l
	if err := c.Held.Start(); err != nil {
		c.l.Failed("", -1)
		return err
	}
	return nil
}

func (c *loginCmd) Wait() error {
	err := c.Held.Wait()
	if code := exitOf(err); err == nil {
		c.l.Reached()
	} else {
		if c.Held.ProcessState == nil || !c.Held.ProcessState.Exited() {
			code = -1
		}
		c.l.Failed(c.said.String(), code)
	}
	return err
}

// firstRead is r, calling f once at the first byte read from it.
type firstRead struct {
	io.ReadCloser
	f    func()
	once sync.Once
}

func (r *firstRead) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if n > 0 {
		r.once.Do(r.f)
	}
	return n, err
}

// tailWriter keeps the last 4 KB written to it.
type tailWriter struct {
	mu sync.Mutex
	b  []byte
}

func (t *tailWriter) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > 4096 {
		t.b = append([]byte(nil), t.b[len(t.b)-4096:]...)
	}
	return len(p), nil
}

func (t *tailWriter) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}

// Subsystem starts an ssh subsystem (sftp) on a plain ssh site.
func (p PoolRunner) Subsystem(site, key, name string) (Cmd, error) {
	c, err := p.P.Subsystem(site, name)
	if err != nil {
		return nil, err
	}
	h := remote.Hold(c)
	h.Moved = p.P.Heard(site)
	return &execCmd{h}, nil
}

// Heard is what a program riding on site's shared connection that the
// pool does not start (rsync, by its progress) calls as data moves
// (remote.Pool.Heard).
func (p PoolRunner) Heard(site string) func() { return p.P.Heard(site) }

// RemoteShell is how rsync's -e reaches the site.
func (p PoolRunner) RemoteShell(site, key string) ([]string, []string, error) {
	if err := p.P.MayTry(remote.Auto(context.Background()), site, key); err != nil {
		return nil, nil, err
	}
	return p.P.RemoteShell(site, key)
}

// BeginLogin holds and asks the pool's gate for an sftp session's login
// (dialSFTP).
func (p PoolRunner) BeginLogin(ctx context.Context, site, key string) (*remote.Login, error) {
	return p.P.BeginLogin(ctx, site, key)
}

// NoteSaid keeps a refusal or no answer that a program which signed in on
// its own said as it failed (remote.Pool.NoteSaid).
func (p PoolRunner) NoteSaid(site, key, said string, sshEnded bool) {
	p.P.NoteSaid(site, key, said, sshEnded)
}

// execCmd is a command held (remote.Held): its Kill also closes the
// pipes given out and lets go of its error stream within a second, which
// the master of a shared connection to a computer that froze holds for
// 90 s more. So a Stop, a request's end or a grace that ran out ends a
// read, a write or an SFTP session there within about a second.
type execCmd struct{ *remote.Held }

func (c *execCmd) SetStderr(w io.Writer) { c.Held.Stderr = w }
func (c *execCmd) Kill()                 { c.Held.Kill() }

// ExecCmd wraps an exec.Cmd as a Cmd (tests that run commands here).
func ExecCmd(c *exec.Cmd) Cmd { return &execCmd{remote.Hold(c)} }
