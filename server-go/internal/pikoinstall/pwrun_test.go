//go:build !windows

package pikoinstall

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// shortPW gives `pw --version` a short limit for one test.
func shortPW(t *testing.T, limit time.Duration) {
	t.Helper()
	was := pwLimit
	pwLimit = limit
	t.Cleanup(func() { pwLimit = was })
}

// pwScript is a pw at a new path that logs each run's arguments to log.
func pwScript(t *testing.T, body string) (pw, log string) {
	t.Helper()
	dir := t.TempDir()
	pw, log = filepath.Join(dir, "pw"), filepath.Join(dir, "runs")
	if err := os.WriteFile(pw, []byte("#!/bin/sh\necho \"$@\" >> "+log+"\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return pw, log
}

func runsOf(log string) int {
	b, _ := os.ReadFile(log)
	return strings.Count(string(b), "--version")
}

// shortCap ends a run of pw sooner for one test.
func shortCap(t *testing.T, limit time.Duration) {
	t.Helper()
	was := pwCap
	pwCap = limit
	t.Cleanup(func() { pwCap = was })
}

// A pw slow on its first run is not called one that cannot run. A read
// while that run goes on does not wait again, and the run's answer, once
// it comes, is what the next read has: a version too old is seen then.
func TestRunPWSlowRunGoesOn(t *testing.T) {
	shortPW(t, 300*time.Millisecond)
	pw, log := pwScript(t, "sleep 1\necho 'pw version v8.0.0'\n")
	start := time.Now()
	if v, why := runPW(pw); v != "" || why != "" {
		t.Fatalf("slow: %q %q", v, why)
	}
	if v, _ := runPW(pw); v != "" || time.Since(start) > 700*time.Millisecond {
		t.Fatalf("a read meanwhile waited: %q after %s", v, time.Since(start))
	}
	time.Sleep(1200 * time.Millisecond)
	if v, why := runPW(pw); v != "v8.0.0" || why != "" {
		t.Fatalf("once it answered: %q %q", v, why)
	}
	if n := runsOf(log); n != 1 {
		t.Fatalf("%d runs", n)
	}
}

// A run ended for taking too long is not kept: the next read runs pw again.
func TestRunPWTimeoutIsNotKept(t *testing.T) {
	shortPW(t, 200*time.Millisecond)
	shortCap(t, 400*time.Millisecond)
	slow := filepath.Join(t.TempDir(), "slow")
	os.WriteFile(slow, nil, 0o644)
	pw, log := pwScript(t, "[ -f "+slow+" ] && exec sleep 5\necho 'pw version v8.6.0'\n")
	if v, why := runPW(pw); v != "" || why != "" {
		t.Fatalf("slow: %q %q", v, why)
	}
	// The run is ended at the cap (and the wait for its output after).
	deadline := time.Now().Add(5 * time.Second)
	for {
		pwMu.Lock()
		_, running := pwCalls[pw]
		pwMu.Unlock()
		if !running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the run was not ended")
		}
		time.Sleep(50 * time.Millisecond)
	}
	os.Remove(slow)
	if v, why := runPW(pw); v != "v8.6.0" || why != "" {
		t.Fatalf("then quick: %q %q", v, why)
	}
	if n := runsOf(log); n != 2 {
		t.Fatalf("%d runs", n)
	}
}

// A pw that fails is said so for failKept without running it again, then
// run again: a library put back does not change its file.
func TestRunPWFailureIsKeptForAWhileOnly(t *testing.T) {
	was := failKept
	failKept = 200 * time.Millisecond
	t.Cleanup(func() { failKept = was })
	bad := filepath.Join(t.TempDir(), "bad")
	os.WriteFile(bad, nil, 0o644)
	pw, log := pwScript(t, "[ -f "+bad+" ] && { echo 'pw: cannot load libfoo' >&2; exit 3; }\necho 'pw version v8.6.0'\n")
	if v, why := runPW(pw); v != "" || why != "stops as it starts: pw: cannot load libfoo" {
		t.Fatalf("failing: %q %q", v, why)
	}
	os.Remove(bad)
	if _, why := runPW(pw); why == "" || runsOf(log) != 1 {
		t.Fatalf("within the while: %q, %d runs", why, runsOf(log))
	}
	time.Sleep(250 * time.Millisecond)
	if v, why := runPW(pw); v != "v8.6.0" || why != "" {
		t.Fatalf("after: %q %q", v, why)
	}
	// An answer is kept until the file changes.
	runPW(pw)
	if n := runsOf(log); n != 2 {
		t.Fatalf("%d runs", n)
	}
}

// Reads that come together wait for one run of pw.
func TestRunPWOneRunForReadsTogether(t *testing.T) {
	pw, log := pwScript(t, "sleep 0.4\necho 'pw version v8.6.0'\n")
	var wg sync.WaitGroup
	got := make([]string, 8)
	for i := range got {
		wg.Add(1)
		go func(i int) { defer wg.Done(); got[i], _ = runPW(pw) }(i)
	}
	wg.Wait()
	for i, v := range got {
		if v != "v8.6.0" {
			t.Fatalf("read %d: %q", i, v)
		}
	}
	if n := runsOf(log); n != 1 {
		t.Fatalf("%d runs", n)
	}
}

// A status read of piko's state runs pw once, waiting at most one limit,
// and has both answers from it: the version and why there is none.
func TestLookRunsPWOnce(t *testing.T) {
	shortPW(t, 300*time.Millisecond)
	m := testModule(t, map[string]string{})
	pw, log := pwScript(t, "sleep 3\n")
	m.FindPW = func() string { return pw }
	r, _ := http.NewRequest("GET", "http://studio.test/", nil)
	start := time.Now()
	o := m.Look(r)
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("the read took %s", took)
	}
	if o.Installed == nil || o.Installed.Version != "" || o.Installed.CannotRun != "" {
		t.Fatalf("offer: %+v", o.Installed)
	}
	if n := runsOf(log); n != 1 {
		t.Fatalf("%d runs of pw --version", n)
	}
	// A second read while that run goes on does not wait.
	start = time.Now()
	m.Look(r)
	if took := time.Since(start); took > 200*time.Millisecond || runsOf(log) != 1 {
		t.Fatalf("a second read took %s, %d runs", took, runsOf(log))
	}
	// One that fails gives why from the same run.
	pw2, log2 := pwScript(t, "echo 'pw: cannot load libfoo' >&2\nexit 3\n")
	m.FindPW = func() string { return pw2 }
	if o := m.Look(r); o.Installed == nil || o.Installed.CannotRun != "stops as it starts: pw: cannot load libfoo" || runsOf(log2) != 1 {
		t.Fatalf("failing: %+v, %d runs", o.Installed, runsOf(log2))
	}
}

