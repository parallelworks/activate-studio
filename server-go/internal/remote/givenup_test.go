package remote

import (
	"context"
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
