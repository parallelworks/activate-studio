package remote

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
)

// A shared connection that died while its master lives on: a laptop that
// slept and woke, changed network, or a VPN that reconnected. The master
// does not know it for up to 2 minutes (ServerAliveInterval 30, three
// misses, plus what is still unsent), and every call riding on it waits
// for nothing until its own time runs out, though the computer would take
// a new connection at once.
//
// A call that rode on a live master and heard nothing at all before its
// time or its caller ended it marks the connection silent (noteSilent).
// The next call made for something a person did there (Act) proves it
// first (proveShared), once for all the calls of that press:
//
//   - Anything heard on the connection since the silence began (a byte
//     of any call or transfer riding on it, heardOn) proves it works: a
//     busy computer, a slow listing. Nothing is asked.
//   - Else a command that does nothing goes over the old connection, with
//     ssh's first level of debug (-v). The far side's confirmation of the
//     session, which ssh says as sessionLine, proves the connection works,
//     in one round trip and before any shell starts there (a slow login
//     shell is no sign of a dead connection). So does the command's end.
//   - One that has not answered in oldAlone is joined by the same command
//     on a connection of its own beside the master (ControlPath=none), a
//     sign-in. If that ends well while the old one has said nothing after
//     deadQuiet, the old connection is dead: its master is ended, with the
//     Studio's kept sessions on it, and the press goes on over a new one.
//     A refused sign-in there, which sshd says before any shell, counts
//     the same only where this ssh is known to say sessionLine (lineSure);
//     it is then kept as any refused sign-in is, so the press makes no
//     second try. Where it is not known, a refusal ends nothing, and the
//     connection is not proved again until something is heard on it, so
//     a press there makes no refused try each time (held).
//   - Neither answering by proofMax: the computer is away, as before, and
//     nothing is ended.
//
// Nothing the Studio does by itself proves a connection, and a person's
// own login (personControlArgs) is never proved or ended here: it is
// another connection. Where logins share nothing (pw ssh, Windows, the
// user's own options) there is no master to prove.
type staleState struct {
	staleMu sync.Mutex
	// silent: when the last call that rode on a socket's live master and
	// heard nothing began, by socket.
	silent map[string]time.Time
	// heard: the last byte heard on a call riding on a socket's master, in
	// Unix nanoseconds, by socket.
	heard map[string]*atomic.Int64
	// proved: when the last proof of a socket ended; proving: the proof
	// under way, closed as it ends.
	proved  map[string]time.Time
	proving map[string]chan struct{}
	// held: when a proof of a socket met a refusal that ended nothing; it
	// is not proved again until something is heard on it.
	held map[string]time.Time
	// asking: a question of a socket's master under way (answer.go);
	// asked: the last one asked, by socket.
	asking map[string]*asking
	asked  map[string]*askNote
	// renewed: when a proof last ended a socket's master, found dead.
	renewed map[string]time.Time
	// slow: the slowest answer a socket's master gave lately (answer.go).
	slow map[string]slowAnswer
	// noLine: an answer over an old connection came without sessionLine,
	// so this ssh does not say it (another release).
	noLine atomic.Bool
}

func newStaleState() staleState {
	return staleState{silent: map[string]time.Time{}, heard: map[string]*atomic.Int64{}, proved: map[string]time.Time{}, proving: map[string]chan struct{}{}, held: map[string]time.Time{}, asking: map[string]*asking{}, asked: map[string]*askNote{}, renewed: map[string]time.Time{}, slow: map[string]slowAnswer{}}
}

// sessionLine is what ssh says at -v once the master has the far side's
// confirmation of a new session, before the command runs there
// (mux_client_request_session in OpenSSH's mux.c, as every release with
// connection sharing says it).
const sessionLine = "mux_client_request_session: master session id: "

var (
	// silentMin is how long a call must have heard nothing to mark its
	// connection silent: one given up on at once says nothing of it.
	silentMin = 5 * time.Second
	// oldAlone is how long the command over the old connection runs alone
	// before one beside it signs in.
	oldAlone = 1500 * time.Millisecond
	// deadQuiet is how long the old connection must have said nothing,
	// from its command's start, for an answer beside it to end it.
	deadQuiet = 4 * time.Second
	// proofMax is the longest a proof takes: within a press's 10 s, it
	// leaves the press time to sign in and list.
	proofMax = 7 * time.Second
)

// heardOn is what a call riding on sock's master calls as it hears a
// byte; a no-op where sock is "".
func (p *Pool) heardOn(sock string) func() {
	if sock == "" {
		return func() {}
	}
	p.staleMu.Lock()
	c := p.heard[sock]
	if c == nil {
		c = new(atomic.Int64)
		p.heard[sock] = c
	}
	p.staleMu.Unlock()
	return func() { c.Store(time.Now().UnixNano()) }
}

