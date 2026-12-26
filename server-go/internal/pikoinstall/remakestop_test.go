//go:build !windows

package pikoinstall

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// moved is lab at another address with another key: a change piko takes as
// its remove, then its add.
var moved = StudioEndpoint{URL: "https://lab2.example.org:8443/v1", Token: "tok-moved", Models: []string{"coder", "fast"}}

// stopOnce stops the Studio's change at point, once (stopAt), doing then
// what also comes before the stop.
func stopOnce(t *testing.T, point string, then func()) {
	t.Helper()
	done := false
	stopAt = func(p string) bool {
		if p != point || done {
			return false
		}
		done = true
		if then != nil {
			then()
		}
		return true
	}
	t.Cleanup(func() { stopAt = nil })
}

// changedAndStopped hands lab to piko, saves moved, and stops the Studio at
// point of the change that follows.
func changedAndStopped(t *testing.T, way, point string, then func(b *endpointBed)) *endpointBed {
	t.Helper()
	b := newEndpointBed(t, "")
	keyWay(b, way)
	if _, err := b.m.Hand(context.Background(), lab, ""); err != nil {
		t.Fatal(err)
	}
	b.m.StudioEndpoint = func() *StudioEndpoint { c := moved; return &c }
	stopOnce(t, point, func() {
		if then != nil {
			then(b)
		}
	})
	b.m.FollowLater(b.m.StudioEndpoint)
	if !b.m.Settled(10 * time.Second) {
		t.Fatal("the change did not end")
	}
	stopAt = nil
	return b
}

// startedAgain starts the Studio again with its endpoint e, as chat's
// start does: a removal noted, then a change noted.
func (b *endpointBed) startedAgain(t *testing.T, e *StudioEndpoint) *Module {
	t.Helper()
	next := b.restarted(e)
	next.RemoveNoted()
	next.FollowAtStart(next.StudioEndpoint)
	if !next.Settled(10 * time.Second) {
		t.Fatal("the start did not settle")
	}
	return next
}

// holdsMoved: piko's entry lab is moved, with its key, and the receipt
// has it as the Studio's with nothing left to do.
func (b *endpointBed) holdsMoved(t *testing.T, next *Module) {
	t.Helper()
	got, ok := b.list(t)["lab"]
	if !ok || got["url"] != moved.URL {
		t.Fatalf("piko's list after the start: %v (%s)", b.list(t), next.FollowError())
	}
	if tok := b.heldToken(t, "lab"); tok != moved.Token {
		t.Errorf("piko's entry holds %q, want %q", tok, moved.Token)
	}
	h := next.readHanded()["lab"]
	if !h.Studio || h.URL != moved.URL || h.Remaking || h.Pid != 0 || h.Pending || h.Remove {
		t.Errorf("the receipt's row after the start: %+v", h)
	}
	if next.Handed() != "lab" {
		t.Errorf("the Studio does not take lab for its entry: %q", next.Handed())
	}
	n := b.ranCount()
	again := b.startedAgain(t, &moved)
	if ran := b.ranSince(n); len(ran) != 0 {
		t.Errorf("the start after it ran %q", ran)
	}
	_ = again
}

// An address change is piko's remove, then its add. A Studio stopped at any
// point of it has piko's entry made at the new address at its next start,
// with the key, where piko keeps it in a file and in the Keychain.
func TestAnAddressChangeAStopCameDuringIsFinishedAtTheStart(t *testing.T) {
	skipWindows(t)
	for _, way := range []string{"file", "keychain"} {
		for _, point := range []string{"remake", "removed", "added"} {
			t.Run(way+"/"+point, func(t *testing.T) {
				b := changedAndStopped(t, way, point, nil)
				h := b.m.readHanded()["lab"]
				if !h.Remaking || !h.Pending {
					t.Errorf("stopped at %s, the receipt does not say the entry is being made again: %+v", point, h)
				}
				_, inList := b.list(t)["lab"]
				if inList != (point != "removed") {
					t.Errorf("stopped at %s, piko's list is %v", point, b.list(t))
				}
				next := b.startedAgain(t, &moved)
				b.holdsMoved(t, next)
			})
		}
	}
}

// A start that cannot read the endpoint, or has no key where piko's entry
// had one (a key not kept on disk), leaves piko as it is and the row for a
// later start.
func TestARemakeTheStartCannotFinishIsLeftForLater(t *testing.T) {
	skipWindows(t)
	b := changedAndStopped(t, "file", "removed", nil)
	unkept := moved
	unkept.Token = ""
	for _, e := range []*StudioEndpoint{nil, &unkept} {
		n := b.ranCount()
		next := b.startedAgain(t, e)
		if ran := b.ranSince(n); len(ran) != 0 {
			t.Errorf("a start that cannot give the key ran %q", ran)
		}
		if _, ok := b.list(t)["lab"]; ok {
			t.Errorf("piko's entry is back with no key: %v", b.list(t))
		}
		if h := next.readHanded()["lab"]; !h.Remaking {
			t.Errorf("the row went with nothing made: %+v", h)
		}
	}
	b.holdsMoved(t, b.startedAgain(t, &moved))
}

