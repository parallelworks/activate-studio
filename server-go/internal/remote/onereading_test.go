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
// used up to its age. Each reading has a long limit, so that a machine
// that stalls makes it slow, never failed: a reading that started well
// before the age must end before the login that did not start is
// dropped, since one that waited for a new login could not.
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
	t0 := time.Now()
	p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		mu.Lock()
		defer mu.Unlock()
		n++
		// The login opened for the change of login, at 4/5 of the age.
		if n > 1 && hungAt.IsZero() && time.Since(t0) >= age/2 {
			hungAt = time.Now()
			return exec.Command("bash", "-c", "echo $$ >"+pidFile+"; exec sleep 300")
		}
		return exec.Command("bash", "-c", command)
	}})
	t.Cleanup(p.Shutdown)
	ctx := AsPersonReading(context.Background())
	type reading struct {
		at, took time.Duration
		err      error
	}
	var readings []reading
	// When the login that did not start was last seen running, and first
	// seen ended, after it began: looked at between readings, so the
	// first is what tells whether it was dropped in time.
	var hungAlive, hungEnded time.Duration
	for time.Since(t0) < 9*time.Second {
		at := time.Since(t0)
		_, err := p.Run(ctx, "cluster", "k", []string{"true"}, 5*time.Second)
		readings = append(readings, reading{at, time.Since(t0) - at, err})
		if b, err := os.ReadFile(pidFile); err == nil && hungEnded == 0 {
			alive := exec.Command("kill", "-0", strings.TrimSpace(string(b))).Run() == nil
			mu.Lock()
			if alive {
				hungAlive = time.Since(hungAt)
			} else {
				hungEnded = time.Since(hungAt)
			}
			mu.Unlock()
		}
		time.Sleep(50 * time.Millisecond)
	}
	mu.Lock()
	logins, hung := n, hungAt.Sub(t0)
	mu.Unlock()
	slowest := time.Duration(0)
	for _, r := range readings {
		slowest = max(slowest, r.took)
	}
	t.Logf("age %s, opening limit %s: %d readings, the slowest %s; %d logins; the login that did not start began at %s, was last seen running %s after and seen ended %s after", age, personOpenLimit, len(readings), slowest.Round(10*time.Millisecond), logins, hung.Round(100*time.Millisecond), hungAlive.Round(100*time.Millisecond), hungEnded.Round(100*time.Millisecond))
	if hungEnded == 0 || hungAlive > personOpenLimit+time.Second {
		t.Errorf("the login that did not start was not dropped within its limit")
	}
	dropped := hung + personOpenLimit
	after := 0
	for _, r := range readings {
		if r.err != nil {
			t.Errorf("a reading at %.1f s failed after %s: %v", r.at.Seconds(), r.took.Round(10*time.Millisecond), r.err)
		}
		// Before the age the old login answers; the next one answers only
		// once the login that did not start has been dropped.
		if r.at < age-500*time.Millisecond && r.at+r.took >= dropped {
			t.Errorf("a reading at %.1f s waited for a new login: it ended at %.1f s", r.at.Seconds(), (r.at + r.took).Seconds())
		}
		// Answered after the drop: by the login that followed it.
		if r.at+r.took >= dropped && r.err == nil {
			after++
		}
	}
	if logins < 3 || after == 0 {
		t.Errorf("%d logins, %d readings answered after the drop: the one that did not start was not followed by another", logins, after)
	}
}
