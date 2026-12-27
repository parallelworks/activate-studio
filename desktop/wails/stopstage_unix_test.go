//go:build !windows

package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// stoppingServer is a stand-in for a server: on TERM it writes the stage
// naming itself, takes 1.5 s over what it was saving, notes that it ended
// by itself and exits. With frozen set it writes nothing and ignores TERM.
func stoppingServer(stage string, frozen bool) *exec.Cmd {
	script := `stage="$1"
on_term() {
  printf '{"pid":%d,"began":"%s","left":["files being saved"]}\n' $$ "$(date -u +%Y-%m-%dT%H:%M:%SZ)" >"$stage.tmp" && mv "$stage.tmp" "$stage"
  sleep 1.5
  echo ended >"$stage.ended"
  exit 0
}
trap on_term TERM
echo up >"$stage.up"
while :; do sleep 0.1; done`
	if frozen {
		script = `stage="$1"; trap '' TERM; echo up >"$stage.up"; while :; do sleep 0.1; done`
	}
	cmd := exec.Command("/bin/sh", "-c", script, "server", stage)
	cmd.Env = append(os.Environ(), stageEnv+"="+stage)
	return cmd
}

// startStandIn starts cmd as the supervisor does and waits until it runs.
func startStandIn(t *testing.T, cmd *exec.Cmd, stage string) *serverProcess {
	t.Helper()
	p, err := startServerProcess(cmd, stage)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.killTree)
	go func() { _ = cmd.Wait(); p.exited() }()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(stage + ".up"); err == nil {
			return p
		}
		if time.Now().After(end) {
			t.Fatal("the stand-in did not start")
		}
	}
}

func shortLimits(t *testing.T, noStage, staged time.Duration) {
	t.Helper()
	a, b := stopNoStage, stopStaged
	stopNoStage, stopStaged = noStage, staged
	t.Cleanup(func() { stopNoStage, stopStaged = a, b })
}

// A server that has begun its stop says so in its stage, and is given the
// longer limit: it ends by itself after what it was saving, past the
// limit for one that says nothing.
func TestAServerThatSaysItIsStoppingIsGivenTheLongerLimit(t *testing.T) {
	shortLimits(t, 300*time.Millisecond, 10*time.Second)
	stage := filepath.Join(t.TempDir(), "server-stopping.json")
	p := startStandIn(t, stoppingServer(stage, false), stage)
	t0 := time.Now()
	p.stop()
	took := time.Since(t0)
	if _, err := os.Stat(stage + ".ended"); err != nil {
		t.Fatalf("the server was ended after %v, before it had stored what it saved", took)
	}
	if took < time.Second || took > 8*time.Second {
		t.Errorf("the stop took %v", took)
	}
}

// One that writes no stage (frozen, stopped, in a deadlock) is ended at the
// shorter limit, as before.
func TestAServerThatDoesNotBeginItsStopIsEndedAtTheShortLimit(t *testing.T) {
	shortLimits(t, 300*time.Millisecond, 10*time.Second)
	stage := filepath.Join(t.TempDir(), "server-stopping.json")
	p := startStandIn(t, stoppingServer(stage, true), stage)
	t0 := time.Now()
	p.stop()
	if took := time.Since(t0); took > 2*time.Second {
		t.Errorf("a server that wrote no stage was given %v", took)
	}
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the server still runs")
	}
}

// A stage left from before, though it names a process that runs, does not
// stand for this stop: begun before this server started, it is not read.
func TestAnEarlierStageDoesNotCountForThisStop(t *testing.T) {
	shortLimits(t, 300*time.Millisecond, 10*time.Second)
	stage := filepath.Join(t.TempDir(), "server-stopping.json")
	writeStage(t, stage, serverStage{PID: os.Getpid(), Began: time.Now().Add(-3 * time.Second), Left: []string{"index jobs"}})
	p := startStandIn(t, stoppingServer(stage, true), stage)
	t0 := time.Now()
	p.stop()
	if took := time.Since(t0); took > 2*time.Second {
		t.Errorf("an earlier stage gave a frozen server %v", took)
	}
}

func writeStage(t *testing.T, path string, s serverStage) {
	t.Helper()
	b, _ := json.Marshal(s)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// What counts as a stage: a server that runs, with the start time it names
// where the system tells it, a stop begun after the server's start and
// within the last minute.
func TestWhatCountsAsAStage(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.json")
	me := os.Getpid()
	gone := exec.Command("/bin/sh", "-c", "exit 0")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	dead := gone.Process.Pid
	now := time.Now()
	own := strconv.Itoa(me) + "."
	if start, ok := procStart(me); ok {
		own += strconv.FormatUint(start, 10)
	} else {
		own += "0"
	}
	cases := []struct {
		what  string
		s     *serverStage
		raw   string
		since time.Time
		want  bool
	}{
		{what: "no file"},
		{what: "not JSON", raw: "{"},
		{what: "a server that runs, begun now", s: &serverStage{PID: me, Server: own, Began: now}, want: true},
		{what: "a server that ended", s: &serverStage{PID: dead, Began: now}},
		{what: "begun over a minute ago", s: &serverStage{PID: me, Began: now.Add(-2 * time.Minute)}},
		{what: "begun before the server started", s: &serverStage{PID: me, Began: now.Add(-5 * time.Second)}, since: now},
		{what: "begun after it started", s: &serverStage{PID: me, Began: now}, since: now.Add(-5 * time.Second), want: true},
		{what: "no pid", s: &serverStage{Began: now}},
	}
	if runtime.GOOS == "linux" {
		cases = append(cases, struct {
			what  string
			s     *serverStage
			raw   string
			since time.Time
			want  bool
		}{what: "its number now another program's", s: &serverStage{PID: me, Server: strconv.Itoa(me) + ".1", Began: now}})
	}
	for _, c := range cases {
		_ = os.Remove(path)
		switch {
		case c.s != nil:
			writeStage(t, path, *c.s)
		case c.raw != "":
			_ = os.WriteFile(path, []byte(c.raw), 0o644)
		}
		if _, got := readStage(path, c.since); got != c.want {
			t.Errorf("%s: counted %v", c.what, got)
		}
	}
}

// A server killed in the middle of its stop leaves its stage behind. The
// next server's close does not wait the longer limit on it: here the next
// server neither removes the file nor writes its own (frozen), as when
// its start had not got that far, and it is ended at the short limit.
func TestAStageLeftByAKilledServerDoesNotMakeTheNextCloseWait(t *testing.T) {
	shortLimits(t, 300*time.Millisecond, 10*time.Second)
	stage := filepath.Join(t.TempDir(), "server-stopping.json")
	first := startStandIn(t, stoppingServer(stage, false), stage)
	_ = syscall.Kill(-first.pgid, syscall.SIGTERM)
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, ok := readStage(stage, first.since); ok {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the first server wrote no stage")
		}
	}
	first.killTree()
	select {
	case <-first.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the first server still runs after the kill")
	}
	if _, err := os.Stat(stage); err != nil {
		t.Fatal("the killed server's stage is gone; the test needs it left")
	}
	os.Remove(stage + ".up")
	next := startStandIn(t, stoppingServer(stage, true), stage)
	t0 := time.Now()
	next.stop()
	if took := time.Since(t0); took > 2*time.Second {
		t.Errorf("the killed server's stage gave the next server %v", took)
	}
}
