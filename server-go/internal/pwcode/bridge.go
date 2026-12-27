package pwcode

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/memlimit"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwssh"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// A pw code daemon on another machine is reached the way `pw code attach`
// reaches it: `pw ssh <resource> pw code daemon proxy --ensure` bridges the
// ssh session's stdio to that machine's daemon socket (starting the daemon
// when none runs), and the daemon's HTTP API is spoken over the pipe. One
// keep-alive connection per viewer and machine carries every request, one
// at a time, so only the first pays for the ssh setup. The viewer's
// platform key authenticates `pw ssh`.

// IdleTimeout is how long an unused bridge stays open.
const IdleTimeout = 10 * time.Minute

// SweepEvery is how often idle bridges are looked for.
const SweepEvery = 60 * time.Second

type bridges struct {
	s  *Service
	mu sync.Mutex
	m  map[string]*bridge
	// spawn makes the command whose stdio is the pipe (a test seam).
	spawn func(resource, key string) *exec.Cmd
	// spawnRead is spawn without starting the daemon where none runs.
	spawnRead func(resource, key string) *exec.Cmd
	// command makes a pw ssh that runs a command on resource.
	command func(resource, key, remote string) *exec.Cmd
	// targets is the flags that start a daemon on the Studio's platform,
	// by viewer and machine (target).
	targets map[string]startTarget
}

type startTarget struct {
	flags string
	// other is the platform pw is signed in to there, where it is not
	// signed in to the Studio's.
	other string
	// unread says why pw there did not list its sign-ins, so the Studio
	// does not know which platform it would start a daemon on.
	unread string
	at     time.Time
}

type bridge struct {
	id       string
	resource string
	spawn    func(ctx context.Context) (*exec.Cmd, error)
	// allowed refuses a daemon that is not on the Studio's platform; nil
	// asks nothing.
	allowed func(ctx context.Context, st *jsonv.Object) error

	// reqMu makes requests take turns on the one connection (maxSockets 1).
	reqMu sync.Mutex

	mu     sync.Mutex
	last   time.Time
	stderr string
	conn   *pipeConn
	rd     *bufio.Reader
	dead   bool
}

func newBridges(s *Service) *bridges {
	b := &bridges{s: s, m: map[string]*bridge{}}
	b.spawnRead = b.proxy("pw code daemon proxy")
	b.command = func(resource, key, remote string) *exec.Cmd { return b.proxy(remote)(resource, key) }
	b.targets = map[string]startTarget{}
	return b
}

// command is the one that bridges to r's daemon. One started for it is
// started on the Studio's platform, whatever platform pw's current context
// there is on.
func (r *remoteClient) command(ctx context.Context) (*exec.Cmd, error) {
	bs := r.s.bridges
	bs.mu.Lock()
	spawn, read := bs.spawn, bs.spawnRead
	bs.mu.Unlock()
	if r.read {
		return read(r.resource, r.key), nil
	}
	if spawn != nil {
		return spawn(r.resource, r.key), nil
	}
	t, err := r.s.target(ctx, daemonAt{resource: r.resource, key: r.key})
	if err != nil {
		return nil, err
	}
	if t.other != "" || t.unread != "" {
		// Nothing is started there; one running is used if it is on the
		// Studio's platform all the same.
		return read(r.resource, r.key), nil
	}
	return bs.proxy(remoteCode("daemon proxy --ensure", t))(r.resource, r.key), nil
}

// remoteCode is the pw command run on a cluster for its daemon: the pw
// first on the login's PATH there, with its own state folder, and the
// flags that put a daemon it starts on the Studio's platform (t). The
// bridge reaches the daemon with it, and the Studio's terminal opens piko
// on a chat there with it (TerminalThere), so the two take the same pw,
// state folder and flags, and the terminal joins the session that daemon
// holds instead of starting another.
func remoteCode(args string, t startTarget) string {
	return "pw code " + args + t.flags
}

