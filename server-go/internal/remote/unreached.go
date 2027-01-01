package remote

import (
	"context"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
)

// A system that refused the sign-in is not tried again by anything the
// Studio does by itself: a page read again as the window comes back, the
// counts in the status line, a warm-up, a sync in the background. Each
// such try is a refused login there, and some systems lock an account
// after a few. Only a call made for something a person did (Act: a Check,
// a search, a file opened, a sync they pressed) tries again, once: one
// begun after the last try ended. A system that did not answer (no login
// was tried) is tried by the Studio itself again at most once a rest
// (unreachedRest), and by a person's act as above. A call that may not try
// is told at once what the last try was told. A session that answers, or a
// call that goes through, ends it.

// actKey marks a context as made for something a person did.
type actKey struct{}

// Act marks ctx as made for something a person did, begun at at: a call
// with it may try a system that could not be reached once, where at is
// after the last try there ended.
func Act(ctx context.Context, at time.Time) context.Context {
	return context.WithValue(ctx, actKey{}, at)
}

// ActOf is when the act ctx was made for began; ok false for a call the
// Studio makes by itself.
func ActOf(ctx context.Context) (at time.Time, ok bool) {
	at, ok = ctx.Value(actKey{}).(time.Time)
	return at, ok
}

// Carry is ctx with what from may try (its act, or Every), for a job a
// press starts on a context of its own: the job tries as the press would,
// and no more.
func Carry(ctx, from context.Context) context.Context {
	if at, ok := ActOf(from); ok {
		ctx = Act(ctx, at)
	}
	if e, ok := from.Value(everyKey{}).(every); ok {
		ctx = context.WithValue(ctx, everyKey{}, e)
	}
	return ctx
}

// everyKey marks a call the Studio makes by itself that may still try a
// system that refused the sign-in, at most once a while (Every).
type everyKey struct{}

type every struct {
	kind string
	rest time.Duration
	// sinceAny: the rest counts from the system's last try of any kind
	// (a press, a search), so the first call of the kind after a refusal
	// waits too; otherwise from the last call of the kind that tried.
	sinceAny bool
}

// Every is ctx for a call of kind that may try a system that refused the
// sign-in at most once each rest, counted for the system and the kind,
// whatever library or caller asks: in between it is told what the last
// try was told. ctx carries no act.
func Every(ctx context.Context, kind string, rest time.Duration) context.Context {
	return context.WithValue(Auto(ctx), everyKey{}, every{kind: kind, rest: rest})
}

// TimedRest is how often a timed look the person set up (a copy
// library's look for changes) may try a system that refused the sign-in.
var TimedRest = time.Hour

// ToolRest is how often an assistant's tool call may try one.
var ToolRest = 10 * time.Minute

// Timed is ctx for a look the person set up to run on a timer (Every),
// with the hour counted from the system's last try of any kind: a timed
// look within the hour of a refused Check or search makes no login.
func Timed(ctx context.Context) context.Context {
	return context.WithValue(Auto(ctx), everyKey{}, every{kind: "timed", rest: TimedRest, sinceAny: true})
}

// ToolCall is ctx for an assistant's tool call (Every): a turn of many
// searches tries a system that refused at most once in ToolRest, over the
// relay as on the Studio's own address.
func ToolCall(ctx context.Context) context.Context { return Every(ctx, "tool", ToolRest) }

// unreached is what the last try to open a session on a system was told,
// and when it ended.
type unreached struct {
	err error
	at  time.Time
	// signIn: the login was refused, not the system out of reach.
	signIn bool
}

// unreachedRest is how long after a try at a system that did not answer
// the Studio itself may try it again.
var unreachedRest = time.Minute

// SetUnreachedRestForTests sets unreachedRest, and gives back what puts it
// back.
func SetUnreachedRestForTests(d time.Duration) (restore func()) {
	was := unreachedRest
	unreachedRest = d
	return func() { unreachedRest = was }
}

// signInRe is what ssh says when it reached the system and the login was
// refused.
var signInRe = regexp.MustCompile(`(?i)Permission denied \([a-z]|Too many authentication failures|No more authentication methods`)

// SignInText says what a call was told is ssh's sign-in being refused, the
// system reached.
func SignInText(said string) bool { return signInRe.MatchString(said) }

// unreachedSaid is an ssh (or pw ssh) call that ended before it ran
// anything because the system could not be signed in to or reached: ssh's
// own exit code, or what it says.
var unreachedRe = regexp.MustCompile(`(?i)Permission denied \([a-z]|Too many authentication failures|No more authentication methods|Connection refused|Connection timed out|Operation timed out|No route to host|Could not resolve hostname|Name or service not known|Network is unreachable|Connection closed by|Connection reset by|kex_exchange_identification|Host key verification failed`)

