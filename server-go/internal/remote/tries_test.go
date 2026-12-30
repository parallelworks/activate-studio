package remote

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
)

// refusedSSH is a pool whose logins ssh's sign-in turns down, and an ssh
// site on it, with the first refusal kept.
func refusedSSH(t *testing.T) (*Pool, string, *atomic.Int64) {
	t.Helper()
	p, n := countingPool(t, always(refusing))
	site, err := SSHSite("ada@far.example.com", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.RunOnce(Auto(context.Background()), site, "", []string{"true"}, 10*time.Second, nil); err == nil {
		t.Fatal("the refused login answered")
	}
	if n.Load() != 1 {
		t.Fatalf("the first call: %d logins", n.Load())
	}
	return p, site, n
}

// backdate moves the kept refusal of site with key to at.
func backdate(p *Pool, site, key string, at time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	g := gateID(site, key)
	u := p.unreached[g]
	u.at = at
	p.unreached[g] = u
}

func refusedSaid(err error) bool {
	return err != nil && strings.Contains(err.Error(), "Permission denied")
}

// A look the person set up on a timer (a copy library's) may try a system
// that refused the sign-in at most once an hour, counted for the system
// from its last try of any kind: the first timed look after a refusal, the
// looks of two libraries there, and a second look within the hour of the
// one that tried, are told what the refusal said and make no login.
// Everything else the Studio does by itself stays at never.
func TestATimedLookTriesARefusedSystemAtMostHourly(t *testing.T) {
	p, site, n := refusedSSH(t)
	look := func(key string) error {
		_, err := p.RunOnce(Timed(context.Background()), site, key, []string{"true"}, 10*time.Second, nil)
		return err
	}
	for _, key := range []string{"one", "two", ""} {
		if err := look(key); !refusedSaid(err) {
			t.Fatalf("a timed look within the hour of the refusal: %v", err)
		}
	}
	if n.Load() != 1 {
		t.Fatalf("timed looks within the hour of the refusal: %d logins in all, want 1", n.Load())
	}
	defer func(was time.Duration) { TimedRest = was }(TimedRest)
	TimedRest = time.Hour
	backdate(p, site, "", time.Now().Add(-61*time.Minute))
	if err := look("one"); !refusedSaid(err) || n.Load() != 2 {
		t.Fatalf("a timed look an hour after the refusal: %v, %d logins, want 2", err, n.Load())
	}
	for _, key := range []string{"one", "two", ""} {
		if err := look(key); !refusedSaid(err) {
			t.Fatalf("a timed look within the hour of the one that tried: %v", err)
		}
	}
	if _, err := p.RunOnce(Auto(context.Background()), site, "", []string{"true"}, 10*time.Second, nil); !refusedSaid(err) {
		t.Fatalf("a call the Studio makes by itself: %v", err)
	}
	if n.Load() != 2 {
		t.Fatalf("timed looks within the hour, of two libraries: %d logins in all, want 2", n.Load())
	}
}

// A refused Check, or any other try, starts the hour again: a timed look
// 14 minutes after it makes no login, though no timed look has tried yet.
func TestATimedLookWaitsAnHourFromAPressThatWasRefused(t *testing.T) {
	p, site, n := refusedSSH(t)
	defer func(was time.Duration) { TimedRest = was }(TimedRest)
	TimedRest = time.Hour
	if _, err := p.RunOnce(Act(context.Background(), time.Now()), site, "", []string{"true"}, 10*time.Second, nil); !refusedSaid(err) || n.Load() != 2 {
		t.Fatalf("a Check: %v, %d logins, want 2", err, n.Load())
	}
	backdate(p, site, "", time.Now().Add(-14*time.Minute))
	if _, err := p.RunOnce(Timed(context.Background()), site, "", []string{"true"}, 10*time.Second, nil); !refusedSaid(err) || n.Load() != 2 {
		t.Fatalf("a timed look 14 minutes after a refused Check: %v, %d logins, want 2", err, n.Load())
	}
}

// An assistant's tool call is no act of its own: a turn of many searches
// tries a system that refused at most once in ten minutes, even where the
// request it came in was marked as an act, and is told in between what the
// refusal said.
func TestAToolCallTriesARefusedSystemAtMostOnceInTenMinutes(t *testing.T) {
	p, site, n := refusedSSH(t)
	call := func() error {
		ctx := ToolCall(Act(context.Background(), time.Now().Add(time.Hour)))
		_, err := p.RunOnce(ctx, site, "", []string{"true"}, 10*time.Second, nil)
		return err
	}
	for i := range 5 {
		if err := call(); !refusedSaid(err) {
			t.Fatalf("search %d: %v", i+1, err)
		}
	}
	if n.Load() != 2 {
		t.Fatalf("five tool calls: %d logins in all, want 2", n.Load())
	}
	defer func(was time.Duration) { ToolRest = was }(ToolRest)
	ToolRest = 0
	if err := call(); !refusedSaid(err) || n.Load() != 3 {
		t.Fatalf("a tool call ten minutes on: %v, %d logins, want 3", err, n.Load())
	}
}

// A job a press starts on a context of its own (Update now, Rebuild)
// tries as the press would: once, for a press after the refusal; a job
// with nothing carried, or the press's second call, makes no login.
func TestAJobCarriesThePressThatStartedIt(t *testing.T) {
	p, site, n := refusedSSH(t)
	job := func(from context.Context) error {
		ctx := Carry(context.Background(), from)
		_, err := p.RunOnce(ctx, site, "", []string{"true"}, 10*time.Second, nil)
		return err
	}
	if err := job(context.Background()); !refusedSaid(err) || n.Load() != 1 {
		t.Fatalf("a job with no press: %v, %d logins", err, n.Load())
	}
	press := Act(context.Background(), time.Now())
	if err := job(press); !refusedSaid(err) || n.Load() != 2 {
		t.Fatalf("the press's job: %v, %d logins, want 2", err, n.Load())
	}
	if err := job(press); !refusedSaid(err) || n.Load() != 2 {
		t.Fatalf("the same press again: %v, %d logins, want 2", err, n.Load())
	}
	backdate(p, site, "", time.Now().Add(-2*TimedRest))
	if err := job(Timed(context.Background())); !refusedSaid(err) || n.Load() != 3 {
		t.Fatalf("a timed look's job, an hour on: %v, %d logins, want 3", err, n.Load())
	}
}

// A login that runs only gufi_query (the session's loop refused, the
// sign-in taken) ends what was kept of an earlier refusal, and the
// request goes on with the act it came with: the first Check after the
// sign-in is put right gets the answer, not the old refusal.
func TestALoginThatRunsOnlyGufiQueryEndsAKeptRefusal(t *testing.T) {
	var n atomic.Int64
	p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		if n.Add(1) == 1 {
			return exec.Command("bash", "-c", refusing)
		}
		return exec.Command("sh", "-c", `case "$0" in gufi_query*) echo "gufi_query 0.8" ;; *) echo "only gufi_query is allowed" >&2; exit 1 ;; esac`, command)
	}})
	t.Cleanup(p.Shutdown)
	if _, err := p.Run(Auto(context.Background()), "cluster", "k", []string{"gufi_query", "-V"}, 10*time.Second); !refusedSaid(err) {
		t.Fatalf("the refused login: %v", err)
	}
	r, err := p.Run(Act(context.Background(), time.Now()), "cluster", "k", []string{"gufi_query", "-V"}, 10*time.Second)
	if err != nil || strings.TrimSpace(r.Stdout) != "gufi_query 0.8" {
		t.Fatalf("a Check once the sign-in works, on an account that runs only gufi_query: %q %v", r.Stdout, err)
	}
	if err, ok := p.Unreached("cluster", "k"); ok {
		t.Errorf("the refusal is still kept: %v", err)
	}
	if r, err := p.Run(Auto(context.Background()), "cluster", "k", []string{"gufi_query", "-V"}, 10*time.Second); err != nil || r.Code != 0 {
		t.Errorf("a call the Studio makes by itself afterwards: %+v %v", r, err)
	}
}

