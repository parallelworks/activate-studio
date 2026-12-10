package updates

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The payload's run loop (deploy/linux/studio-run.sh) tells the server it
// starts that the server's own parent restarts it, whatever the environment
// the loop was started in or studio.env says.
func TestTheRunLoopSaysItIsThere(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the Linux payload's")
	}
	script, err := os.ReadFile("../../../deploy/linux/studio-run.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"the loop", nil, "loop"},
		{"the desktop window", []string{"--once"}, "window"},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			res, data, said := filepath.Join(root, "activate-studio"), filepath.Join(root, "data"), filepath.Join(root, "said")
			write(t, filepath.Join(res, "studio-run.sh"), string(script), 0o755)
			write(t, filepath.Join(res, "manifest.json"), `{"server": "go"}`, 0o644)
			write(t, filepath.Join(data, "studio.env"), "STUDIO_RUN_LOOP='1'\n", 0o600)
			write(t, filepath.Join(res, "app", "bin", "studio-server"),
				"#!/bin/bash\nprintf '%s\\n%s\\n' \"$STUDIO_RUN_LOOP\" \"$PPID\" >"+said+".part\nmv "+said+".part "+said+"\nexec sleep 30\n", 0o755)
			cmd := exec.Command("/bin/bash", append(append([]string{filepath.Join(res, "studio-run.sh")}, c.args...), data)...)
			cmd.Env = []string{"HOME=" + root, "PATH=/usr/bin:/bin", "SHELL=/bin/sh", "STUDIO_RUN_LOOP=999999"}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			go func() { cmd.Wait(); close(done) }()
			t.Cleanup(func() {
				cmd.Process.Signal(os.Interrupt)
				select {
				case <-done:
				case <-time.After(10 * time.Second):
					cmd.Process.Kill()
				}
			})
			var lines []string
			for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
				if b, err := os.ReadFile(said); err == nil {
					lines = strings.Split(strings.TrimSpace(string(b)), "\n")
					break
				}
			}
			if len(lines) != 2 {
				t.Fatalf("the server did not start: %q", lines)
			}
			ppid, _ := strconv.Atoi(lines[1])
			u := New(Options{Getenv: func(k string) string {
				return map[string]string{"STUDIO_RUN_LOOP": lines[0]}[k]
			}, Getppid: func() int { return ppid }})
			if got := u.runLoop(); got != c.want {
				t.Fatalf("STUDIO_RUN_LOOP %q from parent %d: %q, want %q", lines[0], ppid, got, c.want)
			}
		})
	}
}
