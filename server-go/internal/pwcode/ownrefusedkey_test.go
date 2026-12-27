package pwcode

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// refusedOwn is a Studio whose own daemon runs as an earlier start left
// it, without a key, and whose platform the check cannot take as the
// Studio's: started with --context stand, a context pw no longer has
// (after a logout, pw signed in to another platform only), or with no
// --context while pw's current context is another platform's. Its
// status names no platform, as pw v8.6.0's does not, and busy as given.
func refusedOwn(t *testing.T, args string, busy *bool) *keyedStudio {
	t.Helper()
	k := newKeyedStudio(t, "")
	k.own.noHost = true
	k.own.noBusy = busy == nil
	k.own.set("idle", busy != nil && *busy)
	k.s.processOf = func(daemonAt, int) (string, error) { return "uid 1\nme 1\nargs " + args + "\n", nil }
	state := k.s.ownState()
	os.MkdirAll(filepath.Join(state, "pw"), 0o700)
	k.own.up(t, filepath.Join(state, "pw", "code-"+HostKey()+".sock"))
	noteOwnMark(state, "", ownStandInPID)
	return k
}

// The own daemon, idle by its status, which the platform check refuses
// (no platform it can tell, or another): once a key is saved under
// Settings, Accounts it is stopped and started with the key, and a chat
// right away is answered there, with no one stopping it by hand. The
// failure kept from before the key (a minute) is not given again.
func TestAnIdleRefusedOwnDaemonStartsAgainWithTheSavedKey(t *testing.T) {
	for name, args := range map[string]string{
		"no platform it can tell": "pw code daemon run --context stand",
		"another platform":        "pw code daemon run",
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			idle := false
			k := refusedOwn(t, args, &idle)
			// Before the key: refused, and the own daemon's refusal kept.
			if _, err := k.s.EnsureDaemon(ctx); err == nil {
				t.Fatal("used before the key")
			}
			*k.key = keyFor(studioHost)
			// What saving the key runs, then the chat's own check and
			// message within the minute.
			k.s.SettleOwnKey(ctx)
			if _, err := k.s.EnsureDaemon(ctx); err != nil {
				t.Fatal(err)
			}
			if v, err := CreateSession(ctx, k.s.Local(), jsonv.NewObject("workspace", "/w")); err != nil {
				t.Fatal(v, err)
			}
			if _, err := k.s.Local().Call(ctx, "POST", "/v1/sessions/made-own/messages", jsonv.NewObject("text", "hi"), 0); err != nil {
				t.Fatal(err)
			}
			k.own.mu.Lock()
			sent, stops := k.own.sent, k.own.stops
			k.own.mu.Unlock()
			if stops != 1 || len(sent) != 1 || sent[0] != 1 {
				t.Fatalf("stops %d, sent %v", stops, sent)
			}
			if got := k.starts(); len(got) != 1 || !strings.Contains(got[0], "key=set") {
				t.Fatalf("starts %v", got)
			}
		})
	}
}

// The same daemon while its status says busy, or says nothing of busy:
// not stopped, and what the page is given says it waits for piko to
// finish, not which platform it is on. Once idle, it starts with the key.
func TestABusyRefusedOwnDaemonIsLeftAndSaysWhatItWaitsFor(t *testing.T) {
	busy := true
	for name, b := range map[string]*bool{"busy": &busy, "no busy in its status": nil} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			k := refusedOwn(t, "pw code daemon run --context stand", b)
			*k.key = keyFor(studioHost)
			k.s.SettleOwnKey(ctx)
			_, err := k.s.EnsureDaemon(ctx)
			if err == nil || OnAnotherPlatform(err) != nil || OwnWaits(err) == nil {
				t.Fatalf("%v", err)
			}
			if why := err.Error(); !strings.Contains(why, "finishing") || strings.Contains(why, "platform") {
				t.Errorf("said %q", why)
			}
			if n := k.own.stopped(); n != 0 {
				t.Fatalf("%d stops", n)
			}
			// A chat's request meanwhile is told the same.
			if _, err := CreateSession(ctx, k.s.Local(), jsonv.NewObject("workspace", "/w")); OwnWaits(err) == nil {
				t.Fatalf("%v", err)
			}
			// Done: the next request after the pause starts it with the key.
			k.own.mu.Lock()
			k.own.noBusy, k.own.busy = false, false
			k.own.mu.Unlock()
			k.s.ownBusyAt = time.Time{}
			if _, err := k.s.EnsureDaemon(ctx); err != nil {
				t.Fatal(err)
			}
			if n := k.own.stopped(); n != 1 {
				t.Fatalf("%d stops", n)
			}
		})
	}
}

// Only the key's change goes by the status alone: what an update or a
// change of program asks (Busy) still takes a daemon whose sessions
// cannot be read as busy.
func TestBusyStillTakesARefusedDaemonAsBusy(t *testing.T) {
	idle := false
	k := refusedOwn(t, "pw code daemon run --context stand", &idle)
	if !k.s.Busy(context.Background(), k.s.Own()) {
		t.Fatal("not busy")
	}
}
