//go:build linux

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The real server: its start removes a stage an earlier server left, a
// program it starts does not have STUDIO_STOP_STAGE, and a TERM leaves a
// stage naming this server (its pid, and its id with its start time) with
// nothing left to wait for once it has ended.
func TestTheRealServerSaysItsStopAndClearsAnOldOne(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, d := range []string{"kb", "web", "home", "data/index", "data/run", "bin"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(dir, "web", "index.html"), []byte("<html></html>"), 0o644)
	// A pw CLI that keeps the environment each run of it was given.
	envs := filepath.Join(dir, "pw-envs")
	os.WriteFile(filepath.Join(dir, "bin", "pw"), []byte("#!/bin/sh\nenv >>"+envs+"\necho ---- >>"+envs+"\nexit 1\n"), 0o755)
	stage := filepath.Join(dir, "data", "run", "server-stopping.json")
	os.WriteFile(stage, []byte(`{"pid":1,"began":"2026-01-01T00:00:00Z","left":["index jobs"]}`), 0o644)
	port := freeTCPPort(t)
	cmd := exec.Command(self, "-test.run=^TestHelperStopReplyServer$")
	cmd.Env = []string{"PATH=" + filepath.Join(dir, "bin") + ":" + os.Getenv("PATH"), "HOME=" + filepath.Join(dir, "home"), "STUDIO_TEST_STOP_REPLY=1",
		"KB_ROOT=" + filepath.Join(dir, "kb"), "INDEX_BASE=" + filepath.Join(dir, "data", "index"), "GUFI_BIN=" + filepath.Join(dir, "no-gufi"),
		"STUDIO_NODE=off", "HOST=127.0.0.1", "PORT=" + strconv.Itoa(port), "STUDIO_WEB_DIST=" + filepath.Join(dir, "web"),
		"STUDIO_UPDATE_URL=http://127.0.0.1:1", "STUDIO_STOP_STAGE=" + stage, "AI_ENABLED=1",
		// Not a pipe here, so not read; taken out of the environment all the same.
		"STUDIO_STOP_ON_STDIN=1"}
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { cmd.Wait(); close(ended) }()
	defer func() {
		select {
		case <-ended:
		default:
			cmd.Process.Kill()
			<-ended
		}
	}()
	for end := time.Now().Add(60 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		if r, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/version", port)); err == nil {
			r.Body.Close()
			break
		}
		if time.Now().After(end) {
			t.Fatal("the server did not answer in 60 s")
		}
	}
	if _, err := os.Stat(stage); err == nil {
		t.Fatal("the start left the earlier server's stage")
	}
	// A program the server starts (here the pw CLI, asked its version)
	// does not have the variable: a Studio server it started would
	// otherwise clear this one's stage and write its own there.
	if r, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/piko/offer", port)); err == nil {
		r.Body.Close()
	}
	var ran []byte
	for end := time.Now().Add(20 * time.Second); len(ran) == 0 && time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		ran, _ = os.ReadFile(envs)
	}
	if !strings.Contains(string(ran), "HOME="+filepath.Join(dir, "home")) {
		t.Fatalf("the server ran no pw CLI with its environment: %q", ran)
	}
	if strings.Contains(string(ran), "STUDIO_STOP_STAGE=") {
		t.Error("a program the server started has STUDIO_STOP_STAGE")
	}
	if strings.Contains(string(ran), "STUDIO_STOP_ON_STDIN=") {
		t.Error("a program the server started has STUDIO_STOP_ON_STDIN")
	}
	term := time.Now()
	cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-ended:
	case <-time.After(40 * time.Second):
		t.Fatal("the server did not end 40 s after a TERM")
	}
	b, err := os.ReadFile(stage)
	if err != nil {
		t.Fatalf("no stage after the stop: %v", err)
	}
	var s struct {
		PID    int       `json:"pid"`
		Server string    `json:"server"`
		Began  time.Time `json:"began"`
		Left   []string  `json:"left"`
	}
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatalf("the stage: %q", b)
	}
	if s.PID != cmd.Process.Pid || !strings.HasPrefix(s.Server, strconv.Itoa(s.PID)+".") || s.Server == strconv.Itoa(s.PID)+".0" {
		t.Errorf("the stage does not name the server (pid %d): %s", cmd.Process.Pid, b)
	}
	if s.Began.Before(term.Add(-time.Second)) || s.Began.After(time.Now()) || s.Left == nil || len(s.Left) != 0 {
		t.Errorf("the stage after the stop: %s", b)
	}
}
