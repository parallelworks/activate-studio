//go:build !windows

package transfers

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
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

// acceptRe is the line sshd writes once for each connection it takes.
var acceptRe = regexp.MustCompile(`(?m)Connection from 127\.0\.0\.1 port \d+ on `)

// conns is how many connections the sshd has taken, once the count stands
// still: each a sign-in tried, refused or not.
func (s *anSSHD) conns() int {
	count := func() int {
		b, _ := os.ReadFile(s.log)
		return len(acceptRe.FindAll(b, -1))
	}
	n := count()
	for i := 0; i < 20; i++ {
		time.Sleep(50 * time.Millisecond)
		if m := count(); m != n {
			n, i = m, 0
		}
	}
	return n
}

// breakAtStage is Lab disk's sshd running each command through a script
// that, while the file break is in dir, takes the helper's making of a
// staging folder as the moment the connection is lost: it does what break
// says first (refuse the key, or stop the sshd so it takes no new
// connection), then ends its own connection, and the folder is not made;
// or (deny) makes the folder it goes in read only and lets the helper
// answer.
func breakAtStage(t *testing.T, dir string) string {
	w := filepath.Join(dir, "break.sh")
	script := `#!/bin/bash
d=` + dir + `
c=$SSH_ORIGINAL_COMMAND
if [ -e "$d/break" ]; then
  read -r how what < "$d/break"
  dec=$(printf '%s' "$c" | tr ' ' '\n' | grep -E '^[A-Za-z0-9+/=]{8,}$' | tr -d '\n' | base64 -d 2>/dev/null | tr -d '\0')
  # Only a transfer's own (its id is hex), not the plan's write probe.
  if printf '%s\n%s\n' "$c" "$dec" | grep -qE 'STUDIO-[0-9a-f]+ mkdir [^ ]+ [^ ]*\.studio-transfer-[0-9a-f]+( |$)'; then
    rm -f "$d/break"
    case "$how" in
      refuse) chmod 000 "$what" ;;
      stop) kill -STOP "$what" ;;
      # The folder it goes in may not be written now: the helper runs,
      # and answers so itself.
      deny) chmod 555 "$what"; exec "${SHELL:-/bin/sh}" -c "$c" ;;
    esac
    kill -9 $PPID
    exit 255
  fi
fi
exec "${SHELL:-/bin/sh}" -c "$c"
`
	if err := os.WriteFile(w, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return "ForceCommand " + w
}

// A staging folder on a computer whose connection was lost as it was
// being made, the computer then refusing a sign-in or taking no
// connection, takes no new connection: the removal goes only over what is
// open, and nothing is. The page says the folder may be there, by its
// exact path; the next listing that goes through lets the record go, as
// it finds no folder, with no sign-in of its own.
func TestAFolderNotMadeTakesNoNewConnection(t *testing.T) {
	quickLeft(t)
	for _, quiet := range []bool{false, true} {
		name := "refused"
		if quiet {
			name = "not answered"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			r := newSSHDRig(t, breakAtStage(t, dir))
			q := req(ActionCopy, "computer:Downloads", []string{"f"}, "saved:disk", "in")
			q.Options.Mover = MoverCopy
			os.MkdirAll(filepath.Join(r.s.d.Home, "Downloads", "f"), 0o755)
			os.WriteFile(filepath.Join(r.s.d.Home, "Downloads", "f", "a.txt"), []byte("a"), 0o644)
			p, err := r.s.Plan(press(), single, q)
			if err != nil {
				t.Fatalf("plan: %v", err)
			}
			// The connection is lost as the folder is being made; the
			// computer refuses the next sign-in, or takes no connection.
			how := "refuse " + r.disk.keys
			if quiet {
				how = "stop " + strconv.Itoa(r.disk.d.Process.Pid)
			}
			os.WriteFile(filepath.Join(dir, "break"), []byte(how+"\n"), 0o644)
			before := r.disk.conns()
			tr, err := r.s.Start(press(), single, p.ID, ByUser, "")
			if err != nil {
				t.Fatal(err)
			}
			var end Transfer
			if !waitFor(90*time.Second, func() bool { end, _ = r.s.Get(single, tr.ID); return finished(end.State) }) {
				t.Fatal("the transfer did not end")
			}
			if quiet {
				r.disk.d.Process.Signal(syscall.SIGCONT)
			}
			after := r.disk.conns()
			t.Logf("%s: %s; %d new connections after the one lost", end.State, end.Error, after-before)
			if end.State != StateFailed || !strings.Contains(end.Error, "could not be made") {
				t.Fatalf("%s %s", end.State, end.Error)
			}
			if after-before != 0 {
				t.Fatalf("%d new connections for a folder not made, want none", after-before)
			}
			stage := filepath.Join(r.data, "in", stagingPrefix+tr.ID)
			if end.Left == nil || !end.Left.Maybe || end.Left.Path != stage {
				t.Fatalf("the page says %+v", end.Left)
			}
			r.disk.allow()
			signed := r.disk.signIns()
			if _, err := r.s.Browse(press(), single, "saved:disk", nil); err != nil {
				t.Fatal(err)
			}
			if !waitFor(20*time.Second, func() bool { return !r.s.left.any("") }) {
				t.Fatal("the record stayed after the listing went through")
			}
			if n := r.disk.signIns(); n != signed+1 {
				t.Fatalf("sign-ins: %d, want the listing's one (%d)", n, signed+1)
			}
		})
	}
}

