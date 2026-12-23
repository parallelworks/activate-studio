package remote

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A system that stops reading while a request is written to it: the
// request ends at its time limit, or as soon as it is given up on, and the
// session is dropped, so the next request runs on a new one.
func TestASystemThatStopsReadingEndsTheRequest(t *testing.T) {
	saved := writeGrace
	writeGrace = 300 * time.Millisecond
	t.Cleanup(func() { writeGrace = saved })
	big := strings.Repeat("x", 300000)
	for _, how := range []string{"limit", "given up"} {
		spawned := 0
		p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
			spawned++
			if spawned == 1 {
				return exec.Command("bash", "-c", "echo "+readyLine+"; exec sleep 60")
			}
			return exec.Command("bash", "-c", command)
		}})
		ctx := context.Background()
		limit := time.Second
		if how == "given up" {
			limit = time.Minute
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, time.Second)
			defer cancel()
		}
		start := time.Now()
		_, err := p.Run(ctx, "cluster", "k", []string{"true", big}, limit)
		if err == nil || time.Since(start) > 3*time.Second {
			t.Fatalf("%s: %v after %s", how, err, time.Since(start))
		}
		var r Result
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			if r, err = p.Run(context.Background(), "cluster", "k", []string{"echo", "next"}, 5*time.Second); err == nil || time.Now().After(end) {
				break
			}
		}
		if err != nil || strings.TrimSpace(r.Stdout) != "next" || spawned != 2 {
			t.Fatalf("%s: the next request: %+v %v, %d sessions", how, r, err, spawned)
		}
		p.Shutdown()
	}
}

// A request given up on as it is sent, before its write has run, does not
// end the session others are using: many such, beside requests that wait
// their turn on the same session, and none of those fails.
func TestARequestGivenUpAsItIsSentLeavesTheSession(t *testing.T) {
	env := map[string]string{"STUDIO_REMOTE_SESSIONS": "1"}
	var mu sync.Mutex
	spawned := 0
	p := New(Options{Getenv: func(k string) string { return env[k] }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		mu.Lock()
		spawned++
		mu.Unlock()
		return exec.Command("bash", "-c", command)
	}})
	t.Cleanup(p.Shutdown)
	if _, err := p.Run(context.Background(), "cluster", "k", []string{"true"}, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var failed atomic.Int32
	stop := make(chan struct{})
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				r, err := p.Run(context.Background(), "cluster", "k", []string{"bash", "-c", "sleep 0.01; echo ok"}, 10*time.Second)
				if err != nil || strings.TrimSpace(r.Stdout) != "ok" {
					failed.Add(1)
					t.Errorf("a request beside them: %q %v", r.Stdout, err)
				}
			}
		}()
	}
	for i := 0; i < 300; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			p.Run(ctx, "cluster", "k", []string{"true"}, 10*time.Second)
		}()
		cancel()
		<-done
	}
	close(stop)
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	if failed.Load() != 0 || spawned != 1 {
		t.Errorf("%d requests failed, %d sessions made", failed.Load(), spawned)
	}
}

// No request outlives its limit, or its caller giving up, by more than the
// grace, whatever the account at the other end does: answer before it has
// read the request, answer late, twice, never, half a line, or never read.
// Each is asked a large request and small ones behind it on one session,
// some given up on and some left to their limit.
func TestNoRequestOutlivesItsLimitAndTheGrace(t *testing.T) {
	saved := writeGrace
	writeGrace = time.Second
	t.Cleanup(func() { writeGrace = saved })
	accounts := map[string]string{
		"answers early": "echo " + readyLine + "; read -r -N 100 x; echo '0 o e'; exec sleep 300",
		"answers late":  "echo " + readyLine + "; while read -r l; do sleep 3; echo '0 o e'; done",
		"answers twice": "echo " + readyLine + "; while read -r l; do echo '0 o e'; echo '0 o e'; done",
		"never answers": "echo " + readyLine + "; while read -r l; do :; done",
		"half a line":   "echo " + readyLine + "; read -r l; printf '0 o'; exec sleep 300",
		"never reads":   "echo " + readyLine + "; exec sleep 300",
	}
	big := strings.Repeat("x", 300000)
	limit := time.Second
	bound := limit + writeGrace + 1500*time.Millisecond
	for name, script := range accounts {
		p := New(Options{Getenv: func(k string) string {
			if k == "STUDIO_REMOTE_SESSIONS" {
				return "1"
			}
			return ""
		}, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
			return exec.Command("bash", "-c", script, command)
		}})
		var wg sync.WaitGroup
		var mu sync.Mutex
		var late []string
		for i := 0; i < 6; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				time.Sleep(time.Duration(i) * 150 * time.Millisecond)
				ctx := context.Background()
				lim := limit
				if i%2 == 1 {
					// Given up on by its caller at 1 s, its own limit far off.
					lim = time.Minute
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, limit)
					defer cancel()
				}
				v := "small"
				if i == 0 {
					v = big
				}
				t0 := time.Now()
				p.Run(ctx, "cluster", "k", []string{"true", v}, lim)
				if d := time.Since(t0); d > bound {
					mu.Lock()
					late = append(late, fmt.Sprintf("request %d after %s", i, d.Round(100*time.Millisecond)))
					mu.Unlock()
				}
			}()
		}
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			late = append(late, "some still waiting after 30 s")
		}
		p.Shutdown()
		if len(late) > 0 {
			t.Errorf("%s: past %s: %v", name, bound, late)
		}
	}
}
