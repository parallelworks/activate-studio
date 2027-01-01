//go:build !windows

package transfers

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func quickLeft(t *testing.T) {
	was := [...]time.Duration{leftWait, leftContactRest}
	leftWait, leftContactRest = 3*time.Second, 0
	t.Cleanup(func() { leftWait, leftContactRest = was[0], was[1] })
}

// waitFor waits up to d for ok.
func waitFor(d time.Duration, ok func() bool) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return true
		}
	}
	return ok()
}

// An upload to Lab disk whose connection is killed in the middle, while
// the computer takes no new one, leaves its staging folder: the
// transfer's page names it. The timer signs in nowhere for it, with no
// connection open; the next listing, which signs in, goes through, and the
// folder goes over that connection, with no sign-in of its own.
func TestALeftFolderOnAComputerGoesOverTheNextConnection(t *testing.T) {
	quickLeft(t)
	dir := t.TempDir()
	r := newSSHDRig(t, slowDisk(t, dir))
	if _, err := r.s.Browse(press(), single, "saved:disk", nil); err != nil {
		t.Fatal(err)
	}
	r.bigFile(t, "big", 16)
	os.WriteFile(filepath.Join(dir, "throttle"), nil, 0o644)
	id := r.copyToDisk(t, "big")
	stage := filepath.Join(r.data, "in", stagingPrefix+id)
	if _, err := os.Stat(stage); err != nil {
		t.Fatal(err)
	}
	// The daemon takes no new connection, and the one open is killed.
	r.disk.d.Process.Signal(syscall.SIGSTOP)
	for _, p := range treeOf(r.disk.d.Process.Pid)[1:] {
		syscall.Kill(p, syscall.SIGKILL)
	}
	var end Transfer
	if !waitFor(60*time.Second, func() bool { end, _ = r.s.Get(single, id); return finished(end.State) }) {
		t.Fatal("the upload did not end")
	}
	if end.State == StateSucceeded || end.Left == nil || end.Left.Path != stage || end.Left.Location != "Lab disk" {
		t.Fatalf("%s %s, left %+v", end.State, end.Error, end.Left)
	}
	if _, err := os.Stat(stage); err != nil {
		t.Fatal("the folder is not there to be left")
	}
	r.disk.d.Process.Signal(syscall.SIGCONT)
	before := r.disk.signIns()
	r.s.sweepLeft(context.Background(), "", false)
	time.Sleep(500 * time.Millisecond)
	if _, err := os.Stat(stage); err != nil || r.disk.signIns() != before || !r.s.left.any("") {
		t.Fatalf("the timer, with nothing open: %v, %d sign-ins (was %d)", err, r.disk.signIns(), before)
	}
	if _, err := r.s.Browse(press(), single, "saved:disk", nil); err != nil {
		t.Fatal(err)
	}
	if !waitFor(20*time.Second, func() bool { return !r.s.left.any("") }) {
		t.Fatal("the record stayed after the listing went through")
	}
	gone(t, stage)
	if got, _ := r.s.Get(single, id); got.Left != nil {
		t.Fatalf("the page still says %+v", got.Left)
	}
	if n := r.disk.signIns(); n != before+1 {
		t.Fatalf("sign-ins: %d, want the listing's one (%d)", n, before+1)
	}
}

// Two Studios write to one folder on Lab disk: Studio A, removing the
// staging folder it left there, does not touch Studio B's, whose upload
// goes on to its end.
func TestTwoStudiosOnOneComputerRemoveOnlyTheirOwn(t *testing.T) {
	quickLeft(t)
	dir := t.TempDir()
	r := newSSHDRig(t, slowDisk(t, dir))
	if _, err := r.s.Browse(press(), single, "saved:disk", nil); err != nil {
		t.Fatal(err)
	}
	// Studio A left one there earlier.
	a := r.s
	mine := "studio-a-left"
	os.MkdirAll(filepath.Join(r.data, "in", stagingPrefix+mine, "half"), 0o755)
	a.recordStage(&rec{Transfer: Transfer{ID: mine}, Stage: "in/" + stagingPrefix + mine}, a.findLoc(context.Background(), single, "saved:disk"))
	// Studio B, with its own list, uploads to the same folder.
	d := a.d
	d.IndexBase = filepath.Join(t.TempDir(), "b")
	r.s = New(d)
	r.bigFile(t, "big", 8)
	os.WriteFile(filepath.Join(dir, "throttle"), nil, 0o644)
	theirs := r.copyToDisk(t, "big")
	theirStage := filepath.Join(r.data, "in", stagingPrefix+theirs)
	a.sweepLeft(context.Background(), "saved:disk", true)
	gone(t, filepath.Join(r.data, "in", stagingPrefix+mine))
	if _, err := os.Stat(theirStage); err != nil {
		t.Fatal("Studio A removed Studio B's staging folder")
	}
	os.Remove(filepath.Join(dir, "throttle"))
	var end Transfer
	if !waitFor(60*time.Second, func() bool { end, _ = r.s.Get(single, theirs); return finished(end.State) }) {
		t.Fatal("Studio B's upload did not end")
	}
	if end.State != StateSucceeded {
		t.Fatalf("Studio B's upload: %s %s", end.State, end.Error)
	}
}