// A first call to a system not yet answered holds the others there only
// until its login is known to be taken: a call that runs for minutes and
// has written its first byte lets a second one through beside it.
func TestALongFirstCallHoldsNoOneOnceItWrites(t *testing.T) {
	p, _ := countingPool(t, always(""))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := make(chan error, 1)
	go func() {
		_, err := p.RunOnce(ctx, "cluster", "k", []string{"sh", "-c", "echo started; sleep 120"}, 10*time.Minute, nil)
		first <- err
	}()
	time.Sleep(300 * time.Millisecond)
	t0 := time.Now()
	r, err := p.RunOnce(context.Background(), "cluster", "k", []string{"echo", "x"}, 20*time.Second, nil)
	if err != nil || r.Stdout != "x\n" {
		t.Fatalf("the second call: %q %v", r.Stdout, err)
	}
	if d := time.Since(t0); d > 5*time.Second {
		t.Fatalf("the second call waited %v for the first", d)
	}
	select {
	case err := <-first:
		t.Fatalf("the first call ended: %v", err)
	default:
	}
}

// One that writes nothing holds the others no longer than a refused login
// can take (tryHold), and a call waiting for it counts the wait in its own
// timeout.
func TestASilentFirstCallHoldsOthersAtMostAWhile(t *testing.T) {
	p, _ := countingPool(t, always(""))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go p.RunOnce(ctx, "cluster", "k", []string{"sleep", "120"}, 10*time.Minute, nil)
	time.Sleep(300 * time.Millisecond)
	t0 := time.Now()
	_, err := p.RunOnce(context.Background(), "cluster", "k", []string{"echo", "x"}, time.Second, nil)
	var ae *apierr.Error
	if !errors.As(err, &ae) || ae.Status != 504 {
		t.Fatalf("a call of 1 s behind a silent first one: %v", err)
	}
	if d := time.Since(t0); d > 4*time.Second {
		t.Fatalf("it gave up after %v, past its own timeout", d)
	}
	defer SetTryHoldForTests(500 * time.Millisecond)()
	go p.RunOnce(ctx, "other", "k", []string{"sleep", "120"}, 10*time.Minute, nil)
	time.Sleep(100 * time.Millisecond)
	t0 = time.Now()
	r, err := p.RunOnce(context.Background(), "other", "k", []string{"echo", "x"}, 20*time.Second, nil)
	if err != nil || r.Stdout != "x\n" {
		t.Fatalf("the second call: %q %v", r.Stdout, err)
	}
	if d := time.Since(t0); d > 5*time.Second {
		t.Fatalf("the second call waited %v", d)
	}
}