// TerminalThere is the Studio's terminal on a chat a cluster's daemon
// holds: pw ssh to resource as the person (key), with a terminal, running
// pw code -r id there (remoteCode). piko's screen then runs on the
// cluster, as the person, never on the Studio's host. It is given only
// where the Studio has read how the bridge starts that daemon (target) and
// it is on the Studio's platform; otherwise ok is false, and nothing is run
// to find out. id must be a route id, which no shell reads as more than
// one word, and it is quoted all the same.
func (s *Service) TerminalThere(resource, key, id string) (cmd *exec.Cmd, ok bool) {
	if !IsRouteID(id) || resource == "" || key == "" {
		return nil, false
	}
	bs := s.bridges
	bs.mu.Lock()
	t, read := bs.targets[daemonAt{resource: resource, key: key}.id()+"|"+s.p.StudioHost()]
	bs.mu.Unlock()
	if !read || t.other != "" || t.unread != "" {
		return nil, false
	}
	return bs.pwSSH(resource, key, remoteCode("-r "+remote.ShQuote(id), t), true), true
}

// target is the flags that start a daemon at on the Studio's platform: the
// context of pw's there that is on it, and its host. They are read from pw
// there once an hour.
func (s *Service) target(ctx context.Context, at daemonAt) (startTarget, error) {
	host := s.p.StudioHost()
	id := at.id() + "|" + host
	bs := s.bridges
	bs.mu.Lock()
	t, ok := bs.targets[id]
	bs.mu.Unlock()
	if ok && (t.other == "" && t.unread == "" && time.Since(t.at) < time.Hour || time.Since(t.at) < time.Minute) {
		return t, nil
	}
	out, err := s.run(ctx, at, remote.Sh(contextsScript))
	if d := pwssh.Of(err); d != nil {
		return t, droppedError(d)
	}
	if err != nil {
		return t, &DaemonError{Message: err.Error(), Unreached: true, Site: at.resource}
	}
	names, current, unread := contextsListed(out)
	t = startTarget{at: time.Now()}
	if unread != "" {
		t.unread = "pw on " + remote.ShortName(at.resource) + " did not list its sign-ins: " + unread + ". Run pw context ls there to see why."
	} else if host != "" && platform.NormalizeHost(host) != "" {
		name := ""
		if names[current] == host {
			name = current
		} else {
			for n, h := range names {
				if h == host && (name == "" || n < name) {
					name = n
				}
			}
		}
		switch {
		case name != "":
			t.flags = " --context " + remote.ShellWord(name) + " --platform-host " + host
		case len(names) == 0:
			// Not signed in there yet.
			t.flags = " --platform-host " + host
		default:
			t.other = signedThere(names, current)
		}
	}
	bs.mu.Lock()
	bs.targets[id] = t
	bs.mu.Unlock()
	return t, nil
}

// proxy is the command that bridges to a resource's daemon with remote.
// Without a key it names the context of pw's on the Studio's platform
// (platform.PlatformFlags); where pw has contexts and none is on it, the
// command does not start, and Start says why.
func (b *bridges) proxy(remote string) func(resource, key string) *exec.Cmd {
	return func(resource, key string) *exec.Cmd { return b.pwSSH(resource, key, remote, false) }
}

// pwSSH is pw ssh to resource running remote there, as key's person, with
// a terminal where tty: the one command the bridge and the terminal build.
func (b *bridges) pwSSH(resource, key, remote string, tty bool) *exec.Cmd {
	s := b.s
	flags, refused := s.p.PlatformFlags(key)
	args := append([]string{"ssh"}, flags...)
	if tty {
		args = append(args, "-t")
	}
	cmd := exec.Command(s.p.CLI(), append(args, resource, remote)...)
	cmd.Env = s.p.Environ(map[string]string{"PW_API_KEY": key})
	if refused != nil {
		cmd.Err = refused
	}
	return cmd
}

// signedThere is the platform pw on a machine is signed in to, where none
// of its contexts is on the Studio's: its current context's, else the
// first by name's, else "another platform".
func signedThere(names map[string]string, current string) string {
	if h := names[current]; h != "" {
		return h
	}
	first := ""
	for n, h := range names {
		if h != "" && (first == "" || n < first) {
			first = n
		}
	}
	if first != "" {
		return names[first]
	}
	return "another platform"
}

