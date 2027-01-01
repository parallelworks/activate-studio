//go:build linux

package main

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/state"
)

// TestHelperFirstStartServer is the server the first-start test runs as a
// process, as the Linux app's window starts it.
func TestHelperFirstStartServer(t *testing.T) {
	if os.Getenv("STUDIO_TEST_FIRST_START") != "1" {
		t.Skip("run by TestAPreviewAppsFirstStartIsOnPreview")
	}
	os.Exit(run())
}

// The Linux app's server, from a Preview build, started on a data folder:
// the first start on a fresh folder saves the Preview channel; a folder
// with the state marker or settings.json is left as it is. The folder is
// looked at before the start writes its marker.
func TestAPreviewAppsFirstStartIsOnPreview(t *testing.T) {
	for _, f := range []string{"/.dockerenv", "/run/.containerenv", "/.singularity.d"} {
		if _, err := os.Stat(f); err == nil {
			t.Skip("in a container, where a Studio starts on Stable")
		}
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		prep func(t *testing.T, ix string)
		want map[string]any
	}{
		{"a fresh folder", func(*testing.T, string) {}, map[string]any{"channel": "prerelease"}},
		{"a folder with the marker", func(t *testing.T, ix string) {
			if err := (state.Dir{Base: ix}).WriteMarker(state.Format, "v2.4"); err != nil {
				t.Fatal(err)
			}
		}, nil},
		{"a folder with settings.json", func(t *testing.T, ix string) {
			if err := os.WriteFile(filepath.Join(ix, "settings.json"), []byte(`{"appName": "Mine"}`), 0o644); err != nil {
				t.Fatal(err)
			}
		}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			payload := filepath.Join(dir, "lib", "activate-studio")
			ix := filepath.Join(dir, "data", "index")
			files := map[string]string{
				filepath.Join(payload, "studio-run.sh"):          "#!/bin/bash\n",
				filepath.Join(payload, "install-kind"):           "user\n",
				filepath.Join(payload, "app", "build-info.json"): `{"version": "v2.5.1"}`,
				filepath.Join(dir, "web", "index.html"):          "<html></html>",
				filepath.Join(dir, "kb", ".keep"):                "",
				filepath.Join(dir, "home", ".keep"):              "",
				filepath.Join(ix, ".keep"):                       "",
			}
			for f, body := range files {
				if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(f, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			os.Remove(filepath.Join(ix, ".keep"))
			c.prep(t, ix)
			port := freePort(t)
			cmd := exec.Command(self, "-test.run=^TestHelperFirstStartServer$")
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + filepath.Join(dir, "home"), "STUDIO_TEST_FIRST_START=1",
				"STUDIO_PROJECT_ROOT=" + filepath.Join(payload, "app"), "KB_ROOT=" + filepath.Join(dir, "kb"), "INDEX_BASE=" + ix,
				"STUDIO_DATA_DIR=" + filepath.Join(dir, "data"), "GUFI_BIN=" + filepath.Join(dir, "no-gufi"), "STUDIO_NODE=off",
				"HOST=127.0.0.1", "PORT=" + strconv.Itoa(port), "STUDIO_WEB_DIST=" + filepath.Join(dir, "web"),
				"STUDIO_UPDATE_URL=http://127.0.0.1:1", "STUDIO_RUN_LOOP=" + strconv.Itoa(os.Getpid()) + " window"}
			cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			ended := make(chan error, 1)
			go func() { ended <- cmd.Wait() }()
			defer func() {
				_ = cmd.Process.Signal(syscall.SIGTERM)
				select {
				case <-ended:
				case <-time.After(30 * time.Second):
					_ = cmd.Process.Kill()
					<-ended
				}
			}()
			up := false
			for end := time.Now().Add(60 * time.Second); time.Now().Before(end) && !up; time.Sleep(100 * time.Millisecond) {
				select {
				case err := <-ended:
					ended <- err
					t.Fatalf("the server ended before it answered: %v", err)
				default:
				}
				if r, err := http.Get("http://127.0.0.1:" + strconv.Itoa(port) + "/api/version"); err == nil {
					r.Body.Close()
					up = true
				}
			}
			if !up {
				t.Fatal("the server did not answer in 60 s")
			}
			if _, err := os.Stat(filepath.Join(ix, state.MarkerName)); err != nil {
				t.Fatalf("the start wrote no marker: %v", err)
			}
			var saved struct {
				Updates map[string]any `json:"updates"`
			}
			if b, err := os.ReadFile(filepath.Join(ix, "settings.json")); err == nil {
				if err := json.Unmarshal(b, &saved); err != nil {
					t.Fatal(err)
				}
			}
			if len(saved.Updates) != len(c.want) || (c.want != nil && saved.Updates["channel"] != c.want["channel"]) {
				t.Fatalf("settings.json updates = %v, want %v", saved.Updates, c.want)
			}
		})
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}
