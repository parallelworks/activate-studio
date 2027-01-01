package remote

import (
	"context"
	"time"
)

// signInLook is how often WatchSignIn looks for the shared master.
var signInLook = 500 * time.Millisecond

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
	sock := p.sockFor(site, "")
	if sock == "" || masterLive(sock) {
		return
	}
	look := time.NewTicker(signInLook)
	defer look.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-look.C:
		}
		if masterLive(sock) {
			p.noteReached(site, "")
			return
		}
	}
}
