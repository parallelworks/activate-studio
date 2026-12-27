package pwcode

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// The Studio's own daemon, started with the key saved under Settings,
// Accounts while pw is signed in only to another platform: its status
// names no platform and its process hides its environment, as pw v8.6.0
// does. The mark beside its state names that key and its pid, so it runs
// on the key's platform, and it is used.
func TestTheOwnDaemonStartedWithTheSavedKeyIsOnItsPlatform(t *testing.T) {
	ctx := context.Background()
	k := newKeyedStudio(t, keyFor(studioHost))
	k.own.noHost = true
	if _, err := k.s.EnsureDaemon(ctx); err != nil {
		t.Fatal(err)
	}
	if v, err := CreateSession(ctx, k.s.Local(), jsonv.NewObject("workspace", "/w")); err != nil {
		t.Fatal(v, err)
	}
	if err := k.s.allowed(ctx, daemonAt{own: true}, k.s.Status(ctx, k.s.own)); err != nil {
		t.Fatal(err)
	}
}

// Everything else is judged as before, by what its process and pw's
// contexts say: with no key saved (a start given --context of the
// Studio's platform: used; one with none: not), a daemon in the same
// state folder under another pid than the mark's, and the account's own
// daemon.
func TestOnlyTheMarkedOwnDaemonTakesTheKeysPlatform(t *testing.T) {
	ctx := context.Background()
	const pid = 4242424
	refused := func(err error) bool {
		var pe *PlatformError
		return errors.As(err, &pe) && pe.Daemon == otherHost
	}
	st := jsonv.NewObject("pid", float64(pid))
	for name, c := range map[string]struct {
		key, args string
		markPid   int
		at        daemonAt
		used      bool
	}{
		"no key, started with --context of the Studio's platform": {"", "pw code daemon run --context mine", pid, daemonAt{own: true}, true},
		"no key, started with no flag":                            {"", "pw code daemon run", pid, daemonAt{own: true}, false},
		"the key, another pid than the mark's":                    {keyFor(studioHost), "pw code daemon run", pid + 1, daemonAt{own: true}, false},
		"the key, the account's daemon":                           {keyFor(studioHost), "pw code daemon run", pid, daemonAt{}, false},
	} {
		t.Run(name, func(t *testing.T) {
			k := newKeyedStudio(t, c.key)
			os.WriteFile(k.creds, []byte(`{"currentIdentity":"theirs","identities":{"theirs":{"server":"`+otherHost+`","token":"pwt_x.y"},"mine-not-current":{"server":"`+otherHost+`"}}}`), 0o600)
			if c.used {
				os.WriteFile(k.creds, []byte(`{"currentIdentity":"theirs","identities":{"theirs":{"server":"`+otherHost+`","token":"pwt_x.y"},"mine":{"server":"`+studioHost+`","token":"pwt_x.y"}}}`), 0o600)
			}
			k.s.processOf = func(daemonAt, int) (string, error) { return "uid 1\nme 1\nargs " + c.args + "\n", nil }
			state := k.s.ownState()
			os.MkdirAll(state, 0o700)
			noteOwnMark(state, keyMark(AccountsKey(k.s.p)), c.markPid)
			err := k.s.allowed(ctx, c.at, st)
			if c.used && err != nil || !c.used && !refused(err) {
				t.Fatal(err)
			}
		})
	}
}