// An entry the person took out of piko's list in a terminal is not the
// Studio's to make again: not at a start, with a change noted, and not by
// a change of the endpoint.
func TestAnEntryRemovedInATerminalStaysGone(t *testing.T) {
	skipWindows(t)
	b := newEndpointBed(t, "")
	keyWay(b, "file")
	if _, err := b.m.Hand(context.Background(), lab, ""); err != nil {
		t.Fatal(err)
	}
	if err := b.m.inference(context.Background(), "", "remove", "lab"); err != nil {
		t.Fatal(err)
	}
	b.m.notePending()
	n := b.ranCount()
	b.startedAgain(t, &moved)
	b.m.StudioEndpoint = func() *StudioEndpoint { c := moved; return &c }
	b.m.FollowLater(b.m.StudioEndpoint)
	b.m.Settled(10 * time.Second)
	if ran := b.ranSince(n); len(ran) != 0 {
		t.Errorf("piko commands ran for an entry removed in a terminal: %q", ran)
	}
	if _, ok := b.list(t)["lab"]; ok {
		t.Errorf("the entry came back: %v", b.list(t))
	}
}

// A removal noted while the entry is made again (Remove, pressed then), and
// a stop before either is done: the removal wins, nothing is made again,
// and the receipt's row goes.
func TestARemovalNotedDuringARemakeWins(t *testing.T) {
	skipWindows(t)
	for _, point := range []string{"remake", "removed", "added"} {
		t.Run(point, func(t *testing.T) {
			b := changedAndStopped(t, "file", point, func(b *endpointBed) { b.m.noteRemove(true) })
			next := b.startedAgain(t, &moved)
			if _, ok := b.list(t)["lab"]; ok {
				t.Errorf("piko still has the endpoint removed: %v (%s)", b.list(t), next.FollowError())
			}
			if h, ok := next.readHanded()["lab"]; ok {
				t.Errorf("the row stays: %+v", h)
			}
			n := b.ranCount()
			b.startedAgain(t, &moved)
			if ran := b.ranSince(n); len(ran) != 0 {
				t.Errorf("the start after it ran %q", ran)
			}
		})
	}
}

// frozenPW is a pw whose `piko inference-servers remove` waits for the
// file release before it does what standPW does.
func frozenPW(t *testing.T, release string) string {
	t.Helper()
	dir := t.TempDir()
	stand := filepath.Join(dir, "stand")
	if err := os.WriteFile(stand, []byte(standPW), 0o755); err != nil {
		t.Fatal(err)
	}
	pw := filepath.Join(dir, "pw")
	script := "#!/bin/sh\nif [ \"$3\" = remove ]; then while [ ! -f " + release + " ]; do sleep 0.05; done; fi\nexec " + stand + " \"$@\"\n"
	if err := os.WriteFile(pw, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return pw
}

// While piko's remove runs, the receipt keeps its process, and the add
// writes the row again without it.
func TestARemakeKeepsThePikoCommandRunning(t *testing.T) {
	skipWindows(t)
	release := filepath.Join(t.TempDir(), "go")
	b := newEndpointBed(t, frozenPW(t, release))
	b.ran = filepath.Join(filepath.Dir(b.m.FindPW()), "ran")
	keyWay(b, "file")
	if _, err := b.m.Hand(context.Background(), lab, ""); err != nil {
		t.Fatal(err)
	}
	b.m.StudioEndpoint = func() *StudioEndpoint { c := moved; return &c }
	b.m.FollowLater(b.m.StudioEndpoint)
	var h handed
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if h = b.m.readHanded()["lab"]; h.Pid != 0 {
			break
		}
	}
	if !h.Remaking || h.Pid == 0 || !stillRunning(h.Pid) {
		t.Fatalf("while piko's remove runs, the row is %+v (running %v)", h, stillRunning(h.Pid))
	}
	os.WriteFile(release, nil, 0o600)
	if !b.m.Settled(10 * time.Second) {
		t.Fatal("the change did not end")
	}
	b.holdsMoved(t, b.m)
}

