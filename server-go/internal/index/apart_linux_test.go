package index

import (
	"bytes"
	"context"
	"flag"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// apartTests spend most of their time waiting on the clock (a sync sees
// changes to the second) and on the Studio's own steps, so they run side
// by side, each in a process of its own: Register sets hooks for the whole
// process (kb.LabelWithheld, mainlib.Record), and two fixtures in one
// process would answer through each other's. A test with many cases is
// given as several runs, each of some of its cases.
var apartTests = []struct{ name, cases string }{
	{"TestAPassAndASwapDoNotOverlap", ""},
	{"TestTurningItOnOrOffStoppedAtEachStep", ""},
	{"TestEachPairOfSwitches", "^from_off,_(on|off|folder_changed|folder_back|killed_turning_on),"},
	{"TestEachPairOfSwitches", "^from_off,_(killed_turning_off|choice_damaged|choice_lost|sync_state_damaged|place_opened),"},
	{"TestEachPairOfSwitches", "^from_on,_(on|off|folder_changed|folder_back|killed_turning_on),"},
	{"TestEachPairOfSwitches", "^from_on,_(killed_turning_off|choice_damaged|choice_lost|sync_state_damaged|place_opened),"},
	{"TestASyncStateNotOfItsTree", ""},
	{"TestSyncsKeepItOn", ""},
	{"TestARebuildOpensOnlyWhenInUse", ""},
	{"TestARebuildIsMovedTheMomentItEnds", ""},
	{"TestAWeekOfOrdinaryEvents", ""},
	{"TestOrdinaryEventsKeepItOn", ""},
}

// apartEnv names, in a process TestApart starts, the one test it runs.
const apartEnv = "INDEX_TEST_APART"

// apart is the first line of each of apartTests. In a run of the whole
// package the test runs in TestApart's process for it, not here; asked for
// by name (-run), it runs here as any other test.
func apart(t *testing.T) {
	t.Helper()
	if os.Getenv(apartEnv) == "" && flag.Lookup("test.run").Value.String() == "" {
		t.Skip("runs in a process of its own: TestApart")
	}
}

// TestApart runs each of apartTests in a process of its own, all at once,
// with this binary (so built with -race where the package is) and its own
// records folder. -count is passed on by TestApart itself running that
// many times; -short is passed on. A child is ended when the test is
// stopped or its time runs out (it is given less time than this process
// has, so it ends first and says where it was), and with this process.
// A child that fails, or that ran no test, fails with its whole output.
func TestApart(t *testing.T) {
	if os.Getenv(apartEnv) != "" {
		t.Skip("a process TestApart started")
	}
	for _, x := range apartTests {
		name, run := x.name, "^"+x.name+"$"
		if x.cases != "" {
			run += "/" + x.cases
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// The kernel ends the child with the thread that started it
			// (Pdeathsig), so this one is kept until the child has ended.
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			args := []string{"-test.run=" + run, "-test.v", "-test.count=1"}
			if testing.Short() {
				args = append(args, "-test.short")
			}
			ctx := t.Context()
			if d, ok := t.Deadline(); ok {
				left := time.Until(d)
				args = append(args, "-test.timeout="+(left*9/10).Round(time.Second).String())
				var cancel context.CancelFunc
				ctx, cancel = context.WithDeadline(ctx, d.Add(-left/20))
				defer cancel()
			}
			cmd := exec.CommandContext(ctx, os.Args[0], args...)
			// Its own process group, ended whole; and ended with this process.
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
			cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
			cmd.WaitDelay = 10 * time.Second
			for _, kv := range os.Environ() {
				// The records folder is the process's own (TestMain).
				if !strings.HasPrefix(kv, "INDEX_TEST_CONFIG=") {
					cmd.Env = append(cmd.Env, kv)
				}
			}
			cmd.Env = append(cmd.Env, apartEnv+"="+name)
			out, err := cmd.CombinedOutput()
			passed := bytes.Contains(out, []byte("--- PASS: "+name+" "))
			if x.cases != "" {
				// The test passes with no case run: some must have.
				passed = passed && bytes.Contains(out, []byte("--- PASS: "+name+"/"))
			}
			switch {
			case err == nil && passed:
			case err == nil && bytes.Contains(out, []byte("--- SKIP: "+name+" ")):
				t.Skipf("%s", out)
			case err == nil:
				t.Fatalf("ran no test: %s\n%s", run, out)
			default:
				t.Fatalf("%v\n%s", err, out)
			}
		})
	}
}