// platformHost is the Studio's platform as pw's --platform-host names it
// (platform.CLIHost), or "".
func (s *Service) platformHost() string {
	return platform.CLIHost(s.p.GatewayBase())
}

// SetBridgeSpawn replaces what runs in place of `pw ssh … daemon proxy`
// (tests).
func (s *Service) SetBridgeSpawn(fn func(resource, key string) *exec.Cmd) {
	s.bridges.mu.Lock()
	s.bridges.spawn, s.bridges.spawnRead = fn, fn
	s.bridges.mu.Unlock()
}

// SetBridgeSpawnRead replaces only what runs in place of the read-only
// `pw ssh … daemon proxy`, which starts nothing; the Studio decides which
// of the two to run as it does outside tests (tests).
func (s *Service) SetBridgeSpawnRead(fn func(resource, key string) *exec.Cmd) {
	s.bridges.mu.Lock()
	s.bridges.spawn, s.bridges.spawnRead = nil, fn
	s.bridges.mu.Unlock()
}

// SetContextsSpawn replaces the command that lists pw's sign-ins on a
// machine (`pw ssh … pw context ls`) (tests).
func (s *Service) SetContextsSpawn(fn func(resource, key, remote string) *exec.Cmd) {
	s.bridges.mu.Lock()
	s.bridges.command = fn
	s.bridges.mu.Unlock()
}

// Remote is remoteDaemon: a client for the user's daemon on resource,
// authenticated with key.
func (s *Service) Remote(resource, key string) Client {
	return &remoteClient{s: s, id: remote.KeyID(key) + "|" + resource, resource: resource, key: key}
}

// RemoteIfRunning is Remote for reading: a daemon that is not running there
// is not started, and the call says so.
func (s *Service) RemoteIfRunning(resource, key string) Client {
	return &remoteClient{s: s, id: remote.KeyID(key) + "|" + resource + "|read", resource: resource, key: key, read: true}
}

// ForReading is c for a read only: one to another machine starts no
// daemon there (RemoteIfRunning); the others start none anyway.
func ForReading(c Client) Client {
	if r, ok := c.(*remoteClient); ok && !r.read {
		return r.s.RemoteIfRunning(r.resource, r.key)
	}
	return c
}

type remoteClient struct {
	s                 *Service
	id, resource, key string
	read              bool
}

func (r *remoteClient) Site() string { return r.resource }

func (r *remoteClient) bridge() *bridge {
	bs := r.s.bridges
	bs.mu.Lock()
	defer bs.mu.Unlock()
	if b := bs.m[r.id]; b != nil {
		return b
	}
	b := &bridge{id: r.id, resource: r.resource, last: time.Now(), spawn: r.command}
	if at := (daemonAt{resource: r.resource, key: r.key}); r.s.checksPlatform() {
		b.allowed = func(ctx context.Context, st *jsonv.Object) error { return r.s.allowed(ctx, at, st) }
	}
	bs.m[r.id] = b
	return b
}

// on has send make its one request over r's bridge, which it returns. A
// request whose bridge was dropped before the login, or whose kept bridge
// had gone (staleBridge), never reached a daemon and is sent on a fresh
// one; any other failure may have reached it and is not sent again.
func (r *remoteClient) on(ctx context.Context, send func(b *bridge) error) (*bridge, error) {
	var b *bridge
	err := pwssh.Do(ctx, func() error {
		b = r.bridge()
		b.mu.Lock()
		b.last = time.Now()
		b.mu.Unlock()
		err := send(b)
		if staleBridge(err) {
			// pw code daemon proxy exits when its daemon stops; --ensure
			// starts the daemon for the fresh one.
			r.s.bridges.drop(b)
			b.destroy()
			b = r.bridge()
			err = send(b)
		}
		return err
	})
	return b, err
}

