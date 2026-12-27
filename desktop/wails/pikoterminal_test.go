package main

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/desktop/wails/pikoterm"
)

// A key in studio.env reaches the server the window starts, and not the
// terminal Open in a terminal opens: that gets the environment the window
// started with, which studio.env never enters.
func TestAKeyInStudioEnvIsNotInTheTerminalsEnvironment(t *testing.T) {
	data := t.TempDir()
	if err := os.WriteFile(filepath.Join(data, "studio.env"), []byte("MADE_UP_KEY='sk-made-up-123'\nNODE_ENV=production\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	window := []string{"HOME=/home/me", "PATH=/usr/bin:/bin", "STUDIO_LAUNCHER=/home/me/.local/bin/activate-studio",
		"STUDIO_DATA_DIR=" + data, "STUDIO_LAUNCHER_ADDED=STUDIO_LAUNCHER STUDIO_DATA_DIR"}
	started := slices.Clone(window)
	server := payloadEnv(runtime.GOOS, window, payloadStart{Tree: t.TempDir(), DataDir: data, KBRoot: t.TempDir(), Port: 4180,
		Settings: readSettings(filepath.Join(data, "studio.env"))}).list()
	if !slices.ContainsFunc(server, func(kv string) bool { return strings.HasPrefix(kv, "MADE_UP_KEY=") }) {
		t.Fatalf("the server lacks studio.env's key: %q", server)
	}
	if !slices.Equal(window, started) {
		t.Fatalf("the server's start changed the window's environment: %q", window)
	}
	for _, kv := range pikoterm.Env(window) {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "MADE_UP_KEY", "NODE_ENV", "INDEX_BASE", "PORT", "HOST", "KB_ROOT", "STUDIO_CONFIG_FILE", "STUDIO_LAUNCHER", "STUDIO_DATA_DIR":
			t.Errorf("the terminal's environment has %s", kv)
		}
	}
}
