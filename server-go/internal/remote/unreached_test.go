package remote

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// refusing is a login that ssh's sign-in turns down.
const refusing = "echo 'me@box: Permission denied (publickey).' >&2; exit 255; "

// The kinds of call the Studio makes, each as it would make it by itself.
func everyKind(p *Pool, ctx context.Context) []func() error {
	run := func(ctx context.Context) func() error {
		return func() error {
			_, err := p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 10*time.Second)
			return err
		}
	}
	return []func() error{
		run(ctx),
		run(AsPersonReading(ctx)),
		func() error {
			_, err := p.RunOnce(ctx, "cluster", "k", []string{"echo", "x"}, 10*time.Second, nil)
			return err
		},
	}
}

// A system that refused the sign-in is not signed in to again by anything
// the Studio does by itself: twenty rounds of every kind of call make no
// login, and each is told what the refusal said. Neither does a call for
// something a person began before the refusal. A person's act begun after
// it tries once, however many calls it makes at once; the next act once
// more.
func TestARefusedSystemIsNotSignedInToByItself(t *testing.T) {
	p, n := countingPool(t, always(refusing))
	before := time.Now()
	auto := Auto(context.Background())
	if _, err := p.Run(auto, "cluster", "k", []string{"echo", "x"}, 10*time.Second); err == nil {
		t.Fatal("the refused login answered")
	}
	if n.Load() != 1 {
		t.Fatalf("the first call: %d logins", n.Load())
	}
	for range 20 {
		for _, call := range append(everyKind(p, auto), everyKind(p, Act(context.Background(), before))...) {
			if err := call(); err == nil || !strings.Contains(err.Error(), "Permission denied") {
				t.Fatalf("a call after the refusal: %v", err)
			}
		}
	}
	if n.Load() != 1 {
		t.Fatalf("twenty rounds of calls made by the Studio itself: %d logins, want 1", n.Load())
	}
	for i := range 2 {
		act := Act(context.Background(), time.Now())
		var wg sync.WaitGroup
		for range 4 {
			for _, call := range everyKind(p, act) {
				wg.Go(func() { call() })
			}
		}
		wg.Wait()
		if want := int64(2 + i); n.Load() != want {
			t.Fatalf("act %d: %d logins in all, want %d", i+1, n.Load(), want)
		}
	}
	if err, ok := p.Unreached("cluster", "k"); !ok || !strings.Contains(err.Error(), "Permission denied") {
		t.Errorf("what is kept of the refusal: %v %v", err, ok)
	}
}

// A system not yet answered is tried once at a time: a Studio starting,
// asking for several things at once of a system that refuses, makes one
// login, not one per thing.
func TestAFirstTryIsOneLogin(t *testing.T) {
	p, n := countingPool(t, always("sleep 0.3; "+refusing))
	auto := Auto(context.Background())
	var wg sync.WaitGroup
	for range 5 {
		for _, call := range everyKind(p, auto) {
			wg.Go(func() { call() })
		}
	}
	wg.Wait()
	if n.Load() != 1 {
		t.Fatalf("15 calls at once to a system that refuses: %d logins, want 1", n.Load())
	}
}

// Once the sign-in works again (a person's act goes through), what was
// kept of the refusal ends and the Studio's own calls go as before.
func TestASignInThatWorksAgainEndsIt(t *testing.T) {
	p, n := countingPool(t, func(n int64) string {
		if n == 1 {
			return refusing
		}
		return ""
	})
	auto := Auto(context.Background())
	if _, err := p.Run(auto, "cluster", "k", []string{"echo", "x"}, 10*time.Second); err == nil {
		t.Fatal("the refused login answered")
	}
	if r, err := p.Run(Act(context.Background(), time.Now()), "cluster", "k", []string{"echo", "x"}, 10*time.Second); err != nil || r.Stdout != "x\n" {
		t.Fatalf("a person's act after the sign-in works: %q %v", r.Stdout, err)
	}
	if _, ok := p.Unreached("cluster", "k"); ok {
		t.Error("the refusal is still kept after a call went through")
	}
	for _, call := range everyKind(p, auto) {
		if err := call(); err != nil {
			t.Errorf("a call made by the Studio itself afterwards: %v", err)
		}
	}
	if n.Load() < 2 {
		t.Errorf("%d logins", n.Load())
	}
}

// A system that answers is unaffected: its first login is the try, and
// once it has answered, calls run side by side as before.
func TestAnAnsweringSystemRunsSideBySide(t *testing.T) {
	dir := t.TempDir()
	p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		return exec.Command("bash", "-c", command)
	}})
	t.Cleanup(p.Shutdown)
	auto := Auto(context.Background())
	if _, err := p.Run(auto, "cluster", "k", []string{"true"}, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	barrier := `touch "$0/$1"; i=0; while [ "$(ls "$0" | wc -l)" -lt 3 ]; do i=$((i+1)); [ $i -gt 100 ] && exit 9; sleep 0.05; done`
	var wg sync.WaitGroup
	var bad atomic.Int64
	for i := range 3 {
		wg.Go(func() {
			r, err := p.Run(auto, "cluster", "k", []string{"bash", "-c", barrier, dir, string(rune('a' + i))}, 20*time.Second)
			if err != nil || r.Code != 0 {
				bad.Add(1)
			}
		})
	}
	wg.Wait()
	if bad.Load() != 0 {
		t.Fatalf("%d of 3 calls did not run side by side", bad.Load())
	}
}

