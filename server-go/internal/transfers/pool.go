package transfers

import (
	"context"
	"io"
	"os/exec"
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
func (p PoolRunner) Command(site, key string, argv []string) (Cmd, error) {
	if err := p.P.MayTry(remote.Auto(context.Background()), site, key); err != nil {
		return nil, err
	}
	c, err := p.P.Command(site, key, argv)
	if err != nil {
		return nil, err
	}
	return &execCmd{c}, nil
}

// Subsystem starts an ssh subsystem (sftp) on a plain ssh site.
func (p PoolRunner) Subsystem(site, key, name string) (Cmd, error) {
	c, err := p.P.Subsystem(site, name)
	if err != nil {
		return nil, err
	}
	return &execCmd{c}, nil
}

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

type execCmd struct{ *exec.Cmd }

func (c *execCmd) SetStderr(w io.Writer) { c.Cmd.Stderr = w }
func (c *execCmd) Kill() {
	if c.Cmd.Process != nil {
		c.Cmd.Process.Kill()
	}
}

// ExecCmd wraps an exec.Cmd as a Cmd (tests that run commands here).
func ExecCmd(c *exec.Cmd) Cmd { return &execCmd{c} }