func (r *remoteClient) Call(ctx context.Context, method, route string, body any, timeout time.Duration) (any, error) {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var v any
	b, err := r.on(ctx, func(b *bridge) (err error) {
		v, err = Request(ctx, b, method, route, body, timeout)
		return err
	})
	if err == nil || OnAnotherPlatform(err) != nil {
		return v, err
	}
	// An answer from the daemon (a 4xx) leaves the connection good.
	// Anything else may have left the pipe mid-response, so the next
	// request starts a fresh one, and the error says what ssh said.
	var de *DaemonError
	if errors.As(err, &de) && de.Status != 0 {
		return nil, err
	}
	r.s.bridges.drop(b)
	if pwssh.Of(err) != nil {
		b.destroy()
		return nil, err
	}
	if c := b.destroy(); c != nil {
		// What ssh said reaches stderr through a copy that ends only when
		// the process is reaped; a write that failed with EPIPE can come
		// first, so wait for it (briefly) before reading the tail.
		select {
		case <-c.exited:
		case <-time.After(2 * time.Second):
		}
	}
	b.mu.Lock()
	said := ""
	notRunning := strings.Contains(b.stderr, "dial daemon socket")
	for _, l := range strings.Split(trimJS(b.stderr), "\n") {
		if l != "" {
			said = l
		}
	}
	b.mu.Unlock()
	if said == "" {
		said = err.Error()
	}
	if notRunning && !r.read {
		bs := r.s.bridges
		host := r.s.p.StudioHost()
		bs.mu.Lock()
		t := bs.targets[daemonAt{resource: r.resource, key: r.key}.id()+"|"+host]
		bs.mu.Unlock()
		if t.other != "" {
			return nil, &PlatformError{Site: r.resource, Daemon: t.other, Studio: host, Elsewhere: true}
		}
		if t.unread != "" {
			return nil, &DaemonError{Message: t.unread, Site: r.resource}
		}
	}
	if notRunning && r.read {
		return nil, &DaemonError{Message: "piko is not running on " + r.resource + ", and reading does not start it."}
	}
	return nil, &DaemonError{Message: r.resource + ": " + said, Unreached: true, Site: r.resource}
}

// GetBytes reads a body that is not JSON through the bridge; a failure that
// is not the daemon's answer starts a fresh bridge next time, as Call does.
func (r *remoteClient) GetBytes(ctx context.Context, route string, max int64) (*Bytes, error) {
	var v *Bytes
	b, err := r.on(ctx, func(b *bridge) (err error) {
		v, err = RequestBytes(ctx, b, route, max)
		return err
	})
	var de *DaemonError
	if err != nil && OnAnotherPlatform(err) == nil && !(errors.As(err, &de) && de.Status != 0) {
		r.s.bridges.drop(b)
		b.destroy()
	}
	return v, err
}

func (bs *bridges) drop(b *bridge) {
	bs.mu.Lock()
	if bs.m[b.id] == b {
		delete(bs.m, b.id)
	}
	bs.mu.Unlock()
}

// destroy is agent.destroy(): the pipe closed, its process killed. It
// returns the connection it closed, if any.
func (b *bridge) destroy() *pipeConn {
	b.mu.Lock()
	c := b.conn
	b.conn, b.rd, b.dead = nil, nil, true
	b.mu.Unlock()
	if c != nil {
		c.Close()
	}
	return c
}

// errStale is a request that failed on a kept connection whose proxy had
// already gone, before any of it could reach a daemon.
type errStale struct{ err error }

func (e *errStale) Error() string { return e.err.Error() }
func (e *errStale) Unwrap() error { return e.err }

// staleBridge is whether err is errStale, however wrapped: the request may
// be sent once more on a fresh bridge.
func staleBridge(err error) bool {
	var s *errStale
	if errors.As(err, &s) {
		return true
	}
	var de *DaemonError
	return errors.As(err, &de) && de.stale
}

