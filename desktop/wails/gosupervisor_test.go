//go:build !windows

package main

// Which server the shell starts: a checkout's studio-server directly, and in
// a payload tree the tree's own studio-run.sh, which starts the tree's
// studio-server.

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func touch(t *testing.T, file string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("#!/bin/sh\n"), mode); err != nil {
		t.Fatal(err)
	}
}

func TestCheckoutServer(t *testing.T) {
	checkout := t.TempDir()
	bin := filepath.Join(checkout, "server-go", "bin")
	touch(t, filepath.Join(bin, "studio-server"), 0o755)
	env := func(kv map[string]string) func(string) string { return func(k string) string { return kv[k] } }

	// Without a built semantic-map: the server's default map.
	if s, m := checkoutServer("linux", env(nil), checkout); s != filepath.Join(bin, "studio-server") || m != "" {
		t.Errorf("checkout: %q %q", s, m)
	}
	touch(t, filepath.Join(bin, "semantic-map"), 0o755)
	if s, m := checkoutServer("linux", env(nil), checkout); s != filepath.Join(bin, "studio-server") || m != filepath.Join(bin, "semantic-map") {
		t.Errorf("checkout with the map: %q %q", s, m)
	}
	if s, m := checkoutServer("linux", env(nil), t.TempDir()); s != "" || m != "" {
		t.Errorf("not built: %q %q", s, m)
	}
	other := filepath.Join(t.TempDir(), "my-server")
	touch(t, other, 0o755)
	if s, _ := checkoutServer("linux", env(map[string]string{"STUDIO_GO_SERVER_BIN": other}), t.TempDir()); s != other {
		t.Errorf("STUDIO_GO_SERVER_BIN: %q", s)
	}
}

func TestCommand(t *testing.T) {
	t.Setenv("STUDIO_GO_SERVER_BIN", "/inherited/studio-server")
	data, kb := t.TempDir(), t.TempDir()
	run := &Supervisor{RunScript: "/tree/studio-run.sh", DataDir: data, KBRoot: kb}
	env := run.command(4999, nil).Env
	if slices.ContainsFunc(env, func(kv string) bool { return strings.HasPrefix(kv, "STUDIO_GO_SERVER_BIN=") }) {
		t.Error("an inherited STUDIO_GO_SERVER_BIN reached the tree's run script")
	}
	for _, want := range []string{"STUDIO_RUN_PORT=4999", "STUDIO_DEFAULT_KB=" + kb} {
		if !slices.Contains(env, want) {
			t.Errorf("run script env lacks %s", want)
		}
	}

	direct := &Supervisor{Server: "/app/server-go/bin/studio-server", SemanticMap: "/app/server-go/bin/semantic-map", AppDir: "/app", DataDir: data, KBRoot: kb}
	cmd := direct.command(4999, nil)
	if cmd.Path != "/app/server-go/bin/studio-server" || cmd.Dir != "/app" {
		t.Errorf("started %s in %s, want studio-server in /app", cmd.Path, cmd.Dir)
	}
	for _, want := range []string{"STUDIO_PROJECT_ROOT=/app", "STUDIO_SEMANTIC_MAP_BIN=/app/server-go/bin/semantic-map", "PORT=4999", "HOST=127.0.0.1",
		"KB_ROOT=" + kb, "INDEX_BASE=" + filepath.Join(data, "index"), "STUDIO_RESTARTABLE=1"} {
		if !slices.Contains(cmd.Env, want) {
			t.Errorf("studio-server env lacks %s", want)
		}
	}
}

// The payload's studio-run.sh, with a stand-in studio-server that records
// its environment and then serves as the stand-in server does. node/bin/node
// is the stand-in older updaters check for, and must not run.
func TestRunScriptStartsTheGoServer(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "deploy", "linux", "studio-run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tree, data := t.TempDir(), t.TempDir()
	// studio-run.sh names its own folder as pwd -P does; on macOS the
	// temporary folder is under /var, a link to /private/var.
	if r, err := filepath.EvalSymlinks(tree); err == nil {
		tree = r
	}
	write := func(f, body string) {
		touch(t, filepath.Join(tree, f), 0o755)
		if err := os.WriteFile(filepath.Join(tree, f), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("studio-run.sh", string(src))
	write("manifest.json", `{"version": "v1.200", "server": "go"}`)
	write("node/PLACEHOLDER", "")
	write("node/bin/node", "#!/bin/sh\necho node >\"$STUDIO_DATA_DIR/started\"\nexit 1\n")
	write("app/server/dist/main.js", "")
	write("app/bin/studio-server", fmt.Sprintf("#!/bin/bash\n{ echo studio-server; env | grep -E '^(STUDIO_NODE|NODE_ENV|STUDIO_PROJECT_ROOT|STUDIO_SEMANTIC_MAP_BIN|PORT=|HOST=)' | sort; echo \"PATH=$PATH\"; } >\"$STUDIO_DATA_DIR/started\"\nexec env STUDIO_FAKE_SERVER=1 %q\n", exe))
	write("app/bin/semantic-map", "")

	t.Setenv("SHELL", "/bin/false") // no login shell to wait on
	events := make(chan ServerEvent, 16)
	sup := &Supervisor{RunScript: filepath.Join(tree, "studio-run.sh"), DataDir: data, KBRoot: t.TempDir(),
		Events: func(e ServerEvent) { events <- e }}
	go sup.Run()
	t.Cleanup(sup.Stop)
	deadline := time.After(20 * time.Second)
	for ready := false; !ready; {
		select {
		case e := <-events:
			ready = e.Kind == "ready"
			if e.Kind == "failed" {
				t.Fatal(e.Message)
			}
		case <-deadline:
			t.Fatal("the server did not start")
		}
	}
	b, _ := os.ReadFile(filepath.Join(data, "started"))
	got := string(b)
	for _, want := range []string{"studio-server\n", "STUDIO_PROJECT_ROOT=" + filepath.Join(tree, "app") + "\n",
		"STUDIO_SEMANTIC_MAP_BIN=" + filepath.Join(tree, "app", "bin", "semantic-map") + "\n", "HOST=127.0.0.1\n", fmt.Sprintf("PORT=%d\n", sup.Port())} {
		if !strings.Contains(got, want) {
			t.Errorf("studio-run.sh started:\n%s\nwant %q", got, want)
		}
	}
	for _, unwanted := range []string{"STUDIO_NODE", "NODE_ENV", filepath.Join(tree, "node", "bin")} {
		if strings.Contains(got, unwanted) {
			t.Errorf("studio-run.sh started:\n%s\nwith %q", got, unwanted)
		}
	}
}
