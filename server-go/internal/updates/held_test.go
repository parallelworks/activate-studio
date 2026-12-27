package updates

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// waiting runs waitUnheld in the background; ended closes as it returns.
func waiting(u *Updater) (ended chan error) {
	ended = make(chan error, 1)
	go func() { ended <- u.waitUnheld() }()
	return ended
}

func endsWithin(t *testing.T, ended chan error, d time.Duration) {
	t.Helper()
	select {
	case err := <-ended:
		if err != nil {
			t.Fatalf("the wait ended with %v", err)
		}
	case <-time.After(d):
		t.Fatalf("the wait did not end within %v", d)
	}
}

func stillWaiting(t *testing.T, ended chan error, d time.Duration, what string) {
	t.Helper()
	select {
	case err := <-ended:
		t.Fatalf("%s: the wait ended (%v)", what, err)
	case <-time.After(d):
	}
}

// On Windows an install waits before it replaces the app while the app
// window's page holds text not saved, says so in the status, and goes on
// once the page says it no longer does.
func TestTheWindowsInstallWaitsForTextNotSaved(t *testing.T) {
	u, _ := windowsFixture(t, "v1.140")
	u.o.Timings.HeldPoll = 10 * time.Millisecond
	endsWithin(t, waiting(u), time.Second)

	u.Hold(true)
	ended := waiting(u)
	stillWaiting(t, ended, 100*time.Millisecond, "text held")
	if s := u.Status(); !s.HeldForText || s.State != "installing" {
		t.Fatalf("status while held: %s, heldForText %v", s.State, s.HeldForText)
	}
	u.Hold(false)
	endsWithin(t, ended, time.Second)
	if u.Status().HeldForText {
		t.Fatal("the status still says held")
	}
}

// A page that is gone stops holding once its lease runs out; a page that
// renews it keeps the install waiting past one length.
func TestALeaseNotRenewedRunsOut(t *testing.T) {
	u, _ := windowsFixture(t, "v1.140")
	u.o.Timings.Held, u.o.Timings.HeldPoll = 150*time.Millisecond, 10*time.Millisecond

	u.Hold(true)
	ended := waiting(u)
	for i := 0; i < 8; i++ {
		time.Sleep(50 * time.Millisecond)
		u.Hold(true)
	}
	stillWaiting(t, ended, 50*time.Millisecond, "renewed for 400 ms")
	endsWithin(t, ended, 2*time.Second)
}

// A computer that sleeps during the wait: a look that comes much later than
// asked gives the lease one more full length, so waking does not install
// before the page has renewed it.
func TestAWakeGivesTheLeaseOneMoreLength(t *testing.T) {
	u, _ := windowsFixture(t, "v1.140")
	u.o.Timings.Held, u.o.Timings.HeldPoll = 300*time.Millisecond, 10*time.Millisecond
	var slept atomic.Int64
	prev := wallNow
	wallNow = func() time.Time { return time.Now().Round(0).Add(time.Duration(slept.Load())) }
	t.Cleanup(func() { wallNow = prev })

	u.Hold(true)
	ended := waiting(u)
	time.Sleep(200 * time.Millisecond)
	// The wall clock jumps an hour between two looks: the computer slept.
	slept.Store(int64(time.Hour))
	// Without the extra length the lease would end at 300 ms.
	stillWaiting(t, ended, 300*time.Millisecond, "after the wake")
	endsWithin(t, ended, 2*time.Second)
}

// The server stopping ends the wait with an error, never with an install.
func TestTheWaitEndsWhenTheStudioStops(t *testing.T) {
	u, _ := windowsFixture(t, "v1.140")
	u.o.Timings.HeldPoll = 10 * time.Millisecond
	u.Hold(true)
	ended := waiting(u)
	stillWaiting(t, ended, 50*time.Millisecond, "held")
	u.Stop()
	select {
	case err := <-ended:
		if err == nil || !strings.Contains(err.Error(), "stopped") {
			t.Fatalf("ended with %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("the wait went on after the stop")
	}
}

// macOS and Linux reopen for the update, and never wait here.
func TestOtherSystemsDoNotWait(t *testing.T) {
	for _, flavor := range []string{"macos", "linux"} {
		fx := newFixture(t, flavor, "v1.140", nodeLayout)
		fx.u.Hold(true)
		endsWithin(t, waiting(fx.u), time.Second)
	}
}

// The page's lease: PUT while it holds text, DELETE once it does not, on a
// Studio of one person only. The body names no file.
func TestTheHeldRoute(t *testing.T) {
	u, _ := windowsFixture(t, "v1.140")
	mux := http.NewServeMux()
	Routes(u, mux, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ask := func(method string) int {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(method, "/api/updates/held", nil))
		return rec.Code
	}
	if code := ask("PUT"); code != 200 || u.heldAt.IsZero() {
		t.Fatalf("PUT: %d, held %v", code, !u.heldAt.IsZero())
	}
	if code := ask("DELETE"); code != 200 || !u.heldAt.IsZero() {
		t.Fatalf("DELETE: %d, held %v", code, !u.heldAt.IsZero())
	}
	u.o.AuthEnabled = true
	if code := ask("PUT"); code != 409 || !u.heldAt.IsZero() {
		t.Fatalf("PUT where people sign in: %d, held %v", code, !u.heldAt.IsZero())
	}
}

// Roll back takes the same path as an install: it waits for text not saved
// before it replaces anything, and goes on once it is saved or discarded.
// (The Linux fixture stands in for Windows, whose swap runs only there.)
func TestRollBackWaitsForTextNotSaved(t *testing.T) {
	prev := holdsForText
	holdsForText = func(string) bool { return true }
	t.Cleanup(func() { holdsForText = prev })
	fx := updated(t, "linux")
	fx.u.o.Timings.HeldPoll = 10 * time.Millisecond
	fx.u.o.InUse = func(string) []int { return nil }
	os.Remove(filepath.Join(fx.data, "updates", "pending.json"))
	if !fx.u.retirePrevious() {
		t.Fatal("not removed")
	}
	fx.mu.Lock()
	fx.restarts = nil
	fx.mu.Unlock()
	fx.u.Hold(true)
	if code, body := call(fx, "POST", "/api/updates/rollback", nil); code != 200 {
		t.Fatalf("rollback %d %s", code, body)
	}
	end := time.Now().Add(15 * time.Second)
	for !fx.u.Status().HeldForText {
		if time.Now().After(end) {
			t.Fatalf("the rollback never waited: %s %q", fx.u.Status().State, deref(fx.u.Status().Error))
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	fx.mu.Lock()
	restarted := len(fx.restarts)
	fx.mu.Unlock()
	if v := fx.versionIn(fx.app); v != "v1.140" || restarted != 0 || exists(filepath.Join(fx.data, "updates", "pending.json")) {
		t.Fatalf("while held: app %s, restarts %d, pending.json %v", v, restarted, exists(filepath.Join(fx.data, "updates", "pending.json")))
	}
	if code, _ := call(fx, "DELETE", "/api/updates/held", nil); code != 200 {
		t.Fatalf("DELETE %d", code)
	}
	if s := fx.settle(); s.State != "restarting" || s.HeldForText {
		t.Fatalf("the rollback ended %s %q, held %v", s.State, deref(s.Error), s.HeldForText)
	}
	if v := fx.versionIn(fx.app); v != "v1.139" {
		t.Fatalf("rolled back to %s", v)
	}
}
