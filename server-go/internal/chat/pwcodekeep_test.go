//go:build !windows

package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
)

// outageBed is this computer's piko while pw is gone: its daemon's socket
// with nothing on it, and a pw that fails each start and counts them. The
// clock is the test's own.
type outageBed struct {
	t     *testing.T
	m     *Module
	base  string
	f     *fakePW
	sock  string
	pw    string
	runs  string
	mu    sync.Mutex
	clock time.Time
}

func newOutageBed(t *testing.T) *outageBed {
	dir := t.TempDir()
	b := &outageBed{t: t, f: &fakePW{script: helloTurn}, sock: filepath.Join(dir, "code.sock"), pw: filepath.Join(dir, "bin", "pw"), runs: filepath.Join(dir, "runs"), clock: time.Unix(1_800_000_000, 0)}
	b.writePW("exit 1")
	m, srv, _, _ := newTestModule(t, map[string]string{"PW_CODE_SOCKET": b.sock, "PW_CLI": b.pw})
	b.base = srv.URL
	m.A.Providers.PlatformAvailable = func(*http.Request, string) bool { return true }
	daemon := pwcode.New(m.pf)
	was := pwSites
	pwSites = func() *agentsites.Sites { return &agentsites.Sites{P: m.pf, Daemon: daemon} }
	t.Cleanup(func() { pwSites = was })
	m.pf.FindCLI()
	m.forgetPWCodeAvailability("")
	m.pw.mu.Lock()
	m.pw.now = b.now
	m.pw.mu.Unlock()
	b.m = m
	return b
}

func (b *outageBed) now() time.Time { b.mu.Lock(); defer b.mu.Unlock(); return b.clock }

func (b *outageBed) pass(d time.Duration) { b.mu.Lock(); b.clock = b.clock.Add(d); b.mu.Unlock() }

// writePW puts a pw in place that counts its runs, then does then.
func (b *outageBed) writePW(then string) {
	os.MkdirAll(filepath.Dir(b.pw), 0o755)
	tmp := b.pw + ".new"
	if err := os.WriteFile(tmp, []byte("#!/bin/sh\necho run >> '"+b.runs+"'\n"+then+"\n"), 0o755); err != nil {
		b.t.Fatal(err)
	}
	if err := os.Rename(tmp, b.pw); err != nil {
		b.t.Fatal(err)
	}
}

func (b *outageBed) starts() int {
	raw, _ := os.ReadFile(b.runs)
	return strings.Count(string(raw), "run")
}

// back is the daemon answering again, as pw starting it would leave it.
func (b *outageBed) back() { pwcodetest.Listen(b.t, b.sock, b.f) }

// ask is the page's own read of whether piko answers (polling), or a
// person's press where pressed.
func (b *outageBed) ask(pressed bool) string {
	r := httptest.NewRequest(http.MethodGet, "/api/chat/engine", nil)
	ctx := r.Context()
	if pressed {
		ctx = withPress(ctx)
	}
	why, _ := b.m.pwcodeAvailability(ctx, r.WithContext(ctx))
	return why
}

// A press asks afresh: once piko can start, Retry finds it at the first
// press, where the page's own reads keep the failure only a short while.
func TestAPressAsksAfreshWhatFailed(t *testing.T) {
	b := newOutageBed(t)
	if why := b.ask(false); why == "" {
		t.Fatal("piko answered with pw gone")
	}
	b.back()
	b.pass(5 * time.Second)
	if why := b.ask(false); why == "" {
		t.Error("the page's read within the keep asked again")
	}
	if why := b.ask(true); why != "" {
		t.Errorf("a press after piko came back: %q", why)
	}
}

// What the page asks by itself keeps a failure 15 seconds, so piko back on
// this computer shows within that time with no press.
func TestAFailureIsKeptFifteenSeconds(t *testing.T) {
	b := newOutageBed(t)
	b.ask(false)
	b.back()
	b.pass(14 * time.Second)
	if why := b.ask(false); why == "" {
		t.Error("asked again before 15 s")
	}
	b.pass(2 * time.Second)
	if why := b.ask(false); why != "" {
		t.Errorf("16 s on, piko back: %q", why)
	}
}

