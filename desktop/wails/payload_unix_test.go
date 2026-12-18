//go:build !windows

package main

// The supervisor running a tree that has no run script, the way it runs the
// Windows tree: it starts app/bin/studio-server itself, with the environment
// studio-run.sh would give it and the model in the index folder, and starts
// it again after 75. The stand-in server is this test binary (TestMain in
// supervisor_test.go), behind a script that records what it was given.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSupervisorRunsATreeWithoutARunScript(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tree, data, kb := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "ACTIVATE Studio")
	put(t, filepath.Join(tree, "app", "bin", "studio-server"), fmt.Sprintf(`#!/bin/bash
env | grep -E '^(PORT|HOST|KB_ROOT|INDEX_BASE|STUDIO_NODE|NODE_ENV|STUDIO_PROJECT_ROOT|STUDIO_SEMANTIC_MAP_BIN|STUDIO_GUFI_PREFIX|TESSDATA_PREFIX)=' | sort >"$STUDIO_DATA_DIR/started"
echo "PWD=$(pwd -P)" >>"$STUDIO_DATA_DIR/started"
exec env STUDIO_FAKE_SERVER=1 STUDIO_RUN_PORT="$PORT" %q
`, exe))
	put(t, filepath.Join(tree, "app", "bin", "semantic-map"), "")
	put(t, filepath.Join(tree, "models", "minilm-l6", "model.onnx"), "model")
	put(t, filepath.Join(tree, "manifest.json"), `{"server": "go"}`)
	// An oversized log from an earlier start.
	put(t, filepath.Join(data, "logs", "studio.log"), strings.Repeat("x", 11<<20))

	events := make(chan ServerEvent, 16)
	sup := &Supervisor{Tree: tree, AppDir: filepath.Join(tree, "app"), DataDir: data, KBRoot: kb, Events: func(e ServerEvent) { events <- e }}
	go sup.Run()
	t.Cleanup(sup.Stop)
	wait := func(want string) ServerEvent {
		t.Helper()
		deadline := time.After(20 * time.Second)
		for {
			select {
			case e := <-events:
				if e.Kind == "failed" {
					t.Fatal(e.Message)
				}
				if e.Kind == want {
					return e
				}
			case <-deadline:
				t.Fatalf("no %s event", want)
			}
		}
	}
	first := wait("ready")
	realData, err := filepath.EvalSymlinks(data)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(data, "started"))
	got := string(b)
	for _, want := range []string{
		fmt.Sprintf("PORT=%d\n", first.Port), "HOST=127.0.0.1\n", "KB_ROOT=" + kb + "\n",
		"INDEX_BASE=" + filepath.Join(data, "index") + "\n",
		"STUDIO_PROJECT_ROOT=" + filepath.Join(tree, "app") + "\n",
		"STUDIO_SEMANTIC_MAP_BIN=" + filepath.Join(tree, "app", "bin", "semantic-map") + "\n",
		"STUDIO_GUFI_PREFIX=" + filepath.Join(tree, "gufi") + "\n",
		"TESSDATA_PREFIX=" + filepath.Join(tree, "ocr", "share", "tessdata") + "\n",
		"PWD=" + realData + "\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the server was started with\n%s\nwant %q", got, want)
		}
	}
	for _, unwanted := range []string{"STUDIO_NODE", "NODE_ENV"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("the server was started with\n%s\nwith %q", got, unwanted)
		}
	}
	if !isFile(filepath.Join(data, "index", "models", "minilm-l6", "model.onnx")) {
		t.Error("the model is not in the index folder")
	}
	if st, err := os.Stat(kb); err != nil || !st.IsDir() {
		t.Error("the default documents folder was not made")
	}
	if st, err := os.Stat(filepath.Join(data, "logs", "studio.log.1")); err != nil || st.Size() != 11<<20 {
		t.Error("the oversized log was not kept as studio.log.1")
	}
	// A setting changed: it starts again.
	if err := os.WriteFile(filepath.Join(data, "trigger"), []byte("75"), 0o644); err != nil {
		t.Fatal(err)
	}
	if e := wait("ready"); e.Reason != "exit-75" {
		t.Errorf("after 75: %+v", e)
	}
}