// Heard is what a program that rides on site's shared connection and is
// not started by the pool (a transfer's command, rsync) calls as data
// moves on it: while it does, the connection is not taken for dead.
func (p *Pool) Heard(site string) func() {
	if !IsSSH(site) {
		return func() {}
	}
	return p.heardOn(p.sockFor(site, ""))
}

// noteSilent marks sock silent: a call that rode on its live master, begun
// at began, heard nothing before it was ended. least is silentMin as the
// call read it when it began, as a timer may mark after the call.
func (p *Pool) noteSilent(sock string, began time.Time, least time.Duration) {
	if sock == "" || time.Since(began) < least {
		return
	}
	p.staleMu.Lock()
	defer p.staleMu.Unlock()
	if was, ok := p.silent[sock]; !ok || began.After(was) {
		p.silent[sock] = began
	}
}

// heardSinceLocked is whether anything was heard on sock since t; staleMu
// is held.
func (p *Pool) heardSinceLocked(sock string, t time.Time) bool {
	c := p.heard[sock]
	return c != nil && c.Load() > t.UnixNano()
}

// proveShared proves site's shared connection before a call made for
// something a person did (Act), where the connection was marked silent
// (see staleState). It returns once the proof, its own or one under way
// for another call, has ended, or ctx has. A refusal it met is kept by
// the gate (noteUnreached), which then tells the call.
func (p *Pool) proveShared(ctx context.Context, site, key string) {
	at, act := ActOf(ctx)
	if !act || !IsSSH(site) {
		return
	}
	sock := p.sockFor(site, "")
	if sock == "" {
		return
	}
	for {
		p.staleMu.Lock()
		began, ok := p.silent[sock]
		if !ok {
			p.staleMu.Unlock()
			return
		}
		if p.heardSinceLocked(sock, began) {
			delete(p.silent, sock)
			p.staleMu.Unlock()
			return
		}
		if at, ok := p.held[sock]; ok {
			if !p.heardSinceLocked(sock, at) {
				// A refusal that ended nothing: no new try there until the
				// connection is heard again.
				p.staleMu.Unlock()
				return
			}
			delete(p.held, sock)
		}
		if w := p.proving[sock]; w != nil {
			p.staleMu.Unlock()
			select {
			case <-w:
				continue
			case <-ctx.Done():
				return
			}
		}
		// A proof that ended after this press began answers it.
		if !at.After(p.proved[sock]) {
			p.staleMu.Unlock()
			return
		}
		if ctx.Err() != nil {
			// Given up: nothing is proved, and the silence stays for the
			// next press.
			p.staleMu.Unlock()
			return
		}
		w := make(chan struct{})
		p.proving[sock] = w
		p.staleMu.Unlock()

		v := verdictFine
		if masterLive(sock) && p.mayTry(ctx, site, key) == nil {
			v = p.prove(ctx, site, key, sock, began)
		}

		p.staleMu.Lock()
		p.proved[sock] = time.Now()
		if v == verdictHeld {
			p.held[sock] = time.Now()
		}
		if v != verdictAway {
			delete(p.silent, sock)
		}
		delete(p.proving, sock)
		close(w)
		p.staleMu.Unlock()
		return
	}
}

type verdict int

const (
	// verdictFine: the connection works, or has ended by itself.
	verdictFine verdict = iota
	// verdictDead: it was dead and is ended.
	verdictDead
	// verdictAway: neither it nor a new one answered.
	verdictAway
	// verdictHeld: a new one was refused where the refusal says nothing
	// of the old one (lineSure); nothing is ended.
	verdictHeld
)

// probeEnd is how a probe's ssh ended.
type probeEnd struct {
	code   int
	stderr string
	at     time.Time
}

// probe runs argv (ssh's arguments) until it ends or stop is closed, and
// sends how it ended; a probe stopped sends nothing. line, where set, is
// told each line of its standard error as it comes.
func probe(argv []string, stop <-chan struct{}, line func(string)) <-chan probeEnd {
	out := make(chan probeEnd, 1)
	cmd := exec.Command("ssh", argv...)
	var errb tailBuf
	h := Hold(cmd)
	h.Stderr = &errb
	if line != nil {
		h.Stderr = &lineWriter{w: &errb, f: line}
	}
	if err := h.Start(); err != nil {
		out <- probeEnd{code: 255, stderr: err.Error(), at: time.Now()}
		return out
	}
	done := make(chan error, 1)
	go func() { done <- h.Wait() }()
	go func() {
		select {
		case <-done:
			code := -1
			if cmd.ProcessState != nil {
				code = cmd.ProcessState.ExitCode()
			}
			out <- probeEnd{code: code, stderr: string(errb.b), at: time.Now()}
		case <-stop:
			h.Kill()
			<-done
		}
	}()
	return out
}

