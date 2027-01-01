//go:build linux

package main

import (
	"bufio"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestHelperClosingShell is a shell whose window has closed and whose
// stop does not end: it holds the data folder, answers "closing", says it
// waits for the server's stop, and sleeps.
func TestHelperClosingShell(t *testing.T) {
	data := os.Getenv("STUDIO_TEST_CLOSING_SHELL")
	if data == "" {
		t.Skip("run by TestALaunchEndsAClosingShellThatDoesNotEnd")
	}
	inst, other, err := acquireInstance(data, func() {})
	if err != nil || other || inst == nil {
		os.Exit(3)
	}
	inst.MarkClosing()
	inst.Stage("the server's stop")
	if os.Getenv("STUDIO_TEST_CLOSING_STAGE") == "1" {
		// Its server stopping: the stage names a process that runs.
		b, _ := json.Marshal(serverStage{PID: os.Getpid(), Began: time.Now(), Left: []string{"files being saved"}})
		_ = os.WriteFile(stageFile(data), b, 0o644)
	}
	os.Stdout.WriteString("closing\n")
	time.Sleep(time.Minute)
	os.Exit(4)
}

// A shell whose window has closed and that has not ended within
// closingWait is ended by the launch that waits for it, which then opens
// its own window, and the log says what it waited for. Its window is off
// the screen, so nothing else would show that it hangs.
func TestALaunchEndsAClosingShellThatDoesNotEnd(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	data := t.TempDir()
	if err := os.MkdirAll(filepath.Join(data, "logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	stuck := exec.Command(os.Args[0], "-test.run=^TestHelperClosingShell$")
	stuck.Env = append(os.Environ(), "STUDIO_TEST_CLOSING_SHELL="+data)
	out, err := stuck.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := stuck.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	defer stuck.Process.Kill()
	line, _ := bufio.NewReader(out).ReadString('\n')
	if strings.TrimSpace(line) != "closing" {
		t.Fatalf("the stuck shell said %q", line)
	}
	go func() { ended <- stuck.Wait() }()

	was := closingWait
	closingWait = 500 * time.Millisecond
	defer func() { closingWait = was }()
	inst, other, err := acquireInstance(data, func() {})
	if err != nil || other || inst == nil {
		t.Fatalf("the launch: %v %v %v", inst, other, err)
	}
	defer inst.Release()
	select {
	case err := <-ended:
		if err == nil || !strings.Contains(err.Error(), "killed") {
			t.Errorf("the stuck shell ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the stuck shell still runs")
	}
	b, _ := os.ReadFile(filepath.Join(data, "logs", "studio.log"))
	log := string(b)
	for _, want := range []string{"a launch waits for the last window's shell to end: it waits for the server's stop, closing for",
		"had not ended after ", "s of waiting (it waits for the server's stop", "this launch ended it", "this launch opens the window"} {
		if !strings.Contains(log, want) {
			t.Errorf("the log has no %q:\n%s", want, log)
		}
	}
}

// The launch waits longer for a closing shell whose server says it is
// stopping (its stage), and no longer than before for one whose server
// says nothing: a frozen server is ended by its shell at stopNoStage.
func TestALaunchWaitsOnlyForAStoppingServer(t *testing.T) {
	for _, staged := range []bool{false, true} {
		t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
		data := t.TempDir()
		if err := os.MkdirAll(filepath.Join(data, "logs"), 0o755); err != nil {
			t.Fatal(err)
		}
		stuck := exec.Command(os.Args[0], "-test.run=^TestHelperClosingShell$")
		stuck.Env = append(os.Environ(), "STUDIO_TEST_CLOSING_SHELL="+data)
		if staged {
			stuck.Env = append(stuck.Env, "STUDIO_TEST_CLOSING_STAGE=1")
		}
		out, err := stuck.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := stuck.Start(); err != nil {
			t.Fatal(err)
		}
		line, _ := bufio.NewReader(out).ReadString('\n')
		if strings.TrimSpace(line) != "closing" {
			stuck.Process.Kill()
			t.Fatalf("the stuck shell said %q", line)
		}
		go stuck.Wait()

		wasWait, wasStaged := closingWait, closingStaged
		closingWait, closingStaged = 300*time.Millisecond, 2*time.Second
		t0 := time.Now()
		inst, other, err := acquireInstance(data, func() {})
		took := time.Since(t0)
		closingWait, closingStaged = wasWait, wasStaged
		stuck.Process.Kill()
		if err != nil || other || inst == nil {
			t.Fatalf("staged %v: the launch: %v %v %v", staged, inst, other, err)
		}
		inst.Release()
		switch {
		case staged && took < 1800*time.Millisecond:
			t.Errorf("a launch waited %v for a shell whose server is stopping", took)
		case !staged && took > 1500*time.Millisecond:
			t.Errorf("a launch waited %v for a shell whose server said nothing", took)
		}
		b, _ := os.ReadFile(filepath.Join(data, "logs", "studio.log"))
		if said := strings.Contains(string(b), "its server is stopping, so this launch waits up to 2s: it waits for files being saved"); said != staged {
			t.Errorf("staged %v: the log says the server is stopping: %v\n%s", staged, said, b)
		}
	}
}

// A launch that waits for a closing shell shows the small window after
// noticeAfter, with what the old server's stage says it waits for, and
// takes it away when it opens its own window.
func TestALaunchShowsTheSmallWindow(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	data := t.TempDir()
	if err := os.MkdirAll(filepath.Join(data, "logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	stuck := exec.Command(os.Args[0], "-test.run=^TestHelperClosingShell$")
	stuck.Env = append(os.Environ(), "STUDIO_TEST_CLOSING_SHELL="+data, "STUDIO_TEST_CLOSING_STAGE=1")
	out, err := stuck.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := stuck.Start(); err != nil {
		t.Fatal(err)
	}
	defer stuck.Process.Kill()
	if line, _ := bufio.NewReader(out).ReadString('\n'); strings.TrimSpace(line) != "closing" {
		t.Fatalf("the stuck shell said %q", line)
	}
	go stuck.Wait()

	f := &fakeNotice{}
	wasWin, wasWait, wasStaged, wasAfter := noticeWindowFor, closingWait, closingStaged, noticeAfter
	noticeWindowFor = func() noticeWindow { return f }
	closingWait, closingStaged, noticeAfter = 300*time.Millisecond, 1500*time.Millisecond, 400*time.Millisecond
	defer func() {
		noticeWindowFor, closingWait, closingStaged, noticeAfter = wasWin, wasWait, wasStaged, wasAfter
	}()
	inst, other, err := acquireInstance(data, func() {})
	if err != nil || other || inst == nil {
		t.Fatalf("the launch: %v %v %v", inst, other, err)
	}
	inst.Release()
	did, texts := f.got()
	if len(did) < 3 || did[0] != "open" || did[1] != "show" || did[len(did)-1] != "close" {
		t.Errorf("the small window: %v", did)
	}
	if len(texts) == 0 || texts[0] != "ACTIVATE Studio is still closing its last window.\n\nWaiting for files being saved." {
		t.Errorf("it said %q", texts)
	}
}
