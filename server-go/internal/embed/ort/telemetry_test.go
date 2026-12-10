package ort

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The variable is set when the program starts, before any library loads,
// and reaches the programs it starts (the Python embedder among them).
func TestTelemetryIsOffBeforeTheLibraryLoads(t *testing.T) {
	if got := os.Getenv(TelemetryEnv); got != "1" {
		t.Fatalf("%s=%q at start, want 1", TelemetryEnv, got)
	}
	out, err := exec.Command("env").Output()
	if err != nil {
		t.Skipf("env: %v", err)
	}
	if !strings.Contains("\n"+string(out), "\n"+TelemetryEnv+"=1\n") {
		t.Fatalf("a child's environment lacks %s=1", TelemetryEnv)
	}
}