// A success is kept as before: a press does not ask again what answered.
func TestAPressKeepsASuccess(t *testing.T) {
	b := newOutageBed(t)
	b.back()
	if why := b.ask(false); why != "" {
		t.Fatalf("piko there: %q", why)
	}
	calls := b.f.calls
	b.pass(30 * time.Second)
	if why := b.ask(true); why != "" || b.f.calls != calls {
		t.Errorf("a press asked the daemon again within a minute: %q, %d requests", why, b.f.calls-calls)
	}
}

// A start that fails again and again does not run pw in a loop: three
// windows reading every second for a minute start it once a keep.
func TestPollingStartsPWOnceAKeep(t *testing.T) {
	b := newOutageBed(t)
	for s := 0; s < 60; s++ {
		var wg sync.WaitGroup
		for w := 0; w < 3; w++ {
			wg.Add(1)
			go func() { defer wg.Done(); b.ask(false) }()
		}
		wg.Wait()
		b.pass(time.Second)
	}
	if n := b.starts(); n < 1 || n > 5 {
		t.Errorf("pw started %d times in a minute of three windows' reads", n)
	}
}

// Presses at once share one try.
func TestPressesAtOnceShareOneTry(t *testing.T) {
	b := newOutageBed(t)
	b.writePW("sleep 0.3; exit 1")
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); b.ask(true) }()
	}
	wg.Wait()
	if n := b.starts(); n != 1 {
		t.Errorf("five presses at once started pw %d times", n)
	}
}

// pw put in place again (an install or update by the Studio, or by hand)
// or found at another place changes the answer: the next read asks again,
// within the keep.
func TestANewPWClearsTheKeptFailure(t *testing.T) {
	b := newOutageBed(t)
	b.ask(false)
	n := b.starts()
	b.pass(time.Second)
	b.writePW("exit 1")
	b.ask(false)
	if b.starts() != n+1 {
		t.Errorf("a pw put in place again was not asked: %d starts, want %d", b.starts(), n+1)
	}
	b.pass(time.Second)
	b.ask(false)
	if b.starts() != n+1 {
		t.Errorf("the same pw asked again within the keep: %d starts", b.starts())
	}
	os.Remove(b.pw)
	b.ask(false)
	if b.starts() != n+1 {
		t.Errorf("a pw gone started something: %d", b.starts())
	}
	b.back()
	b.writePW("exit 1")
	if why := b.ask(false); why != "" {
		t.Errorf("pw back, its daemon answering: %q", why)
	}
}

// A machine reached over pw ssh costs a login for each ask: the page's own
// reads keep its failure 5 minutes, this computer's 15 seconds, and piko
// here that did not answer in time (stalled) 2 seconds, as the page asks
// again by itself while it stalls.
func TestAFailureKeepsByWhereItIs(t *testing.T) {
	for _, c := range []struct {
		err  error
		keep time.Duration
	}{
		{&pwcode.DaemonError{Message: "piko daemon unreachable", Unreached: true}, failKeep},
		{&pwcode.DaemonError{Message: "pw://me/c1: closed", Unreached: true, Site: "pw://me/c1"}, reachKeep},
		{&pwcode.DaemonError{Message: "no piko daemon answers on this host"}, failKeep},
		{&pwcode.DaemonError{Message: "piko daemon did not answer in time", Unreached: true, Late: true}, stallKeep},
		{context.DeadlineExceeded, stallKeep},
	} {
		if got := keepOfFailure(c.err); got != c.keep {
			t.Errorf("%v: kept %s, want %s", c.err, got, c.keep)
		}
	}
}

// The outage as it was met by hand: a message in it fails and piko comes
// back. Within the keep the page's own read still says why, while the piko
// menu opened finds piko at once; so does Retry, with no menu opened.
func TestRetryFindsPikoAtTheFirstPress(t *testing.T) {
	for _, press := range []string{"the piko menu", "Retry"} {
		t.Run(press, func(t *testing.T) {
			b := newOutageBed(t)
			c := pwChat(b.m, "")
			if out := sendAs(t, b.m, "", c.ID, "u2", "pwc-1", ""); !strings.Contains(out, "event: error") {
				t.Fatalf("a message with pw gone: %.300s", out)
			}
			b.back()
			b.pass(3 * time.Second)
			if menu := get(t, b.base+"/api/chat/engine?conversation="+c.ID); menu["reason"] == nil {
				t.Errorf("the page's read within the keep: %v", menu)
			}
			if press == "the piko menu" {
				if menu := get(t, b.base+"/api/chat/engine?ask=1&conversation="+c.ID); menu["reason"] != nil || menu["pwcode"] != true {
					t.Errorf("the piko menu opened: %v", menu)
				}
				return
			}
			if out := sendAs(t, b.m, "", c.ID, "u3", "pwc-1", ""); strings.Contains(out, "event: error") || !strings.Contains(out, "event: pwcode") {
				t.Errorf("Retry once piko is back: %.300s", out)
			}
		})
	}
}

