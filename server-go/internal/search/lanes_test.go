package search

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// With every place held by people's walks, a seventh person's folder
// opens at once, and so does the folder of a person whose own walk holds a
// place; a seventh walk waits its turn. Each walk runs with its share of
// half the host's threads, never under 2.
func TestAFolderOpensBesideHeldWalks(t *testing.T) {
	dir := t.TempDir()
	hold := filepath.Join(dir, "hold")
	os.WriteFile(hold, nil, 0o644)
	bin := filepath.Join(dir, "bin")
	os.MkdirAll(bin, 0o755)
	// gufi_query's stand-in: a reading of one folder answers at once; a
	// walk waits while hold is there, then says its thread count.
	os.WriteFile(filepath.Join(bin, "gufi_query"), []byte(`#!/bin/bash
one=; n=; prev=
for a in "$@"; do
  [ "$prev" = --max-level ] && [ "$a" = 0 ] && one=1
  [ "$prev" = -n ] && n=$a
  [ "$a" = --path-list ] && { one=; break; }
  prev=$a
done
[ -n "$one" ] && { echo folder; exit 0; }
while [ -e "`+hold+`" ]; do sleep 0.02; done
echo "walk $n"
`), 0o755)
	t.Cleanup(func() { os.Remove(hold) })
	env := map[string]string{"STUDIO_REMOTE_THREADS": "20", "STUDIO_REMOTE_SESSIONS": "4"}
	getenv := func(k string) string { return env[k] }
	pool := remote.New(remote.Options{Getenv: getenv, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		return exec.Command("bash", "-c", command)
	}})
	t.Cleanup(pool.Shutdown)
	e := &Engine{Pool: pool, Getenv: getenv}
	const site = "lanes"
	target := func(who string) *libraries.Target {
		return &libraries.Target{Site: site, Key: who + "-key", Owner: who, GufiBin: bin, IndexRoot: "/ix", AsPerson: true}
	}
	walk := []string{"-n", "16", "-E", "SELECT 'w'"}
	folder := []string{"-n", "1", "--min-level", "0", "--max-level", "0", "-E", "SELECT 'f'"}
	ctx := context.Background()
	cap := e.places().cap
	walks := make(chan string, cap)
	for _, who := range []string{"p1", "p2", "p3", "p4", "p5", "p6"}[:cap] {
		go func() {
			r, err := e.personGufi(ctx, target(who), walk, []string{"/ix"})
			if err != nil {
				t.Error(who, err)
			}
			walks <- strings.TrimSpace(r.Stdout)
		}()
	}
	for end := time.Now().Add(20 * time.Second); e.places().inUse(site) < cap; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%d of %d places taken", e.places().inUse(site), cap)
		}
	}
	opens := func(who string) {
		t.Helper()
		start := time.Now()
		r, err := e.personGufi(ctx, target(who), folder, []string{"/ix"})
		if err != nil || strings.TrimSpace(r.Stdout) != "folder" || time.Since(start) > 5*time.Second {
			t.Fatalf("%s's folder: %q %v after %s", who, r.Stdout, err, time.Since(start))
		}
	}
	opens("p7")
	opens("p1")
	waiting, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	if _, err := e.personGufi(waiting, target("p7"), walk, []string{"/ix"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a seventh walk did not wait: %v", err)
	}
	os.Remove(hold)
	for range cap {
		w := <-walks
		var n int
		if _, err := threadsSaid(w, &n); err != nil || n < 2 || n > 10 {
			t.Errorf("a walk ran with %q", w)
		}
	}
}

func threadsSaid(s string, n *int) (int, error) {
	f := strings.Fields(s)
	if len(f) != 2 || f[0] != "walk" {
		return 0, errors.New("not a walk: " + s)
	}
	v := 0
	for _, c := range f[1] {
		if c < '0' || c > '9' {
			return 0, errors.New("not a number: " + s)
		}
		v = v*10 + int(c-'0')
	}
	*n = v
	return 1, nil
}

// A walk's threads are half the host's, shared among the walks that run
// or wait there, never under 2 nor over half.
func TestAPersonsThreadsAreTheirShare(t *testing.T) {
	e := &Engine{Getenv: func(string) string { return "" }}
	for _, c := range []struct{ host, busy, want int }{
		{16, 0, 8}, {16, 1, 4}, {16, 3, 2}, {16, 40, 2}, {20, 0, 10}, {20, 4, 2}, {64, 0, 32}, {4, 0, 2}, {2, 0, 1}, {1, 3, 1},
	} {
		if got := e.personThreads(c.host, c.busy); got != c.want {
			t.Errorf("host %d, %d others: %d threads, want %d", c.host, c.busy, got, c.want)
		}
	}
	list, _ := listArgs([]string{"a", "b"})
	if oneFolder(append([]string{"-n", "1"}, list...)) || !oneFolder([]string{"--min-level", "0", "--max-level", "0"}) || oneFolder([]string{"--max-level", "1"}) {
		t.Error("a walk over a list of folders, or of more than one level, is not one folder")
	}
	fixed := &Engine{Getenv: func(k string) string { return map[string]string{"STUDIO_PERSON_GUFI_THREADS": "3"}[k] }}
	if got := fixed.personThreads(16, 0); got != 3 {
		t.Errorf("STUDIO_PERSON_GUFI_THREADS=3: %d", got)
	}
}

