package remote

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Readings asked for on a young login, behind longer ones: each starts on
// the system over a login younger than its age, since what waits, waits in
// the Studio and a session is picked as the reading starts.
func TestAReadingStartsOverALoginWithinItsAge(t *testing.T) {
	age := 3 * time.Second
	withLoginAge(t, age)
	s := &loginStand{delay: "0"}
	p := s.pool(t, func(n int) string { return "g" })
	ctx := AsPersonReading(context.Background())
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() { p.Run(ctx, "cluster", "k", []string{"sleep", "7"}, 20*time.Second) })
		time.Sleep(150 * time.Millisecond)
	}
	for i := range 4 {
		wg.Go(func() {
			time.Sleep(1200 * time.Millisecond)
			r, err := p.Run(ctx, "cluster", "k", []string{"bash", "-c", `echo "$STAND_LOGIN $(date +%s%N)"`}, 20*time.Second)
			var n int
			var ns int64
			fmt.Sscan(r.Stdout, &n, &ns)
			s.mu.Lock()
			born := s.born[n]
			s.mu.Unlock()
			if old := time.Unix(0, ns).Sub(born); err != nil || old > age+200*time.Millisecond {
				t.Errorf("reading %d: %v, made over login %d when it was %.1f s old (the age is %s)", i, err, n, old.Seconds(), age)
			}
		})
	}
	wg.Wait()
}

// With one session for the person: readings that wait for it wait in the
// Studio, in the order they were asked for; one given up on while it
// waits, or whose limit passes while it waits, is never sent.
func TestAPersonsReadingsWaitInTheStudioInOrder(t *testing.T) {
	dir := t.TempDir()
	p := New(Options{Getenv: func(k string) string {
		if k == "STUDIO_REMOTE_SESSIONS" {
			return "1"
		}
		return ""
	}, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd { return exec.Command("bash", "-c", command) }})
	t.Cleanup(p.Shutdown)
	ctx := AsPersonReading(context.Background())
	if _, err := p.Run(ctx, "cluster", "k", []string{"true"}, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Go(func() { p.Run(ctx, "cluster", "k", []string{"sleep", "1.5"}, 10*time.Second) })
	time.Sleep(200 * time.Millisecond)
	order := filepath.Join(dir, "order")
	for i := range 5 {
		wg.Go(func() {
			if _, err := p.Run(ctx, "cluster", "k", []string{"bash", "-c", fmt.Sprintf("echo %d >>%s", i, order)}, 10*time.Second); err != nil {
				t.Errorf("reading %d: %v", i, err)
			}
		})
		time.Sleep(30 * time.Millisecond)
	}
	gctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	t0 := time.Now()
	if _, err := p.Run(gctx, "cluster", "k", []string{"touch", filepath.Join(dir, "given-up")}, 10*time.Second); err == nil || time.Since(t0) > time.Second {
		t.Errorf("given up on while it waits: %v after %s", err, time.Since(t0))
	}
	t0 = time.Now()
	if _, err := p.Run(ctx, "cluster", "k", []string{"touch", filepath.Join(dir, "limit")}, 300*time.Millisecond); err == nil || time.Since(t0) > time.Second {
		t.Errorf("its limit passed while it waits: %v after %s", err, time.Since(t0))
	}
	wg.Wait()
	time.Sleep(300 * time.Millisecond)
	got, _ := os.ReadFile(order)
	if strings.Join(strings.Fields(string(got)), " ") != "0 1 2 3 4" {
		t.Errorf("the order they ran in: %q", got)
	}
	for _, f := range []string{"given-up", "limit"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			t.Errorf("a reading that waited and was not made ran: %s", f)
		}
	}
}

// A login that is opening and does not start has a limit of its own,
// then it is dropped and another opens; while it opens, the old login is
// used up to its age.
func TestALoginThatDoesNotOpenIsDropped(t *testing.T) {
	age := 6 * time.Second
	withLoginAge(t, age)
	saved := personOpenLimit
	personOpenLimit = 2 * time.Second
	t.Cleanup(func() { personOpenLimit = saved })
	pidFile := filepath.Join(t.TempDir(), "pid")
	var mu sync.Mutex
	n := 0
	var hungAt time.Time
	p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		mu.Lock()
		defer mu.Unlock()
		n++
		if n == 2 {
			hungAt = time.Now()
			return exec.Command("bash", "-c", "echo $$ >"+pidFile+"; exec sleep 300")
		}
		return exec.Command("bash", "-c", command)
	}})
	t.Cleanup(p.Shutdown)
	ctx := AsPersonReading(context.Background())
	t0 := time.Now()
	var failed []float64
	var hungEnded time.Duration
	for time.Since(t0) < 9*time.Second {
		at := time.Since(t0)
		if _, err := p.Run(ctx, "cluster", "k", []string{"true"}, 500*time.Millisecond); err != nil {
			failed = append(failed, at.Seconds())
		}
		if b, err := os.ReadFile(pidFile); err == nil && hungEnded == 0 {
			if exec.Command("kill", "-0", strings.TrimSpace(string(b))).Run() != nil {
				mu.Lock()
				hungEnded = time.Since(hungAt)
				mu.Unlock()
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	mu.Lock()
	logins := n
	mu.Unlock()
	t.Logf("age %s, opening limit %s: readings failed at %v; %d logins; the login that did not start ended %s after it began", age, personOpenLimit, failed, logins, hungEnded.Round(100*time.Millisecond))
	if hungEnded == 0 || hungEnded > personOpenLimit+time.Second {
		t.Errorf("the login that did not start was not dropped within its limit")
	}
	for _, f := range failed {
		// Before the age the old login answers; after the age, the next
		// login's limit and a new login's start, a new one does.
		if f < age.Seconds()-0.1 || f > (age*4/5+personOpenLimit).Seconds()+1.5 {
			t.Errorf("a reading failed at %.1f s", f)
		}
	}
	if logins < 3 {
		t.Errorf("%d logins: the one that did not start was not followed by another", logins)
	}
}