// pw gone from its place, and another found on the PATH, then the first
// back: the next read starts piko with the first again, as a pw found at
// another place than before.
func TestPWBackAtItsPlaceIsUsedAgain(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "a", "pw"), filepath.Join(dir, "b", "pw")
	runs := filepath.Join(dir, "runs")
	for _, p := range []string{first, second} {
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("#!/bin/sh\necho "+p+" >> '"+runs+"'\nexit 1\n"), 0o755)
	}
	sock := filepath.Join(dir, "code.sock")
	m, _, _, _ := newTestModule(t, map[string]string{"PW_CODE_SOCKET": sock, "PATH": filepath.Dir(first) + ":" + filepath.Dir(second) + ":/usr/bin:/bin"})
	m.A.Providers.PlatformAvailable = func(*http.Request, string) bool { return true }
	daemon := pwcode.New(m.pf)
	was := pwSites
	pwSites = func() *agentsites.Sites { return &agentsites.Sites{P: m.pf, Daemon: daemon} }
	t.Cleanup(func() { pwSites = was })
	clock := time.Unix(1_800_000_000, 0)
	m.pw.mu.Lock()
	m.pw.now = func() time.Time { return clock }
	m.pw.mu.Unlock()
	m.pf.FindCLI()
	m.forgetPWCodeAvailability("")
	ask := func() {
		r := httptest.NewRequest(http.MethodGet, "/api/chat/engine", nil)
		m.pwcodeAvailability(r.Context(), r)
	}
	last := func() string {
		raw, _ := os.ReadFile(runs)
		l := strings.Split(strings.TrimSpace(string(raw)), "\n")
		return l[len(l)-1]
	}
	ask()
	if last() != first {
		t.Fatalf("started %s, want %s", last(), first)
	}
	os.Rename(first, first+".off")
	m.forgetPWCodeAvailability("")
	ask()
	if last() != second {
		t.Fatalf("with the first gone: started %s", last())
	}
	os.Rename(first+".off", first)
	ask()
	if last() != first {
		t.Errorf("the first back: started %s, want %s", last(), first)
	}
}

// An ask whose page went away while another's check runs does not wait for
// it, and that check goes on for the rest.
func TestAnAskWhosePageWentDoesNotWait(t *testing.T) {
	b := newOutageBed(t)
	b.writePW("sleep 0.5; exit 1")
	first := make(chan string)
	go func() { first <- b.ask(true) }()
	for i := 0; i < 100 && b.starts() == 0; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	r := httptest.NewRequest(http.MethodGet, "/api/chat/engine", nil)
	ctx, cancel := context.WithCancel(r.Context())
	cancel()
	began := time.Now()
	if why, _ := b.m.pwcodeAvailability(ctx, r.WithContext(ctx)); why == "" || time.Since(began) > 200*time.Millisecond {
		t.Errorf("an ask whose page went: %q after %s", why, time.Since(began))
	}
	if why := <-first; why == "" {
		t.Error("the check that went on answered nothing")
	}
	if n := b.starts(); n != 1 {
		t.Errorf("pw started %d times", n)
	}
}

// A check that panics (net/http recovers it) leaves no check behind for the
// next ask to wait on: that one asks itself.
func TestACheckThatPanicsLeavesNoneToWaitOn(t *testing.T) {
	b := newOutageBed(t)
	b.back()
	sites := pwSites
	pwSites = func() *agentsites.Sites { panic("a check that fails") }
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("the check did not panic")
			}
		}()
		b.ask(true)
	}()
	pwSites = sites
	r := httptest.NewRequest(http.MethodGet, "/api/chat/engine", nil)
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if why, _ := b.m.pwcodeAvailability(ctx, r.WithContext(ctx)); why != "" || ctx.Err() != nil {
		t.Errorf("the next ask: %q, %v", why, ctx.Err())
	}
}