// Do sends one request over the bridge's connection, opening it first
// when there is none. A kept connection whose process has exited is
// replaced before anything is written. A request that then fails on a
// kept connection is errStale only where it cannot have reached a daemon:
// its write failed, or it only reads (GET or HEAD) and no byte of an
// answer came. One on a new connection that the machine dropped before
// the login is a pwssh.DroppedError, under the same condition. Anything else
// fails the request, which is not sent again.
func (b *bridge) Do(req *http.Request) (*http.Response, error) {
	b.reqMu.Lock()
	b.mu.Lock()
	c, rd := b.conn, b.rd
	b.mu.Unlock()
	if c != nil && c.gone() {
		b.mu.Lock()
		if b.conn == c {
			b.conn, b.rd = nil, nil
		}
		b.mu.Unlock()
		c.Close()
		c, rd = nil, nil
	}
	kept := c != nil
	if c == nil {
		var conn *pipeConn
		cmd, err := b.spawn(req.Context())
		if err == nil {
			conn, err = b.open(cmd)
		}
		if err != nil {
			b.reqMu.Unlock()
			return nil, err
		}
		c, rd = conn, bufio.NewReader(conn)
		b.mu.Lock()
		b.conn, b.rd, b.dead = conn, rd, false
		b.mu.Unlock()
	}
	type result struct {
		res *http.Response
		err error
		// unsent: none of the request can have reached a daemon.
		unsent bool
	}
	done := make(chan result, 1)
	reads := req.Method == http.MethodGet || req.Method == http.MethodHead
	go func() {
		// Before the daemon at the other end is sent anything, it is asked
		// which it is.
		if b.allowed != nil && !openRoute(req.URL.Path) && time.Since(c.checked) > connKeep {
			st, err := statusOn(c, rd)
			if err != nil && kept {
				err = &errStale{err}
			}
			if err != nil {
				done <- result{err: err, unsent: true}
				return
			}
			if err = b.allowed(req.Context(), st); err != nil {
				done <- result{err: err}
				return
			}
			c.checked = time.Now()
		}
		if err := req.Write(c); err != nil {
			if kept {
				err = &errStale{err}
			}
			done <- result{err: err, unsent: reads}
			return
		}
		if _, err := rd.Peek(1); err != nil {
			// No byte of an answer came.
			if kept && reads {
				err = &errStale{err}
			}
			done <- result{err: err, unsent: reads}
			return
		}
		res, err := http.ReadResponse(rd, req)
		if err != nil {
			done <- result{err: err}
			return
		}
		// The body is read whole here, so the connection is free for the
		// next request as soon as this one returns.
		data, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			done <- result{err: err}
			return
		}
		res.Body = io.NopCloser(bytes.NewReader(data))
		if res.Close {
			b.mu.Lock()
			if b.conn == c {
				b.conn, b.rd = nil, nil
			}
			b.mu.Unlock()
			c.Close()
		}
		done <- result{res: res}
	}()
	select {
	case r := <-done:
		if r.unsent && !kept {
			if d := b.dropped(c); d != nil {
				r.err = d
			}
		}
		b.reqMu.Unlock()
		return r.res, r.err
	case <-req.Context().Done():
		// req.destroy(): the pipe goes with the request.
		b.mu.Lock()
		if b.conn == c {
			b.conn, b.rd = nil, nil
		}
		b.mu.Unlock()
		c.Close()
		b.reqMu.Unlock()
		return nil, req.Context().Err()
	}
}

