//go:build linux

package main

import (
	"bufio"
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