// probeArgv is ssh's arguments for a command that does nothing on site:
// over the master on sock (old), or on a connection of its own. The
// options that choose the connection come first, so neither the site's
// own options nor ~/.ssh/config can change it (ssh takes the first value
// it is given): over the old master, a master gone meanwhile makes no
// login (ProxyCommand false); beside it, nothing is shared.
func (p *Pool) probeArgv(site, sock string, old bool) ([]string, error) {
	h, err := ParseSSHSite(site)
	if err != nil || h == nil {
		return nil, err
	}
	out := []string{"-T"}
	opts := h.Options
	if old {
		// -v first, so a LogLevel of the site's does not win: it says
		// sessionLine. No jump: the master has made it (overMaster).
		out = append(out, "-v", "-o", "ControlMaster=no", "-o", `ControlPath="`+sock+`"`, "-o", "ProxyCommand=false")
		opts = overMaster(opts)
	} else {
		out = append(out, "-o", "ControlMaster=no", "-o", "ControlPath=none")
	}
	out = append(out, opts...)
	out = append(out, "-o", "BatchMode=yes", "-o", "ConnectTimeout=15")
	if h.Port != 0 {
		out = append(out, "-p", strconv.Itoa(h.Port))
	}
	return append(out, h.Destination, "true"), nil
}

// prove runs the proof of sock's master (see staleState), the connection
// marked silent by a call begun at began.
func (p *Pool) prove(ctx context.Context, site, key, sock string, began time.Time) verdict {
	oldArgv, err := p.probeArgv(site, sock, true)
	if err != nil {
		return verdictFine
	}
	freshArgv, _ := p.probeArgv(site, sock, false)
	stop := make(chan struct{})
	defer close(stop)
	start := time.Now()
	confirmed := make(chan struct{})
	var once sync.Once
	var openssh atomic.Bool
	old := probe(oldArgv, stop, func(l string) {
		if strings.HasPrefix(l, "OpenSSH_") {
			openssh.Store(true)
		}
		if strings.Contains(l, sessionLine) {
			once.Do(func() { close(confirmed) })
		}
	})
	// lineSure: this ssh says sessionLine, so its absence after deadQuiet
	// means the far side has not confirmed the session: an OpenSSH, by the
	// version line -v begins with, and no answer in this run without it.
	lineSure := func() bool { return openssh.Load() && !p.noLine.Load() }
	var fresh <-chan probeEnd
	alone := time.NewTimer(oldAlone)
	defer alone.Stop()
	limit := time.NewTimer(proofMax)
	defer limit.Stop()
	var quiet <-chan time.Time
	var newEnd *probeEnd
	heard := func() bool {
		p.staleMu.Lock()
		defer p.staleMu.Unlock()
		return p.heardSinceLocked(sock, began)
	}
	for {
		select {
		case <-confirmed:
			// The far side confirmed the session: the connection works.
			return verdictFine
		case e := <-old:
			// The old connection answered, or its master ended by itself
			// (a probe that finds none makes no login): either way there
			// is nothing to end. One that ends with 255 while the master
			// is still there was answered by the computer (a session it
			// refused). An answer that ended well without sessionLine
			// says this ssh does not say it.
			if e.code == 0 && !strings.Contains(e.stderr, sessionLine) {
				p.noLine.Store(true)
			}
			return verdictFine
		case <-alone.C:
			if heard() {
				return verdictFine
			}
			fresh = probe(freshArgv, stop, nil)
		case e := <-fresh:
			fresh = nil
			refused := e.code == 255 && SignInText(e.stderr)
			switch {
			case e.code == 0:
			case refused && lineSure():
			case refused:
				// A refusal says nothing of the old connection here.
				return verdictHeld
			case e.code == 255:
				// No answer beside it either, said by ssh at once (no
				// route, refused): the computer is away.
				return verdictAway
			case !lineSure():
				// It reached a shell and did not end well: only a command
				// that ended well counts against the old one here.
				return verdictAway
			}
			newEnd = &e
			if d := deadQuiet - time.Since(start); d > 0 {
				quiet = time.After(d)
				continue
			}
			return p.endDead(site, key, sock, *newEnd, heard)
		case <-quiet:
			return p.endDead(site, key, sock, *newEnd, heard)
		case <-limit.C:
			return verdictAway
		case <-ctx.Done():
			return verdictAway
		}
	}
}