// dropped is why c's process ended, where its connection closed before the
// login. What ssh said reaches stderr through a copy that ends only when the
// process is reaped, so that is waited for, briefly.
func (b *bridge) dropped(c *pipeConn) *pwssh.DroppedError {
	select {
	case <-c.exited:
	case <-time.After(2 * time.Second):
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return pwssh.Dropped(b.resource, b.stderr)
}

// open starts the bridge process and gives its stdio as a connection.
func (b *bridge) open(cmd *exec.Cmd) (*pipeConn, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	// Its stdout through a pipe of our own: cmd.Wait closes the pipes it
	// made, which could drop what the daemon wrote just before exiting.
	stdout, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.Stdout = w
	b.mu.Lock()
	b.stderr = ""
	b.mu.Unlock()
	cmd.Stderr = stderrTail{b}
	memlimit.Prepare(cmd, memlimit.Service)
	err = cmd.Start()
	w.Close()
	if err == nil {
		memlimit.Mark(cmd.Process.Pid, memlimit.Service)
	}
	if err != nil {
		stdout.Close()
		return nil, err
	}
	c := &pipeConn{cmd: cmd, in: stdin, out: stdout, b: b, exited: make(chan struct{})}
	go func() {
		cmd.Wait()
		close(c.exited)
	}()
	return c, nil
}

// stderrTail keeps the last 2,000 bytes ssh wrote to stderr.
type stderrTail struct{ b *bridge }

func (t stderrTail) Write(p []byte) (int, error) {
	t.b.mu.Lock()
	s := t.b.stderr + string(p)
	if len(s) > 2000 {
		s = s[len(s)-2000:]
	}
	t.b.stderr = s
	t.b.mu.Unlock()
	return len(p), nil
}

// pipeConn is the bridge process's stdio as a net.Conn: writes go to its
// stdin, reads come from its stdout. A pipe has no deadlines.
type pipeConn struct {
	// checked is when the daemon at its end last passed bridge.allowed; one
	// request at a time uses the connection.
	checked time.Time
	cmd     *exec.Cmd
	in      io.WriteCloser
	out     io.ReadCloser
	b       *bridge
	once    sync.Once
	exited  chan struct{}
}

// gone is whether the bridge process has exited.
func (c *pipeConn) gone() bool {
	select {
	case <-c.exited:
		return true
	default:
		return false
	}
}

func (c *pipeConn) Read(p []byte) (int, error)  { return c.out.Read(p) }
func (c *pipeConn) Write(p []byte) (int, error) { return c.in.Write(p) }
func (c *pipeConn) Close() error {
	c.once.Do(func() {
		c.in.Close()
		c.out.Close()
		if c.cmd.Process != nil {
			c.cmd.Process.Signal(syscall.SIGTERM)
		}
	})
	return nil
}
func (c *pipeConn) LocalAddr() net.Addr              { return pipeAddr{} }
func (c *pipeConn) RemoteAddr() net.Addr             { return pipeAddr{} }
func (c *pipeConn) SetDeadline(time.Time) error      { return nil }
func (c *pipeConn) SetReadDeadline(time.Time) error  { return nil }
func (c *pipeConn) SetWriteDeadline(time.Time) error { return nil }

type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "pw-ssh" }

// Sweep closes bridges unused for IdleTimeout; it returns how many.
func (s *Service) Sweep(now time.Time) int {
	bs := s.bridges
	bs.mu.Lock()
	var idle []*bridge
	for id, b := range bs.m {
		b.mu.Lock()
		old := now.Sub(b.last) > IdleTimeout
		b.mu.Unlock()
		if old {
			idle = append(idle, b)
			delete(bs.m, id)
		}
	}
	bs.mu.Unlock()
	for _, b := range idle {
		b.destroy()
	}
	return len(idle)
}

// dropBridges closes the viewer's bridges to resource.
func (s *Service) dropBridges(resource, key string) {
	id := daemonAt{resource: resource, key: key}.id()
	for _, k := range []string{id, id + "|read"} {
		s.bridges.mu.Lock()
		b := s.bridges.m[k]
		delete(s.bridges.m, k)
		s.bridges.mu.Unlock()
		if b != nil {
			b.destroy()
		}
	}
}

// CloseBridges is closeBridges: every bridge closed; it returns how many
// were open.
func (s *Service) CloseBridges() int {
	bs := s.bridges
	bs.mu.Lock()
	all := make([]*bridge, 0, len(bs.m))
	for id, b := range bs.m {
		all = append(all, b)
		delete(bs.m, id)
	}
	bs.mu.Unlock()
	for _, b := range all {
		b.destroy()
	}
	return len(all)
}

// Start runs the sweeper under a and closes every bridge at stop.
func (s *Service) Start(a *app.App) {
	s.ownLog = a.Log
	a.Go("piko bridge sweeper", func(ctx context.Context) {
		t := time.NewTicker(SweepEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				s.Sweep(now)
			}
		}
	})
	a.OnStop("piko bridges", s.CloseBridges)
}
