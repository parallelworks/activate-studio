package remote

import (
	"bufio"
	"bytes"
	"context"
	"net"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// A login to a plain ssh site with connection sharing rides on the live
// master to that system, where there is one, and makes no login of its own
// there; where there is none, it logs in and becomes the master. So the
// question that decides whether logins may start side by side is whether
// a master is live now, not whether the system has answered once: a master
// that ended (its persist ran out, it was killed, the network dropped it)
// leaves a system that answered, and every login started then signs in on
// its own. tryLocked asks it with masterLive.

// sockFor is the control socket a login to site rides on or makes:
// login, a person's login (personControlArgs), "" for the shared
// connection. "" where logins there share nothing: pw ssh, sharing
// switched off, no socket folder of the user's alone (Windows), the site's
// own options turning it off, or a stand-in for ssh (Options.Spawn,
// STUDIO_REMOTE_SPAWN).
func (p *Pool) sockFor(site, login string) string {
	if p.socks != nil {
		return p.socks(site, login)
	}
	if p.o.Spawn != nil || p.o.Getenv("STUDIO_REMOTE_SPAWN") != "" || !IsSSH(site) {
		return ""
	}
	h, err := ParseSSHSite(site)
	if err != nil || h == nil {
		return ""
	}
	if login != "" {
		if len(p.ControlArgs(*h)) == 0 {
			return ""
		}
		// Named by the Studio, with nothing for ssh to expand.
		return controlPathOf(p.personControlArgs(*h, login))
	}
	if len(p.ControlArgs(*h)) == 0 {
		return ""
	}
	base, err := p.sshBase(site)
	if err != nil {
		return ""
	}
	return p.resolvedSock(base)
}

// controlPathOf is the ControlPath in ssh arguments, "" for none.
func controlPathOf(args []string) string {
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, "ControlPath="); ok {
			return strings.Trim(v, `"`)
		}
	}
	return ""
}

// sockKept is how long a site's socket path, as ssh resolves it, is kept:
// a change to ~/.ssh/config (its HostName, User or Port) moves it.
var sockKept = 5 * time.Minute

type sockEntry struct {
	path string
	at   time.Time
}

// resolvedSock is the socket an ssh call with base (its arguments, the
// destination last) uses, as ssh itself expands it (%C is a hash of the
// host, port and user after ~/.ssh/config): one `ssh -G` per site in
// sockKept, never one per call. "" where ssh shares nothing for it (the
// site's own options, or the config, turn ControlMaster off or ControlPath
// to none) or ssh cannot say.
func (p *Pool) resolvedSock(base []string) string {
	k := strings.Join(base, "\x00")
	p.sockMu.Lock()
	e, ok := p.sockCache[k]
	p.sockMu.Unlock()
	if ok && time.Since(e.at) < sockKept {
		return e.path
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ssh", append([]string{"-G"}, base...)...).Output()
	path := ""
	if err == nil {
		path = sockOfConfig(out)
	}
	p.sockMu.Lock()
	p.sockCache[k] = sockEntry{path: path, at: time.Now()}
	p.sockMu.Unlock()
	return path
}

// sockOfConfig is the socket in what `ssh -G` prints, "" where it shares
// nothing.
func sockOfConfig(out []byte) string {
	path, master := "", ""
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		k, v, _ := strings.Cut(sc.Text(), " ")
		switch strings.ToLower(k) {
		case "controlpath":
			path = v
		case "controlmaster":
			master = strings.ToLower(v)
		}
	}
	if path == "" || path == "none" || master == "" || master == "no" || master == "false" {
		return ""
	}
	// A build of ssh that prints the path as given (%C not expanded), or
	// one not absolute, says nothing a look could find: the site is taken
	// as one that shares nothing. OpenSSH 9.6 expands it; which release
	// began to is not checked here.
	if strings.Contains(path, "%") || !filepath.IsAbs(path) {
		return ""
	}
	return path
}

// lookTimeout bounds a look at a master: a connect to a unix socket is
// answered at once by a process listening on it, or refused where none
// is (a socket left by a master that was killed).
const lookTimeout = 100 * time.Millisecond

// masterLive is whether a master listens on sock now: a connect to the
// socket, in this process, closed at once. A master past its last session
// counts the time it persists from that session's end, so a look does not
// keep it.
func masterLive(sock string) bool {
	c, err := net.DialTimeout("unix", sock, lookTimeout)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// masterPoll is how often a try at a system with connection sharing looks
// whether its login has made the master: ssh opens the socket once the
// login is through, so the logins waiting for it ride on it from then on,
// without waiting for what the login was started for.
var masterPoll = 20 * time.Millisecond

// watch ends t once a master listens on sock, as the login went through,
// and stops looking after tryHold (the login's own end, or its hold,
// ends t then).
func (t *try) watch(sock string) {
	tick := time.NewTicker(masterPoll)
	defer tick.Stop()
	stop := time.NewTimer(time.Duration(tryHold.Load()))
	defer stop.Stop()
	for {
		select {
		case <-t.w:
			return
		case <-stop.C:
			return
		case <-tick.C:
			if masterLive(sock) {
				t.p.noteReached(t.site, t.key)
				t.done()
				return
			}
		}
	}
}

// socksState is the pool's cache of resolved socket paths.
type socksState struct {
	sockMu    sync.Mutex
	sockCache map[string]sockEntry
	// socks, where set, is sockFor (tests: a stand-in for ssh that shares).
	socks func(site, login string) string
}
