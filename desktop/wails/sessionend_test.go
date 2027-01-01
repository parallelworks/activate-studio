package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// writeOwnStage writes a stage for this process with left, as a stopping
// server does.
func writeOwnStage(t *testing.T, path string, left ...string) {
	t.Helper()
	pid := os.Getpid()
	b, _ := json.Marshal(serverStage{PID: pid, Server: strconv.Itoa(pid) + ".0", Began: time.Now(), Left: left})
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// What Windows shows beside the app while a sign-out waits for it: what the
// server's stop waits for, and first that the editor holds text not saved.
func TestWhatASignOutSaysWhileItWaits(t *testing.T) {
	dir := t.TempDir()
	stage := filepath.Join(dir, "run", "server-stopping.json")
	if got := sessionReason(false, stage); got != "Stopping the server." {
		t.Errorf("no stage: %q", got)
	}
	if got := sessionReason(true, stage); got != "Text in the file editor is not saved. Stopping the server." {
		t.Errorf("unsaved, no stage: %q", got)
	}
	writeOwnStage(t, stage, "answers being saved", "uploads to end")
	if got := sessionReason(false, stage); got != "Waiting for answers being saved, uploads to end." {
		t.Errorf("stage: %q", got)
	}
	if got := sessionReason(true, stage); got != "Text in the file editor is not saved. Waiting for answers being saved, uploads to end." {
		t.Errorf("unsaved, stage: %q", got)
	}
	writeOwnStage(t, stage)
	if got := sessionReason(false, stage); got != "Stopping the server." {
		t.Errorf("nothing left: %q", got)
	}
}

// The page tells the window when the editor holds text not saved.
func TestThePageSaysItHoldsUnsavedText(t *testing.T) {
	a := &App{}
	b := &Bridge{app: a}
	if ok, err := b.Unsaved(true); !ok || err != nil || !a.unsaved.Load() {
		t.Fatalf("held: %v %v %v", ok, err, a.unsaved.Load())
	}
	b.Unsaved(false)
	if a.unsaved.Load() {
		t.Fatal("still held")
	}
}