// leftover is a piko remove of lab that a stop came during and that runs
// on, in a session of its own as the Studio starts it, until release.
func leftover(t *testing.T, b *endpointBed, release string) int {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", "while [ ! -f \"$1\" ]; do sleep 0.05; done; exec \"$2\" piko inference-servers remove lab </dev/null", "_", release, b.m.FindPW())
	cmd.Env = []string{"HOME=" + b.home, "PATH=/usr/bin:/bin"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waited := make(chan struct{})
	go func() { cmd.Wait(); close(waited) }()
	t.Cleanup(func() {
		cmd.Process.Kill()
		<-waited
	})
	return cmd.Process.Pid
}

// The Studio stopped while piko's remove ran, and the remove ends after the
// stop: the start finds the entry still there, then gone. It waits for
// that command, then makes the entry at the new address; it does nothing
// while the command runs, and one still running past LeftoverWait leaves
// piko as it is and the row for a later start.
func TestARemoveThatEndsAfterTheStopIsWaitedFor(t *testing.T) {
	skipWindows(t)
	was := leftoverPoll
	leftoverPoll = 20 * time.Millisecond
	t.Cleanup(func() { leftoverPoll = was })

	b := changedAndStopped(t, "file", "remake", nil)
	release := filepath.Join(t.TempDir(), "go")
	pid := leftover(t, b, release)
	if err := b.m.editRow("lab", func(h *handed) { h.Pid = pid }); err != nil {
		t.Fatal(err)
	}

	// Still running past the wait: left as it is.
	wait := LeftoverWait
	LeftoverWait = 300 * time.Millisecond
	n := b.ranCount()
	next := b.startedAgain(t, &moved)
	LeftoverWait = wait
	if ran := b.ranSince(n); len(ran) != 0 {
		t.Errorf("piko commands ran while the leftover one ran: %q", ran)
	}
	if h := next.readHanded()["lab"]; !h.Remaking || h.Pid != pid {
		t.Errorf("the row after a start that gave up waiting: %+v", h)
	}
	if !strings.Contains(next.FollowError(), "still running") {
		t.Errorf("FollowError %q", next.FollowError())
	}

	// It ends while the next start waits.
	next = b.restarted(&moved)
	next.RemoveNoted()
	next.FollowAtStart(next.StudioEndpoint)
	time.Sleep(300 * time.Millisecond)
	if ran := b.ranSince(n); len(ran) != 0 {
		t.Errorf("piko commands ran while the leftover one ran: %q", ran)
	}
	if _, ok := b.list(t)["lab"]; !ok {
		t.Fatalf("the entry went before the leftover remove ended: %v", b.list(t))
	}
	os.WriteFile(release, nil, 0o600)
	if !next.Settled(10 * time.Second) {
		t.Fatal("the start did not settle")
	}
	b.holdsMoved(t, next)
}

// failingPW is a pw whose `piko inference-servers remove` fails, leaving
// piko's list as it is, while the file fail is there.
func failingPW(t *testing.T, fail string) string {
	t.Helper()
	dir := t.TempDir()
	stand := filepath.Join(dir, "stand")
	if err := os.WriteFile(stand, []byte(standPW), 0o755); err != nil {
		t.Fatal(err)
	}
	pw := filepath.Join(dir, "pw")
	script := "#!/bin/sh\nif [ \"$3\" = remove ] && [ -f " + fail + " ]; then echo 'piko is not answering' >&2; exit 1; fi\nexec " + stand + " \"$@\"\n"
	if err := os.WriteFile(pw, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return pw
}

// A remove of piko's that fails leaves the entry in piko's list, and the
// receipt does not say the Studio is making it again: an entry the person
// then takes out in a terminal stays out at the next start. The change is
// still noted, so with the entry left as it was, the start makes it.
func TestARemoveThatFailsLeavesNoMark(t *testing.T) {
	skipWindows(t)
	for _, then := range []string{"taken out in a terminal", "left"} {
		t.Run(then, func(t *testing.T) {
			fail := filepath.Join(t.TempDir(), "fail")
			if err := os.WriteFile(fail, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			b := newEndpointBed(t, failingPW(t, fail))
			keyWay(b, "file")
			if _, err := b.m.Hand(context.Background(), lab, ""); err != nil {
				t.Fatal(err)
			}
			b.m.StudioEndpoint = func() *StudioEndpoint { c := moved; return &c }
			b.m.FollowLater(b.m.StudioEndpoint)
			if !b.m.Settled(10 * time.Second) {
				t.Fatal("the change did not end")
			}
			if b.m.FollowError() == "" {
				t.Fatal("piko's remove failed and nothing said so")
			}
			if got, ok := b.list(t)["lab"]; !ok || got["url"] != lab.URL {
				t.Fatalf("piko's list after the failed remove: %v", b.list(t))
			}
			h := b.m.readHanded()["lab"]
			if h.Remaking || h.Pid != 0 || !h.Pending {
				t.Errorf("the receipt's row after the failed remove: %+v", h)
			}
			os.Remove(fail)
			if then == "left" {
				b.holdsMoved(t, b.startedAgain(t, &moved))
				return
			}
			if err := b.m.inference(context.Background(), "", "remove", "lab"); err != nil {
				t.Fatal(err)
			}
			n := b.ranCount()
			b.startedAgain(t, &moved)
			if ran := b.ranSince(n); len(ran) != 0 {
				t.Errorf("piko commands ran for an entry removed in a terminal: %q", ran)
			}
			if _, ok := b.list(t)["lab"]; ok {
				t.Errorf("the entry came back: %v", b.list(t))
			}
		})
	}
}
