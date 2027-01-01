//go:build !windows

package remote

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// quickAsk makes the waits of a call that hears nothing short for a test;
// STUDIO_TEST_REAL_WAITS=1 keeps the Studio's own (to measure). It gives
// the longest a cut may take.
func quickAsk(t *testing.T) time.Duration {
	quick(t)
	if os.Getenv("STUDIO_TEST_REAL_WAITS") == "1" {
		return askFirst + answerWait + 6*time.Second
	}
	was := [...]time.Duration{askFirst, askAgain, answerWait}
	askFirst, askAgain, answerWait = 1500*time.Millisecond, 2*time.Second, time.Second
	t.Cleanup(func() { askFirst, askAgain, answerWait = was[0], was[1], was[2] })
	return 6 * time.Second
}

// A query, or a file's preview, on a kept session over a connection that
// died: the first press gives up in a time of its own with the computer's
// name, not after ssh gives up two minutes later, and signs in nowhere.
// The next press proves the connection and goes over a new one.
func TestAQueryOverADeadConnectionGivesUpInItsOwnTime(t *testing.T) {
	longest := quickAsk(t)
	s := startSSHD(t)
	if _, err := s.p.Run(press(), s.site, "", []string{"echo", "x"}, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	old := s.masterOf()
	before := s.signIns()
	s.dropOld()
	began := time.Now()
	_, err := s.p.Run(press(), s.site, "", []string{"echo", "q"}, 120*time.Second)
	took := time.Since(began)
	if err == nil || !strings.Contains(err.Error(), SiteName(s.site)+" did not answer in ") || took > longest {
		t.Fatalf("the query over the dead connection: %v after %v", err, took)
	}
	t.Logf("the first press: %v after %v", err, took.Round(100*time.Millisecond))
	if n := s.signIns(); n != before {
		t.Fatalf("sign-ins: %d, want %d", n, before)
	}
	if m := s.masterOf(); m != old {
		t.Fatalf("master %q, was %s: nothing is ended without a proof", m, old)
	}
	began = time.Now()
	r, err := s.p.Run(press(), s.site, "", []string{"echo", "y"}, 30*time.Second)
	if took := time.Since(began); err != nil || strings.TrimSpace(r.Stdout) != "y" || took > 5*time.Second {
		t.Fatalf("the next press: %+v %v after %v", r, err, took)
	}
	if n := s.signIns(); n != before+2 {
		t.Fatalf("sign-ins after the next press: %d, want %d", n, before+2)
	}
}

// The same for a call run once (a query with input, a host that runs only
// gufi_query).
func TestACallRunOnceOverADeadConnectionGivesUpInItsOwnTime(t *testing.T) {
	longest := quickAsk(t)
	s := startSSHD(t)
	old := s.shareUp()
	before := s.signIns()
	s.dropOld()
	began := time.Now()
	_, err := s.p.RunOnce(press(), s.site, "", []string{"echo", "q"}, 120*time.Second, nil)
	took := time.Since(began)
	if err == nil || !strings.Contains(err.Error(), SiteName(s.site)+" did not answer in ") || took > longest {
		t.Fatalf("the call over the dead connection: %v after %v", err, took)
	}
	if n := s.signIns(); n != before {
		t.Fatalf("sign-ins: %d, want %d", n, before)
	}
	if m := s.masterOf(); m != old {
		t.Fatalf("master %q, was %s", m, old)
	}
}

// A query over a big index says nothing for minutes on a connection that
// works: the master answers for it, and it is never cut, on a kept session
// or run once.
func TestALongSilentQueryIsNotCut(t *testing.T) {
	quickAsk(t)
	s := startSSHD(t)
	old := s.shareUp()
	before := s.signIns()
	r, err := s.p.Run(press(), s.site, "", []string{"sh", "-c", "sleep 7; echo done"}, 30*time.Second)
	if err != nil || strings.TrimSpace(r.Stdout) != "done" {
		t.Fatalf("kept session: %+v %v", r, err)
	}
	r, err = s.p.RunOnce(press(), s.site, "", []string{"sh", "-c", "sleep 7; echo done"}, 30*time.Second, nil)
	if err != nil || strings.TrimSpace(r.Stdout) != "done" {
		t.Fatalf("run once: %+v %v", r, err)
	}
	if n := s.signIns(); n != before {
		t.Fatalf("sign-ins: %d, want %d", n, before)
	}
	if m := s.masterOf(); m != old {
		t.Fatalf("master %q, was %s", m, old)
	}
}

// Where a login's shell takes 8 s to start, the master's answer still
// comes at once (before any shell there), so a silent query is not cut.
func TestASlowShellDoesNotCutAWorkingQuery(t *testing.T) {
	quickAsk(t)
	dir := t.TempDir()
	s := startSSHDConf(t, slowShell(t, dir, 8))
	if _, err := s.p.Run(press(), s.site, "", []string{"echo", "x"}, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	old := s.masterOf()
	os.WriteFile(filepath.Join(dir, "slow"), nil, 0o644)
	r, err := s.p.Run(press(), s.site, "", []string{"sh", "-c", "sleep 5; echo done"}, 30*time.Second)
	if err != nil || strings.TrimSpace(r.Stdout) != "done" {
		t.Fatalf("the query: %+v %v", r, err)
	}
	if m := s.masterOf(); m != old {
		t.Fatalf("master %q, was %s", m, old)
	}
}

// A file read slowly over a slow link says something every moment: it is
// not asked about, and not cut.
func TestAPreviewMovingBytesIsNotCut(t *testing.T) {
	quickAsk(t)
	s := startSSHD(t)
	old := s.shareUp()
	r, err := s.p.Run(press(), s.site, "", []string{"sh", "-c", "i=0; while [ $i -lt 12 ]; do printf x; sleep 0.5; i=$((i+1)); done"}, 30*time.Second)
	if err != nil || strings.TrimSpace(r.Stdout) != strings.Repeat("x", 12) {
		t.Fatalf("the read: %+v %v", r, err)
	}
	if m := s.masterOf(); m != old {
		t.Fatalf("master %q, was %s", m, old)
	}
}

// A piko turn's tool calls are one act, made as the turn began
// (chat.toolCallContext): after a silence, with new sign-ins refused, the
// turn's first search proves the connection with one refused connection,
// and its later searches are told the refusal without another; the next
// turn the person starts tries once more.
func TestATurnTriesOnceAndKeepsItsRefusal(t *testing.T) {
	quick(t)
	s := startSSHD(t)
	s.shareUp()
	s.dropOld()
	s.quiet()
	s.refuse(true)
	turn := Act(Auto(context.Background()), time.Now())
	before := s.settled()
	for i := 0; i < 3; i++ {
		if _, err := s.p.RunOnce(turn, s.site, "", []string{"echo", "y"}, 10*time.Second, nil); err == nil || !SignInText(err.Error()) {
			t.Fatalf("search %d of the turn: %v", i+1, err)
		}
	}
	if n := s.settled(); n != before+1 {
		t.Fatalf("connections in the turn: %d, want %d", n, before+1)
	}
	next := Act(Auto(context.Background()), time.Now())
	if _, err := s.p.RunOnce(next, s.site, "", []string{"echo", "y"}, 10*time.Second, nil); err == nil || !SignInText(err.Error()) {
		t.Fatalf("the next turn: %v", err)
	}
	if n := s.settled(); n != before+2 {
		t.Fatalf("connections after the next turn: %d, want %d", n, before+2)
	}
}
