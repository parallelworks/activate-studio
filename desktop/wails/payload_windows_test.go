package main

// The supervisor against a real Windows app folder, when STUDIO_TEST_TREE
// names one (the "ACTIVATE Studio" folder deploy/windows/build_app.sh makes):
// it starts the folder's studio-server.exe as the window does, waits until it
// answers, and stops it with everything it started. For a Windows computer,
// and Wine on a build host: ws.test.exe -test.run TreesServer.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestTheTreesServerStartsAndStops(t *testing.T) {
	tree := os.Getenv("STUDIO_TEST_TREE")
	if tree == "" {
		t.Skip("STUDIO_TEST_TREE names no app folder")
	}
	data, kb := t.TempDir(), filepath.Join(t.TempDir(), "ACTIVATE Studio")
	server, semanticMap := payloadServer(runtime.GOOS, os.Getenv, tree)
	if server == "" {
		t.Fatalf("%s has no app\\bin\\studio-server.exe", tree)
	}
	events := make(chan ServerEvent, 16)
	sup := &Supervisor{Tree: tree, AppDir: filepath.Join(tree, "app"), DataDir: data, KBRoot: kb,
		GoServer: server, SemanticMap: semanticMap, Events: func(e ServerEvent) { events <- e }}
	go sup.Run()
	t.Cleanup(sup.Stop)
	deadline := time.After(120 * time.Second)
	var ready ServerEvent
	for ready.Kind != "ready" {
		select {
		case ready = <-events:
			if ready.Kind == "failed" {
				t.Fatal(ready.Message)
			}
		case <-deadline:
			log, _ := os.ReadFile(filepath.Join(data, "logs", "studio.log"))
			t.Fatalf("the server did not answer in 120 s; its log:\n%s", log)
		}
	}
	res, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/version", ready.Port))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	t.Logf("GET /api/version: %s %s", res.Status, strings.TrimSpace(string(body)))
	// What Settings, Updates is told about this install (docs/WINDOWS-NATIVE.md).
	if res, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/api/updates", ready.Port)); err == nil {
		var s struct {
			Mode    string  `json:"mode"`
			Reason  *string `json:"reason"`
			Command *string `json:"command"`
		}
		_ = json.NewDecoder(res.Body).Decode(&s)
		res.Body.Close()
		t.Logf("GET /api/updates: %s mode %q, reason %v, command %v", res.Status, s.Mode, deref(s.Reason), deref(s.Command))
	}
	if st, err := os.Stat(filepath.Join(tree, "models", "minilm-l6")); err == nil && st.IsDir() &&
		!isFile(filepath.Join(data, "index", "models", "minilm-l6", modelMark)) {
		t.Error("the model was not put in the index folder")
	}
	if st, err := os.Stat(kb); err != nil || !st.IsDir() {
		t.Error("the default documents folder was not made")
	}
	sup.Stop()
	for i := 0; i < 50 && !portFree(ready.Port); i++ {
		time.Sleep(100 * time.Millisecond)
	}
	if !portFree(ready.Port) {
		t.Error("the server still holds its port after Stop")
	}
	log, _ := os.ReadFile(filepath.Join(data, "logs", "studio.log"))
	t.Logf("server log, first lines:\n%s", firstLines(string(log), 12))
}

func firstLines(s string, n int) string {
	lines := strings.SplitN(s, "\n", n+1)
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}

func deref(s *string) string {
	if s == nil {
		return "<none>"
	}
	return *s
}
