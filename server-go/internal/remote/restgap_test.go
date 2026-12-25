package remote

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// holdEnd holds the k-th session end p notes (endHeld) until the
// returned release is called: held is closed once it is held.
func holdEnd(t *testing.T, p *Pool, k int) (held <-chan struct{}, release func()) {
	h, r := make(chan struct{}), make(chan struct{})
	var n atomic.Int64
	f := func(of *Pool) {
		if of == p && n.Add(1) == int64(k) {
			close(h)
			<-r
		}
	}
	endHeld.Store(&f)
	var once sync.Once
	release = func() { once.Do(func() { close(r) }) }
	t.Cleanup(func() { release(); endHeld.Store(nil) })
	return h, release
}

// readingsMeanwhile sends n readings while an end is held, gives them time
// to open a login if they would, and returns the logins opened by then and
// a wait for the readings' errors.
func readingsMeanwhile(p *Pool, logins *atomic.Int64, n int, argv []string) (int64, func() []error) {
	ctx := AsPersonReading(context.Background())
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { _, errs[i] = p.Run(ctx, "cluster", "k", argv, 10*time.Second) })
	}
	time.Sleep(400 * time.Millisecond)
	return logins.Load(), func() []error { wg.Wait(); return errs }
}

// A login that prints too much: from the moment its session is known to
// end, readings open no other login, and once the account's rest is set
// they are told it.
func TestNoLoginWhileALoudSessionEnds(t *testing.T) {
	p, n := countingPool(t, always("yes banner; "))
	held, release := holdEnd(t, p, 1)
	first := make(chan error, 1)
	go func() {
		_, err := p.Run(AsPersonReading(context.Background()), "cluster", "k", []string{"echo", "x"}, 10*time.Second)
		first <- err
	}()
	<-held
	during, wait := readingsMeanwhile(p, n, 5, []string{"echo", "x"})
	release()
	errs := wait()
	if during != 1 || n.Load() != 1 {
		t.Errorf("logins while the loud session ended: %d, after: %d", during, n.Load())
	}
	for i, err := range append(errs, <-first) {
		if !errors.Is(err, ErrLoginPrintsTooMuch) {
			t.Errorf("reading %d: %v", i, err)
		}
	}
}

// The second login in a row refused: from the moment it is known to have
// ended, readings open no third login; they are told the rest once it is
// set. The first refused login still lets the second open.
func TestNoLoginWhileASecondRefusalEnds(t *testing.T) {
	p, n := countingPool(t, always("echo 'login refused here' >&2; exit 1; "))
	held, release := holdEnd(t, p, 2)
	ctx := AsPersonReading(context.Background())
	if _, err := p.Run(ctx, "cluster", "k", []string{"echo", "x"}, 10*time.Second); err == nil || !strings.Contains(err.Error(), "login refused here") {
		t.Fatalf("the first refused login: %v", err)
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
	for i, err := range append(errs, <-second) {
		if _, _, resting := Resting(err); err == nil || !strings.Contains(err.Error(), "login refused here") || (i < len(errs) && !resting) {
			t.Errorf("reading %d: %v", i, err)
		}
	}
}

// A reading whose session loses its folder a second time: from the moment
// that session is known to have ended, readings open no other login; they
// are told the rest once it is set.
func TestNoLoginWhileASecondFolderLossEnds(t *testing.T) {
	base := t.TempDir()
	var n atomic.Int64
	// Each session's folder is in a TMPDIR of its own, which the reading
	// below removes as it runs: lost while it runs, however long the
	// login took.
	p := New(Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		n.Add(1)
		return exec.Command("bash", "-c", `export TMPDIR=$(mktemp -d `+filepath.Join(base, "s.XXXXXX")+`); `+command)
	}})
	t.Cleanup(p.Shutdown)
	held, release := holdEnd(t, p, 2)
	first := make(chan error, 1)
	go func() {
		_, err := p.Run(AsPersonReading(context.Background()), "cluster", "k", []string{"bash", "-c", `rm -rf "$TMPDIR"; sleep 1; echo x`}, 10*time.Second)
		first <- err
	}()
	<-held
	during, wait := readingsMeanwhile(p, &n, 3, []string{"echo", "x"})
	release()
	errs := wait()
	if during != 2 || n.Load() != 2 {
		t.Errorf("logins while the second folder loss ended: %d, after: %d", during, n.Load())
	}
	for i, err := range append(errs, <-first) {
		if !errors.Is(err, ErrLoopFolderGone) {
			t.Errorf("reading %d: %v", i, err)
		}
	}
}
