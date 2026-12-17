// Package pwssh is what the Studio makes of a `pw ssh` that never logged
// in: its machine closed the connection, or took none, before the login, so
// nothing the Studio meant to run there ran and it may be tried again. An
// ssh server drops new connections when many are logging in at once
// (MaxStartups) or their address made failed ones lately
// (PerSourcePenalties), and the platform's tunnel to it can be down.
package pwssh

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// Waits is how long each further try waits after the one before it was
// dropped; there is one more try than there are waits. A variable for tests.
var Waits = []time.Duration{time.Second, 3 * time.Second, 7 * time.Second}

// DroppedError is a connection to Site closed before the login. Nothing of
// the request it was for reached the machine.
type DroppedError struct {
	Site string
	// Said is what pw ssh said, for a log and an answer's details.
	Said string
	// tried: Do has given up on it, so a Do around that one does too.
	tried bool
}

// Error says it to a person.
func (e *DroppedError) Error() string {
	return remote.ShortName(e.Site) + " is not accepting connections now. Try again in a minute."
}

// Unwrap gives a route the status and the words to answer with.
func (e *DroppedError) Unwrap() error { return apierr.New(http.StatusBadGateway, "%s", e.Error()) }

// Of is the DroppedError in err, or nil.
func Of(err error) *DroppedError {
	var d *DroppedError
	if errors.As(err, &d) {
		return d
	}
	return nil
}

// stamp is how the pw CLI starts a line it logs: the time and the level.
var stamp = regexp.MustCompile(`\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\S*\s+\[[A-Z]+\]\s*`)

// Plain is what the pw CLI said without the time and level of its log.
func Plain(said string) string { return stamp.ReplaceAllString(said, "") }

// Dropped is the DroppedError for a pw ssh to site that ended with stderr,
// or nil where it ended otherwise. The CLI's last line decides: it says
// "failed to start SSH connection" only where the ssh handshake or login
// failed, before it opened any session, while a warning of a handshake it
// got over comes earlier. A login the machine refused is not one: another
// try is refused the same way, and counts against the person there. Nor is
// a machine whose host key is not the one ACTIVATE has for it, or for which
// it has none: that one was not to be connected to.
func Dropped(site, stderr string) *DroppedError {
	last := ""
	for _, l := range strings.Split(stderr, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			last = l
		}
	}
	said := Plain(last)
	if !strings.Contains(said, "failed to start SSH connection: ") {
		return nil
	}
	for _, refusal := range []string{"unable to authenticate", "no common algorithm", "host key"} {
		if strings.Contains(strings.ToLower(said), refusal) {
			return nil
		}
	}
	return &DroppedError{Site: site, Said: said}
}

// Do runs try, and again while its connection is dropped before the login
// (its error has a DroppedError), after each of Waits. It gives up when ctx
// ends, with the drop where there was one.
func Do(ctx context.Context, try func() error) error {
	for n := 0; ; n++ {
		err := try()
		d := Of(err)
		if d == nil || d.tried {
			return err
		}
		if n >= len(Waits) || ctx.Err() != nil {
			d.tried = true
			return err
		}
		t := time.NewTimer(Waits[n])
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			d.tried = true
			return err
		}
	}
}