// A warm-up is the Studio's own: after the shared connection was refused
// it opens none, until a person's act there has gone through.
func TestAWarmUpLeavesARefusedSystemAlone(t *testing.T) {
	run := filepath.Join(t.TempDir(), "run")
	os.MkdirAll(run, 0o700)
	env := map[string]string{"XDG_RUNTIME_DIR": run}
	var ups atomic.Int64
	refuse := atomic.Bool{}
	refuse.Store(true)
	p := New(Options{Getenv: func(k string) string { return env[k] }, IndexBase: t.TempDir(),
		SSHLocal: func(args []string, _ time.Duration) LocalResult {
			if !strings.Contains(strings.Join(args, " "), "-N -f") {
				return LocalResult{Code: 255}
			}
			ups.Add(1)
			if refuse.Load() {
				return LocalResult{Code: 255, Stderr: "me@box: Permission denied (publickey).\n"}
			}
			return LocalResult{Code: 0}
		},
		Spawn: func(site, key, command string) *exec.Cmd { return exec.Command("bash", "-c", command) }})
	t.Cleanup(p.Shutdown)
	site, err := SSHSite("ada@far.example.com", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	again := func() string {
		p.mu.Lock()
		delete(p.warming, site) // past the minute between warm-ups
		p.mu.Unlock()
		return p.Warm(site)()
	}
	if got := again(); got != "failed" || ups.Load() != 1 {
		t.Fatalf("the first warm-up: %q, %d shared connections asked", got, ups.Load())
	}
	for range 5 {
		if got := again(); got != "unreached" {
			t.Fatalf("a warm-up after the refusal: %q", got)
		}
	}
	if ups.Load() != 1 {
		t.Fatalf("warm-ups after the refusal asked %d shared connections in all, want 1", ups.Load())
	}
	if _, err := p.Run(Auto(context.Background()), site, "k", []string{"true"}, 10*time.Second); err == nil {
		t.Fatal("a call the Studio made by itself went to the refused system")
	}
	refuse.Store(false)
	if _, err := p.Run(Act(context.Background(), time.Now()), site, "k", []string{"true"}, 10*time.Second); err != nil {
		t.Fatalf("a person's act once the sign-in works: %v", err)
	}
	if got := again(); got != "opened" || ups.Load() != 2 {
		t.Errorf("a warm-up after the act went through: %q, %d shared connections asked", got, ups.Load())
	}
}

// A request is a person's act unless the page says it made it by itself.
func TestARequestIsAnActUnlessThePageMadeItByItself(t *testing.T) {
	h := http.Header{}
	if at, ok := ActOf(ActOfRequest(context.Background(), h)); !ok || time.Since(at) > time.Minute {
		t.Errorf("a plain request: %v %v", at, ok)
	}
	h.Set(AutoHeader, "1")
	if _, ok := ActOf(ActOfRequest(Act(context.Background(), time.Now()), h)); ok {
		t.Error("a request the page made by itself is an act")
	}
}

// A picture drawn in the page (a chat reply's, each time the chat is
// shown) cannot carry the header; the browser's Sec-Fetch-Dest says what
// it is, and it is the page's own. A frame, and a fetch, stay acts.
func TestAPictureInThePageIsNoAct(t *testing.T) {
	for dest, act := range map[string]bool{"image": false, "video": false, "audio": false, "track": false, "iframe": true, "empty": true, "document": true, "": true} {
		h := http.Header{}
		if dest != "" {
			h.Set("Sec-Fetch-Dest", dest)
		}
		if _, ok := ActOf(ActOfRequest(context.Background(), h)); ok != act {
			t.Errorf("Sec-Fetch-Dest %q: an act %v, want %v", dest, ok, act)
		}
	}
}

// A system that did not answer (no login was tried there) is tried by the
// Studio itself again once a rest has passed; one that refused the sign-in
// is not, however long.
func TestASystemThatDidNotAnswerIsTriedAgainAfterARest(t *testing.T) {
	defer SetUnreachedRestForTests(200 * time.Millisecond)()
	for _, c := range []struct {
		said  string
		again int64
	}{
		{"echo 'ssh: connect to host box port 22: Connection refused' >&2; exit 255; ", 2},
		{refusing, 1},
	} {
		p, n := countingPool(t, always(c.said))
		auto := Auto(context.Background())
		call := func() { p.Run(auto, "cluster", "k", []string{"echo", "x"}, 10*time.Second) }
		call()
		call()
		if n.Load() != 1 {
			t.Fatalf("%q, at once: %d logins", c.said, n.Load())
		}
		time.Sleep(300 * time.Millisecond)
		call()
		call()
		if n.Load() != c.again {
			t.Errorf("%q, after the rest: %d logins, want %d", c.said, n.Load(), c.again)
		}
	}
}