// UnreachedText says what a call was told is ssh failing to sign in to a
// system or to reach it.
func UnreachedText(said string) bool { return unreachedRe.MatchString(said) }

func unreachedSaid(site string, code int, stderr string) bool {
	if IsSSH(site) && code == 255 {
		return true
	}
	return unreachedRe.MatchString(stderr)
}

// gateID is whose sign-in a try at site with key is: a person's readings
// and the shared sessions share it. Over ssh the key signs in nobody (it
// is the platform's, for the CLI there), so it is the system's alone.
func gateID(site, key string) string {
	if IsSSH(site) {
		key = ""
	}
	return channelID(site, key)
}

// mayTryLocked is nil where ctx may open a session on the system at gid,
// else what the last try was told. p.mu is held.
func (p *Pool) mayTryLocked(ctx context.Context, gid string) error {
	u, ok := p.unreached[gid]
	if !ok {
		return nil
	}
	if at, act := ActOf(ctx); act && at.After(u.at) {
		return nil
	}
	if !u.signIn && time.Since(u.at) >= unreachedRest {
		return nil
	}
	if e, ok := ctx.Value(everyKey{}).(every); ok {
		k := gid + "\x00" + e.kind
		due := !e.sinceAny || time.Since(u.at) >= e.rest
		if last, seen := p.allowed[k]; due && (!seen || time.Since(last) >= e.rest) {
			p.allowed[k] = time.Now()
			return nil
		}
	}
	return u.err
}

// mayTry is mayTryLocked, taking p.mu.
func (p *Pool) mayTry(ctx context.Context, site, key string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.mayTryLocked(ctx, gateID(site, key))
}

// MayTry is nil where a call made with ctx may try site with key now, and
// otherwise what the last try there was told. It is for a program that
// signs in there on its own (rsync's -e, a command whose output is
// streamed), whose logins the pool does not start.
func (p *Pool) MayTry(ctx context.Context, site, key string) error {
	return p.mayTry(ctx, site, key)
}

// NoteSaid keeps what a program that signed in on its own (rsync's -e, a
// streamed command) said as it failed, where that is ssh refusing the
// sign-in or not reaching the system: the next call the Studio makes by
// itself there is told it, as after a try of the pool's own. A command's
// standard error also holds what the far end's own tools say ("Connection
// timed out" from a write onto a network folder there), so over ssh it is
// kept only where ssh itself ended the program (sshEnded: its exit 255, as
// the pool's own calls go by). Over pw ssh the words decide, and the caller
// leaves out a command that had begun to answer. Anything else leaves the
// gate as it was.
func (p *Pool) NoteSaid(site, key, said string, sshEnded bool) {
	said = QuietStderr(said)
	if !UnreachedText(said) || IsSSH(site) && !sshEnded {
		return
	}
	p.noteUnreached(site, key, apierr.New(502, "%s", siteSaid(site, lastLine(said))))
}

// A Login is a login a program the pool does not start makes (an sftp
// session): BeginLogin asks the gate with the call's ctx, so a press tries
// a system that refused and a call the Studio makes by itself does not,
// and holds other first tries there as a login of the pool's own would.
// End it with Reached once the program is past the login, or with Failed
// and what ssh said.
type Login struct {
	p         *Pool
	site, key string
	t         *try
	hold      *time.Timer
	once      sync.Once
}

// BeginLogin is a Login about to start at site with key, or what the last
// try there was told where ctx may not try it now.
func (p *Pool) BeginLogin(ctx context.Context, site, key string) (*Login, error) {
	// A press's sftp session proves a shared connection marked silent
	// first, as its other calls do (stale.go).
	p.proveShared(ctx, site, key)
	t, err := p.startTry(ctx, site, key, p.sockFor(site, ""))
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		// Given up before its program starts: nothing is noted.
		t.done()
		return nil, err
	}
	l := &Login{p: p, site: site, key: key, t: t}
	if t != nil {
		// As in run: other logins there wait no longer than a refused
		// login can take.
		l.hold = time.AfterFunc(time.Duration(tryHold.Load()), t.done)
	}
	return l, nil
}

// Reached ends l: the login went through.
func (l *Login) Reached() {
	if l == nil {
		return
	}
	l.once.Do(func() {
		l.p.noteReached(l.site, l.key)
		if l.hold != nil {
			l.hold.Stop()
		}
		l.t.through()
	})
}

// Failed ends l: the program ended before it was past the login, saying
// said on standard error, with exit code (-1 where it is not known). A
// refusal or no answer is kept where ssh itself ended it, with 255
// (NoteSaid).
func (l *Login) Failed(said string, code int) {
	if l == nil {
		return
	}
	l.once.Do(func() {
		l.p.NoteSaid(l.site, l.key, said, code == 255)
		l.end()
	})
}