// Where making the staging folder signed in by itself, as no connection
// was open, and was refused or not answered, that is the one connection
// taken: what follows a folder not made goes only over what is open, and
// the record stays, marked as maybe there.
func TestAFolderNotMadeBySignInTakesNoOther(t *testing.T) {
	quickLeft(t)
	for _, quiet := range []bool{false, true} {
		name := "refused"
		if quiet {
			name = "not answered"
		}
		t.Run(name, func(t *testing.T) {
			r := newSSHDRig(t)
			if quiet {
				r.disk.d.Process.Signal(syscall.SIGSTOP)
				defer r.disk.d.Process.Signal(syscall.SIGCONT)
			} else {
				r.disk.refuse()
			}
			l := r.s.findLoc(context.Background(), single, "saved:disk")
			x := &rec{Transfer: Transfer{ID: "0a1b2c3d"}, Stage: "in/" + stagingPrefix + "0a1b2c3d"}
			if err := r.s.recordStage(x, l); err != nil {
				t.Fatal(err)
			}
			before := r.disk.conns()
			c, cancel := context.WithTimeout(press(), 30*time.Second)
			err := l.fs.Mkdir(c, x.Stage)
			cancel()
			if err == nil {
				t.Fatal("the folder was made")
			}
			r.s.notMade(press(), x, l, err)
			if quiet {
				r.disk.d.Process.Signal(syscall.SIGCONT)
			}
			n := r.disk.conns() - before
			t.Logf("making it: %v; %d connections in all", err, n)
			if n != 1 {
				t.Fatalf("%d connections, want the making's own", n)
			}
			if got, ok := r.s.left.get(x.ID); !ok || !got.Maybe {
				t.Fatalf("the record: %+v %v", got, ok)
			}
		})
	}
}

// On a computer whose logins share nothing, a staging folder the helper
// answered it could not make (the folder it goes in may not be written)
// made nothing: no record, nothing on the page, and no removal tried.
func TestAFolderTheHelperWouldNotMakeLeavesNoRecord(t *testing.T) {
	quickLeft(t)
	rigExtraEnv = map[string]string{"STUDIO_SSH_SHARE": "0"}
	t.Cleanup(func() { rigExtraEnv = nil })
	dir := t.TempDir()
	r := newSSHDRig(t, breakAtStage(t, dir))
	t.Cleanup(func() { os.Chmod(filepath.Join(r.data, "in"), 0o755) })
	q := req(ActionCopy, "computer:Downloads", []string{"f"}, "saved:disk", "in")
	q.Options.Mover = MoverCopy
	os.MkdirAll(filepath.Join(r.s.d.Home, "Downloads", "f"), 0o755)
	os.WriteFile(filepath.Join(r.s.d.Home, "Downloads", "f", "a.txt"), []byte("a"), 0o644)
	p, err := r.s.Plan(press(), single, q)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	os.WriteFile(filepath.Join(dir, "break"), []byte("deny "+filepath.Join(r.data, "in")+"\n"), 0o644)
	tr, err := r.s.Start(press(), single, p.ID, ByUser, "")
	if err != nil {
		t.Fatal(err)
	}
	var end Transfer
	if !waitFor(60*time.Second, func() bool { end, _ = r.s.Get(single, tr.ID); return finished(end.State) }) {
		t.Fatal("the transfer did not end")
	}
	t.Logf("%s: %s", end.State, end.Error)
	if end.State != StateFailed || !strings.Contains(end.Error, "could not be made") {
		t.Fatalf("%s %s", end.State, end.Error)
	}
	if end.Left != nil || r.s.left.any("") {
		t.Fatalf("an answer that it made nothing left %+v", end.Left)
	}
}