// A search whose command line would still pass the Linux limit for one
// argument after its values are hidden is answered with a sentence, and
// nothing is run.
func TestAPersonsOverlongSearchIsASentence(t *testing.T) {
	ran := filepath.Join(t.TempDir(), "ran")
	getenv := func(string) string { return "" }
	pool := remote.New(remote.Options{Getenv: getenv, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		os.WriteFile(ran, nil, 0o644)
		return exec.Command("bash", "-c", command)
	}})
	t.Cleanup(pool.Shutdown)
	e := &Engine{Pool: pool, Getenv: getenv}
	tg := &libraries.Target{Site: "long", Key: "k", Owner: "p1", GufiBin: "/nowhere", IndexRoot: "/ix", AsPerson: true}
	long := "SELECT " + strings.Repeat("name, ", 25000) + "name FROM vrpentries;"
	_, err := e.personGufi(context.Background(), tg, []string{"-n", "1", "--min-level", "0", "--max-level", "0", "-E", long}, []string{"/ix"})
	var ae *apierr.Error
	if !errors.As(err, &ae) || ae.Status != 400 || !strings.Contains(ae.Message, "too long") {
		t.Fatalf("an overlong search: %v", err)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Fatal("a command was run")
	}
}

// One person asking many times counts once among those sharing the host's
// threads, and the person asking is not counted.
func TestBusyCountsPeople(t *testing.T) {
	p := newPersonPlaces(2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var held []func()
	for _, who := range []string{"a", "b"} {
		r, err := p.take(ctx, "s", who)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, r)
	}
	for range 5 {
		go p.take(ctx, "s", "a")
	}
	go p.take(ctx, "s", "c")
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		p.mu.Lock()
		n := len(p.queue)
		p.mu.Unlock()
		if n == 6 || time.Now().After(end) {
			break
		}
	}
	if got := p.busy("s", "x"); got != 3 {
		t.Errorf("a, b and c run or wait: busy %d", got)
	}
	if got := p.busy("s", "a"); got != 2 {
		t.Errorf("for a, the others are b and c: busy %d", got)
	}
	for _, r := range held {
		r()
	}
}

// A system that stops reading in the middle of a search's values: the
// search ends when its caller gives up or its time is out, and its place
// is given back at once, for the next person.
func TestAStoppedSystemGivesThePlaceBack(t *testing.T) {
	pool := remote.New(remote.Options{Getenv: func(string) string { return "" }, IndexBase: t.TempDir(), Spawn: func(site, key, command string) *exec.Cmd {
		// The session reads the start of what it is sent, then no more.
		return exec.Command("bash", "-c", `{ head -c 100; exec sleep 20; } | bash -c "$0"`, command)
	}})
	t.Cleanup(pool.Shutdown)
	e := &Engine{Pool: pool, Getenv: func(string) string { return "" }}
	const site = "stops"
	tg := &libraries.Target{Site: site, Key: "p-key", Owner: "p", GufiBin: "/no/gufi", IndexRoot: "/ix", AsPerson: true}
	walk := []string{"-n", "4", "-E", "SELECT '" + strings.Repeat("v", 300_000) + "'"}
	for _, c := range []struct {
		name string
		ctx  func() (context.Context, context.CancelFunc)
	}{
		{"given up", func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(time.Second, cancel)
			return ctx, cancel
		}},
		{"time out", func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), time.Second)
		}},
	} {
		ctx, cancel := c.ctx()
		start := time.Now()
		done := make(chan error, 1)
		go func() {
			_, err := e.personGufi(ctx, tg, walk, []string{"/ix"})
			done <- err
		}()
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("%s: the search answered", c.name)
			}
			if n := e.places().inUse(site); n != 0 {
				t.Errorf("%s: %d places held after it ended", c.name, n)
			}
			if d := time.Since(start); d > 3*time.Second {
				t.Errorf("%s: ended after %s", c.name, d)
			}
		case <-time.After(15 * time.Second):
			t.Fatalf("%s: still waiting after 15 s, %d places held", c.name, e.places().inUse(site))
		}
		cancel()
	}
}

// A person's label walk takes a place beside their own search's, not
// after it, and they are counted once among those sharing the host.
func TestALabelWalkDoesNotWaitForTheSearch(t *testing.T) {
	p := newPersonPlaces(6)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	search, err := p.take(ctx, "s", "a")
	if err != nil {
		t.Fatal(err)
	}
	defer search()
	walk, err := p.take(ctx, "s", "a"+labelKind)
	if err != nil {
		t.Fatalf("the label walk waited for the search: %v", err)
	}
	defer walk()
	if n := p.busy("s", "b"); n != 1 {
		t.Errorf("a's search and walk: busy %d for b, want 1", n)
	}
	if n := p.busy("s", "a"); n != 0 {
		t.Errorf("a's own: busy %d for a, want 0", n)
	}
}