func TestFirstLineCutsByCharacters(t *testing.T) {
	l := firstLine("\n  " + strings.Repeat("é", 300) + "\nnext")
	if l != strings.Repeat("é", 200) {
		t.Fatalf("%d runes, %q...", len([]rune(l)), l[:10])
	}
}

// A pw whose loader is missing is said so, not called missing itself.
func TestRunPWMissingLoaderIsSaid(t *testing.T) {
	pw := filepath.Join(t.TempDir(), "pw")
	os.WriteFile(pw, []byte("#!/no/such/loader\n"), 0o755)
	if _, why := runPW(pw); why != "needs a program loader this computer does not have" {
		t.Fatalf("%q", why)
	}
}

// A read does not join a run of the file Update or Install replaced: it
// runs the new file.
func TestRunPWDoesNotJoinARunOfAnotherFile(t *testing.T) {
	shortPW(t, 2*time.Second)
	pw, _ := pwScript(t, "sleep 1\necho 'pw version v8.0.0'\n")
	done := make(chan string)
	go func() { v, _ := runPW(pw); done <- v }()
	time.Sleep(200 * time.Millisecond)
	// Replaced as Update does: a new file moved into place.
	next := pw + ".new"
	os.WriteFile(next, []byte("#!/bin/sh\necho 'pw version v8.6.0'\n"), 0o755)
	if err := os.Rename(next, pw); err != nil {
		t.Fatal(err)
	}
	if v, _ := runPW(pw); v != "v8.6.0" {
		t.Fatalf("the new file read %q", v)
	}
	if v := <-done; v != "v8.0.0" {
		t.Fatalf("the old run read %q", v)
	}
	// The old run's answer is not kept for the new file.
	if v, _ := runPW(pw); v != "v8.6.0" {
		t.Fatalf("after the old run ended: %q", v)
	}
}
