//go:build !windows

package transfers

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

// dropOld stops every process under the sshd but the sshd itself, by
// their numbers: the connections open now say nothing more, as after a
// laptop slept and woke, and a new one is taken at once.
func (s *anSSHD) dropOld() (thaw func()) {
	s.t.Helper()
	pids := treeOf(s.d.Process.Pid)[1:]
	if len(pids) == 0 {
		s.t.Fatal("no live connection under the sshd")
	}
	for _, p := range pids {
		syscall.Kill(p, syscall.SIGSTOP)
	}
	done := false
	thaw = func() {
		if !done {
			done = true
			for _, p := range pids {
				syscall.Kill(p, syscall.SIGCONT)
			}
		}
	}
	s.t.Cleanup(thaw)
	return thaw
}

var acceptedRe = regexp.MustCompile(`(?m)Accepted publickey for `)

// signIns is how many sign-ins the sshd has let through.
func (s *anSSHD) signIns() int {
	b, _ := os.ReadFile(s.log)
	return len(acceptedRe.FindAll(b, -1))
}

// slowDisk is Lab disk's sshd running each command through a script:
// while the file slow-next is in dir, the next command waits 12 s first
// (a listing on a busy file system), and while throttle is, a command's
// input is read at about 640 KB a second (a slow link).
func slowDisk(t *testing.T, dir string) string {
	w := filepath.Join(dir, "wrap.sh")
	script := `#!/bin/sh
d=` + dir + `
if [ -e "$d/slow-next" ]; then rm -f "$d/slow-next"; sleep 12; fi
if [ -e "$d/throttle" ]; then
  t=$(mktemp)
  { while dd bs=65536 count=1 iflag=fullblock status=none of="$t" 2>/dev/null && [ -s "$t" ]; do cat "$t"; sleep 0.1; done; rm -f "$t"; } | "${SHELL:-/bin/sh}" -c "$SSH_ORIGINAL_COMMAND"
  exit $?
fi
exec "${SHELL:-/bin/sh}" -c "$SSH_ORIGINAL_COMMAND"
`
	if err := os.WriteFile(w, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return "ForceCommand " + w
}

// bigFile writes n MB of random data in a folder of Downloads.
func (r *sshdRig) bigFile(t *testing.T, folder string, n int) {
	big := filepath.Join(r.s.d.Home, "Downloads", folder)
	os.MkdirAll(big, 0o755)
	f, _ := os.Create(filepath.Join(big, "data.bin"))
	buf := make([]byte, 1<<20)
	for i := 0; i < n; i++ {
		rand.Read(buf)
		f.Write(buf)
	}
	f.Close()
}

// copyToDisk starts a studio-copy of a folder of Downloads to Lab disk,
// and waits for its first bytes.
func (r *sshdRig) copyToDisk(t *testing.T, folder string) string {
	t.Helper()
	q := req(ActionCopy, "computer:Downloads", []string{folder}, "saved:disk", "in")
	q.Options.Mover = MoverCopy
	p, err := r.s.Plan(press(), single, q)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	tr, err := r.s.Start(press(), single, p.ID, ByUser, "")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1000; i++ {
		if got, _ := r.s.Get(single, tr.ID); got.Bytes.Done > 0 || finished(got.State) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got, _ := r.s.Get(single, tr.ID); finished(got.State) {
		t.Fatalf("the copy ended at once: %s %s", got.State, got.Error)
	}
	return tr.ID
}

// The shared connection to Lab disk dies under its live master, as a
// laptop that slept and woke, with a copy to it under way. Choosing Lab
// disk says it did not answer in 10 seconds, as before; the first Try
// again after that lists within a few seconds, with one sign-in for the
// proof and one for the new connection. The copy on the dead connection
// fails then, and says so.
func TestTryAgainAfterADeadConnectionOverRealSSHD(t *testing.T) {
	dir := t.TempDir()
	r := newSSHDRig(t, slowDisk(t, dir))
	if _, err := r.s.Browse(press(), single, "saved:disk", nil); err != nil {
		t.Fatal(err)
	}
	r.bigFile(t, "big", 16)
	os.WriteFile(filepath.Join(dir, "throttle"), nil, 0o644)
	id := r.copyToDisk(t, "big")
	os.Remove(filepath.Join(dir, "throttle"))
	before := r.disk.signIns()
	r.disk.dropOld()

	var err error
	took := timed(t, 20*time.Second, "Lab disk chosen after the connection died", func() {
		_, err = r.s.Browse(press(), single, "saved:disk", nil)
	})
	if !strings.Contains(messageOf(err), "did not answer in 10 seconds") {
		t.Fatalf("Lab disk chosen: %v", err)
	}
	t.Logf("Lab disk chosen: %v after %v", messageOf(err), took.Round(100*time.Millisecond))
	took = timed(t, 20*time.Second, "Try again", func() {
		_, err = r.s.Browse(press(), single, "saved:disk", nil)
	})
	if err != nil {
		t.Fatalf("Try again: %v after %v", err, took)
	}
	if took > 6*time.Second {
		t.Errorf("Try again took %v", took)
	}
	if n := r.disk.signIns(); n != before+2 {
		t.Errorf("sign-ins: %d, want %d", n, before+2)
	}
	t.Logf("Try again listed in %v, %d sign-ins", took.Round(100*time.Millisecond), r.disk.signIns()-before)
	var end Transfer
	timed(t, 30*time.Second, "the copy on the dead connection, to its end", func() {
		for {
			if end, _ = r.s.Get(single, id); finished(end.State) {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	})
	if end.State != StateFailed {
		t.Errorf("the copy: %s %s", end.State, end.Error)
	}
	t.Logf("the copy: %s: %s", end.State, end.Error)
}

// A listing of Lab disk slower than its 10 seconds while a copy to it
// runs well on the same connection: the Try again after it goes over that
// connection at once, nothing signs in, and the copy ends as it should.
func TestASlowListingBesideACopyOverRealSSHD(t *testing.T) {
	dir := t.TempDir()
	r := newSSHDRig(t, slowDisk(t, dir))
	if _, err := r.s.Browse(press(), single, "saved:disk", nil); err != nil {
		t.Fatal(err)
	}
	r.bigFile(t, "big", 16)
	os.WriteFile(filepath.Join(dir, "throttle"), nil, 0o644)
	id := r.copyToDisk(t, "big")
	os.Remove(filepath.Join(dir, "throttle"))
	before := r.disk.signIns()

	os.WriteFile(filepath.Join(dir, "slow-next"), nil, 0o644)
	var err error
	timed(t, 20*time.Second, "a slow listing", func() {
		_, err = r.s.Browse(press(), single, "saved:disk", nil)
	})
	if !strings.Contains(messageOf(err), "did not answer in 10 seconds") {
		t.Fatalf("the slow listing: %v", err)
	}
	took := timed(t, 20*time.Second, "Try again", func() {
		_, err = r.s.Browse(press(), single, "saved:disk", nil)
	})
	if err != nil || took > 2*time.Second {
		t.Fatalf("Try again: %v after %v", err, took)
	}
	if got, _ := r.s.Get(single, id); finished(got.State) {
		t.Fatalf("the copy ended before the Try again: %s %s", got.State, got.Error)
	}
	var end Transfer
	timed(t, 60*time.Second, "the copy, to its end", func() {
		for {
			if end, _ = r.s.Get(single, id); finished(end.State) {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	})
	if end.State != StateSucceeded {
		t.Errorf("the copy: %s %s", end.State, end.Error)
	}
	if n := r.disk.signIns(); n != before {
		t.Errorf("sign-ins: %d, want %d", n, before)
	}
}
