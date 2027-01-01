package remote

import (
	"context"
	"time"
)

// WatchSignIn looks for the shared master every signInLook for the first
// signInOften, as a sign-in is typed, then every signInSeldom: a terminal
// left at a password prompt, or whose login shares nothing in the end,
// never brings it up, and may stay open for days.
var (
	signInLook   = 500 * time.Millisecond
	signInOften  = 3 * time.Minute
	signInSeldom = 15 * time.Second
	lookMaster   = masterLive
)

// WatchSignIn watches, until ctx ends, for site's shared connection to
// come up while a person's own ssh to it runs: the Studio's terminal signs
// in over the shared connection (InteractiveCommand), so a master that was
// not there as it began and is there now is a sign-in that went through.
// The computer takes sign-ins then, so a refusal kept there is cleared, as
// a call that goes through clears it (noteReached), and the Studio's own
// calls there go on without a Check. Nothing is done where logins share
// nothing (pw ssh, Windows, the site's own options) or a master was
// already there.
func (p *Pool) WatchSignIn(ctx context.Context, site string) {
	if !IsSSH(site) {
		return
	}
	// As they are as it begins: a test may change them after.
	often, every, seldom, live := signInOften, signInLook, signInSeldom, lookMaster
	sock := p.sockFor(site, "")
	if sock == "" || live(sock) {
		return
	}
	began := time.Now()
	look := time.NewTimer(every)
	defer look.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-look.C:
		}
		if time.Since(began) < often {
			look.Reset(every)
		} else {
			look.Reset(seldom)
		}
		if live(sock) {
			p.noteReached(site, "")
			return
		}
	}
}