// endDead ends sock's master, whose connection said nothing while one
// beside it answered as e says, unless something was heard on it
// meanwhile; the Studio's kept sessions to site go with it.
func (p *Pool) endDead(site, key, sock string, e probeEnd, heard func() bool) verdict {
	if heard() {
		return verdictFine
	}
	if e.code == 255 {
		p.noteUnreached(site, key, apierr.New(502, "%s", siteSaid(site, lastLine(QuietStderr(e.stderr)))))
	} else {
		p.noteReached(site, key)
	}
	p.staleMu.Lock()
	p.renewed[sock] = time.Now()
	p.staleMu.Unlock()
	// Marked before the master ends: a session riding on it may end with
	// it and be settled (fail) before it is dropped here.
	type gone struct {
		id string
		c  *channel
	}
	var going []gone
	p.mu.Lock()
	for id, pool := range p.channels {
		for _, c := range pool {
			if c.site != site || c.login != "" || c.rest != "" {
				continue
			}
			c.mu.Lock()
			c.killed = true
			c.renewed = true
			c.mu.Unlock()
			going = append(going, gone{id, c})
		}
	}
	p.mu.Unlock()
	p.endMaster(site, sock)
	p.mu.Lock()
	for _, g := range going {
		g.c.kill()
		p.dropLocked(g.id, g.c)
	}
	p.mu.Unlock()
	return verdictDead
}

// lineWriter is w, telling f each whole line written to it.
type lineWriter struct {
	w    io.Writer
	f    func(string)
	part []byte
}

func (l *lineWriter) Write(b []byte) (int, error) {
	l.part = append(l.part, b...)
	for {
		i := bytes.IndexByte(l.part, '\n')
		if i < 0 {
			break
		}
		l.f(strings.TrimRight(string(l.part[:i]), "\r"))
		l.part = l.part[i+1:]
	}
	if len(l.part) > 4096 {
		l.part = l.part[len(l.part)-4096:]
	}
	return l.w.Write(b)
}

// masterPid is in what `ssh -O check` says.
var masterPid = regexp.MustCompile(`pid=(\d+)`)

// endMaster ends the master on sock: asked to exit, and, where it still
// listens a second later, its process by number.
func (p *Pool) endMaster(site, sock string) {
	h, err := ParseSSHSite(site)
	if err != nil || h == nil {
		return
	}
	ctl := []string{"-o", `ControlPath="` + sock + `"`}
	pid := 0
	if m := masterPid.FindStringSubmatch(p.o.SSHLocal(append(append([]string{}, ctl...), "-O", "check", h.Destination), 5*time.Second).Stderr); m != nil {
		pid, _ = strconv.Atoi(m[1])
	}
	p.o.SSHLocal(append(append([]string{}, ctl...), "-O", "exit", h.Destination), 5*time.Second)
	for end := time.Now().Add(time.Second); time.Now().Before(end); time.Sleep(masterPoll) {
		if !masterLive(sock) {
			return
		}
	}
	if pid > 0 && masterLive(sock) {
		if pr, err := os.FindProcess(pid); err == nil {
			pr.Kill()
		}
	}
}

// muxLost is ssh saying the master it rode on went away under it.
var muxLost = regexp.MustCompile(`mux_client_request_session: read from master failed|mux_client_read_packet: read header failed`)

// connectionEnded is what a call whose shared connection ended under it
// says, in place of ssh's own words.
func connectionEnded(site string) error {
	return apierr.New(502, "%s: the connection to it ended while this ran. Press again to go over a new one.", SiteName(site))
}

// renewedSince is whether a proof ended sock's master, found dead, since
// a second before t (a call's ssh may have reached it just before).
func (p *Pool) renewedSince(sock string, t time.Time) bool {
	p.staleMu.Lock()
	defer p.staleMu.Unlock()
	at, ok := p.renewed[sock]
	return ok && at.After(t.Add(-time.Second))
}

// renewWait is how long a read asked once more waits for the new shared
// connection, which the press that renewed it is making.
var renewWait = 5 * time.Second

// againOverNew runs argv once more over sock's new master, within left
// and at most renewWait waiting for the master, never signing in
// (OverOpen). ok is false where it was not run: no new master in time,
// input that cannot be read again, or no time left.
func (p *Pool) againOverNew(ctx context.Context, site, key, sock string, argv []string, input io.Reader, left time.Duration) (Result, error, bool) {
	if input != nil {
		sk, isSeeker := input.(io.Seeker)
		if !isSeeker {
			return Result{}, nil, false
		}
		if _, err := sk.Seek(0, io.SeekStart); err != nil {
			return Result{}, nil, false
		}
	}
	from := time.Now()
	end := from.Add(min(left, renewWait))
	for !masterLive(sock) {
		if time.Now().After(end) || ctx.Err() != nil {
			return Result{}, nil, false
		}
		time.Sleep(masterPoll)
	}
	if left -= time.Since(from); left <= 0 {
		return Result{}, nil, false
	}
	r, err := p.OverOpen(ctx, site, key, argv, left, input)
	if errors.Is(err, ErrNotOpen) {
		return Result{}, nil, false
	}
	return r, err, true
}