// End ends l where the caller has noted how the login went itself (an
// rsync whose remote shell said why, noteRsh): the logins waiting for it
// look again.
func (l *Login) End() {
	if l == nil {
		return
	}
	l.once.Do(l.end)
}

func (l *Login) end() {
	if l.hold != nil {
		l.hold.Stop()
	}
	l.t.done()
}

// A try is one login under way to a system, while no other login there
// can ride on one that is through: until its outcome is known, no other
// login there starts, whatever asks for it (a session, a call run once, a
// warm-up, an sftp session, a transfer's command), so a Studio starting, a
// page asking for several things at once, or a Check of libraries on one
// computer, tries a system that refuses once, not once per thing. Those
// waiting are told its refusal, or no answer, and make no login; once it
// is through they ride on it.
//
// Where logins to the system share a connection (plain ssh with
// ControlMaster, the Studio's default), a login made while a master is
// live rides on it and signs in nowhere, so logins start side by side
// then; with no live master (never made, persist ended, killed, dropped)
// the next login is a try, even where the system has answered before
// (master.go). The try ends as soon as the master listens (watch), so
// those waiting do not wait for what the first login was started for.
// The look is a connect to the socket just before the login starts. A
// master can end in the few milliseconds between that look and ssh's own
// connect to it, and that login then signs in by itself. So a login that
// rides is a try too, a rider: it holds nobody while the master is live,
// but one that looks and finds no master waits for the riders under way
// to be through or refused first, as for a try. Only logins already
// started as the master ended can sign in on their own.
//
// Where logins share nothing (pw ssh, sharing switched off, Windows, no
// socket folder of the user's own), each login signs in, and logins side
// by side are the only way to do things there at once: a try holds the
// others until the system has answered since it was last tried, and from
// then on they start side by side. A refusal or no answer is kept as it
// ends (noteUnreached), so a login not yet started then is told it and
// makes none (mayTryLocked), whatever act asked for it.
type try struct {
	p         *Pool
	site, key string
	w         chan struct{}
	once      sync.Once
	// rider: a login started on a live master (tryLocked).
	rider bool
	// sock is the socket the login rides on or makes, "" where it shares
	// nothing; checking: it is through and the pool is looking whether
	// its master came (through), which ends the try.
	sock     string
	checking atomic.Bool
}

// done ends the try: whoever waits for it looks again. p.mu is not held.
// While the pool looks whether a login that is through made its master
// (through), the look ends it.
func (t *try) done() {
	if t == nil || t.checking.Load() {
		return
	}
	t.end()
}

func (t *try) end() {
	t.once.Do(func() {
		t.p.mu.Lock()
		t.endLocked()
		t.p.mu.Unlock()
	})
}

// doneLocked is done with p.mu held.
func (t *try) doneLocked() {
	if t == nil || t.checking.Load() {
		return
	}
	t.once.Do(t.endLocked)
}

// masterLate is how long after a login is through the pool still looks
// for the master it should have made: ssh opens its socket once the login
// is through, before the command it runs answers.
var masterLate = 250 * time.Millisecond

// through ends t once its login is known to be through (its first byte, a
// session that says it runs, a good end). Where it should have made a
// master and none listens on its socket by masterLate, ssh went on without
// one (it could not make its socket: a folder that takes none, full or
// read only, or a socket removed by a policy, which ssh says on standard
// error only), so the socket is kept as one that shares nothing for as
// long as a resolved path is (sockKept): logins there go by the rule of a
// site that shares nothing, side by side once it has answered, and none
// waits for a master that does not come.
func (t *try) through() {
	if t == nil {
		return
	}
	if t.sock == "" || masterLive(t.sock) {
		t.done()
		return
	}
	if !t.checking.CompareAndSwap(false, true) {
		return
	}
	go func() {
		for end := time.Now().Add(masterLate); time.Now().Before(end); time.Sleep(masterPoll) {
			if masterLive(t.sock) {
				t.end()
				return
			}
		}
		t.p.mu.Lock()
		t.p.unshared[t.sock] = time.Now()
		t.p.mu.Unlock()
		t.end()
	}()
}

func (t *try) endLocked() {
	if t.rider {
		delete(t.p.riders[t.site], t)
		if len(t.p.riders[t.site]) == 0 {
			delete(t.p.riders, t.site)
		}
	} else if t.p.tries[t.site] == t.w {
		delete(t.p.tries, t.site)
	}
	close(t.w)
}

