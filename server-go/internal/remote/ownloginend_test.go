package remote

import (
	"context"
	"strings"
	"testing"
	"time"
)

// holdPicks holds each of p's person's readings between its pick and its
// queue (pickHeld) until its session has said it runs or its end is
// settled: a login that ends as the reading gets ready.
func holdPicks(t *testing.T, p *Pool) {
	f := func(of *Pool, c *channel) {
		if of == p {
			<-c.ready
		}
	}
	pickHeld.Store(&f)
	t.Cleanup(func() { pickHeld.Store(nil) })
}

// A reading whose own login was refused and ended before the reading was
// queued is told that refusal, as one queued in time is, and opens no
// second login.
func TestAReadingWhoseLoginEndedFirstIsToldItsRefusal(t *testing.T) {
	p, n := countingPool(t, always("echo 'login refused here' >&2; exit 1; "))
	holdPicks(t, p)
	_, err := p.Run(AsPersonReading(context.Background()), "cluster", "k", []string{"echo", "x"}, 10*time.Second)
	if err == nil || !strings.Contains(err.Error(), "login refused here") {
		t.Errorf("the reading: %v", err)
	}
	if _, _, resting := Resting(err); resting || n.Load() != 1 {
		t.Errorf("logins: %d, resting %v", n.Load(), resting)
	}
}

// TestNoLoginWhileASecondRefusalEnds with each reading held between its
// pick and its queue until its login has ended.
func TestNoLoginWhileASecondRefusalEndsBeforeTheReadingIsQueued(t *testing.T) {
	p, n := countingPool(t, always("echo 'login refused here' >&2; exit 1; "))
	holdPicks(t, p)
	held, release := holdEnd(t, p, 2)
	ctx := AsPersonReading(context.Background())
	first := make(chan error, 1)
	go func() {
		_, err := p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 10*time.Second)
		first <- err
	}()
	select {
	case err := <-first:
		if err == nil || !strings.Contains(err.Error(), "login refused here") || n.Load() != 1 {
			t.Fatalf("the first refused login: %v, logins %d", err, n.Load())
		}
	case <-time.After(5 * time.Second):
		// It opened the second login, whose end is held.
		t.Fatalf("the first reading waits, logins %d", n.Load())
	}
	second := make(chan error, 1)
	go func() {
		_, err := p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 10*time.Second)
		second <- err
	}()
	<-held
	during, wait := readingsMeanwhile(p, n, 5, []string{"echo", "x"})
	release()
	errs := wait()
	if during != 2 || n.Load() != 2 {
		t.Errorf("logins while the second refusal ended: %d, after: %d", during, n.Load())
	}
	select {
	case err := <-second:
		errs = append(errs, err)
	case <-time.After(5 * time.Second):
		t.Fatal("the second reading waits")
	}
	for i, err := range errs {
		if _, _, resting := Resting(err); err == nil || !strings.Contains(err.Error(), "login refused here") || (i < len(errs)-1 && !resting) {
			t.Errorf("reading %d: %v", i, err)
		}
	}
}