// tryLocked is the try a login to site with key about to start is: a
// rider where sock (sockFor) has a live master; nil where logins there
// share nothing (sock "") and the system has answered since it was last
// tried. Where another try there is under way, or, with no live master, a
// rider, it is what to wait for before looking again. p.mu is held.
func (p *Pool) tryLocked(site, key, sock string) (t *try, wait <-chan struct{}) {
	if at, ok := p.unshared[sock]; ok && sock != "" {
		if time.Since(at) < sockKept {
			// Logins there were through and made no master (through).
			sock = ""
		} else {
			delete(p.unshared, sock)
		}
	}
	if sock != "" {
		if masterLive(sock) {
			t = &try{p: p, site: site, key: key, w: make(chan struct{}), rider: true, sock: sock}
			if p.riders[site] == nil {
				p.riders[site] = map[*try]bool{}
			}
			p.riders[site][t] = true
			return t, nil
		}
		for r := range p.riders[site] {
			return nil, r.w
		}
	} else if p.answered[site] {
		return nil, nil
	}
	if w, ok := p.tries[site]; ok {
		return nil, w
	}
	t = &try{p: p, site: site, key: key, w: make(chan struct{}), sock: sock}
	p.tries[site] = t.w
	if sock != "" {
		go t.watch(sock)
	}
	return t, nil
}

// startTry waits for any try under way at site, then is mayTry and the
// try a login about to start there on sock (sockFor) is (end it with
// done).
func (p *Pool) startTry(ctx context.Context, site, key, sock string) (*try, error) {
	for {
		p.mu.Lock()
		if err := p.mayTryLocked(ctx, gateID(site, key)); err != nil {
			p.mu.Unlock()
			return nil, err
		}
		t, wait := p.tryLocked(site, key, sock)
		p.mu.Unlock()
		if wait == nil {
			return t, nil
		}
		select {
		case <-wait:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// noteUnreached keeps err as what a try at site with key was told, just
// now.
func (p *Pool) noteUnreached(site, key string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if was, ok := p.unreached[gateID(site, key)]; !ok || was.err.Error() != err.Error() {
		for _, f := range p.onUnreached {
			go f()
		}
	}
	p.unreached[gateID(site, key)] = unreached{err: err, at: time.Now(), signIn: signInRe.MatchString(err.Error())}
	delete(p.answered, site)
	delete(p.signedIn, gateID(site, key))
}

// noteReached ends what was kept of a try at site with key that failed,
// and tells who asked to be (OnReached) where that sign-in had failed, or
// goes through for the first time.
func (p *Pool) noteReached(site, key string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	gid := gateID(site, key)
	_, was := p.unreached[gid]
	delete(p.unreached, gid)
	p.answered[site] = true
	if p.signedIn[gid] || p.closed {
		return
	}
	p.signedIn[gid] = true
	for _, f := range p.onReached {
		go f(site, key, was)
	}
}

// OnReached has f told, on a goroutine of its own, each time the sign-in
// at site with key goes through after one that failed (was), and the first
// time it does: whatever got there, a search, a transfer, a file opened or
// a Check, f is told here. It says nothing of another person's key.
func (p *Pool) OnReached(f func(site, key string, was bool)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.onReached = append(p.onReached, f)
}

// OnUnreached has f told, on a goroutine of its own, each time a try to
// reach a system fails where the last one there went through, or was told
// something else, or none was made.
func (p *Pool) OnUnreached(f func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.onUnreached = append(p.onUnreached, f)
}

// Unreached is what the last try to open a session on site with key was
// told, where it could not sign in or reach it and nothing has gone
// through since; ok false where none failed.
func (p *Pool) Unreached(site, key string) (err error, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	u, ok := p.unreached[gateID(site, key)]
	return u.err, ok
}

// Auto is ctx without the act it was made for: a call the Studio makes by
// itself on the way (the counts in the status line), which tries no system
// that could not be reached.
func Auto(ctx context.Context) context.Context {
	return context.WithValue(context.WithValue(ctx, actKey{}, nil), everyKey{}, nil)
}

// AutoHeader marks a request the page makes by itself (a page read again
// as the window comes back, a warm-up): every other is for something the
// person did (ActOfRequest).
const AutoHeader = "X-Studio-Auto"

// ActOfRequest is ctx marked as made for something a person did, begun
// now, unless the request says the page made it by itself (AutoHeader), or
// the browser says it is a picture, a sound or a film drawn in the page
// (Sec-Fetch-Dest), which cannot carry the header: those of a chat's
// replies are drawn each time the chat is shown, and a file the person
// opens has made its try with its own read before them.
func ActOfRequest(ctx context.Context, h interface{ Get(string) string }) context.Context {
	if h.Get(AutoHeader) != "" {
		return Auto(ctx)
	}
	switch h.Get("Sec-Fetch-Dest") {
	case "image", "audio", "video", "track":
		return Auto(ctx)
	}
	return Act(ctx, time.Now())
}
