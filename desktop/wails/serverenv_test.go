package main

// The server's environment on Windows: Windows' own keys match whatever
// their case, and the inherited PATH is usually spelled Path. A lookup for
// PATH in a case-sensitive map misses it, and the child loses the inherited
// PATH (C:\Windows among it). Run on any system: the Windows rules are
// asked for by name.

import (
	"path/filepath"
	"strings"
	"testing"
)

func pathEntries(t *testing.T, list []string) []string {
	t.Helper()
	var paths []string
	for _, kv := range list {
		if k, v, ok := strings.Cut(kv, "="); ok && strings.EqualFold(k, "PATH") {
			paths = append(paths, v)
		}
	}
	return paths
}

func TestServerEnvKeepsTheInheritedPathOnWindows(t *testing.T) {
	tree, data := t.TempDir(), t.TempDir()
	inherited := `C:\Windows;C:\Windows\System32`
	list := payloadEnv("windows", []string{"Path=" + inherited, "TEMP=C:\\Temp"}, payloadStart{Tree: tree, DataDir: data, KBRoot: filepath.Join(data, "kb"), Port: 4181}).list()
	paths := pathEntries(t, list)
	if len(paths) != 1 {
		t.Fatalf("%d PATH entries in %q; want one", len(paths), list)
	}
	front := filepath.Join(tree, "ocr", "bin")
	if want := front + string(filepath.ListSeparator) + inherited; paths[0] != want {
		t.Errorf("PATH %q, want %q", paths[0], want)
	}
}

func TestServerEnvKeepsPathExactElsewhere(t *testing.T) {
	tree, data := t.TempDir(), t.TempDir()
	list := payloadEnv("linux", []string{"Path=/a", "PATH=/b"}, payloadStart{Tree: tree, DataDir: data, KBRoot: filepath.Join(data, "kb"), Port: 4181}).list()
	got := map[string]string{}
	for _, kv := range list {
		if k, v, ok := strings.Cut(kv, "="); ok && (k == "Path" || k == "PATH") {
			got[k] = v
		}
	}
	if len(got) != 2 {
		t.Fatalf("%d PATH entries in %q; want two (Path and PATH are different keys)", len(got), list)
	}
	front := filepath.Join(tree, "ocr", "bin")
	if want := front + string(filepath.ListSeparator) + "/b"; got["PATH"] != want {
		t.Errorf("PATH %q, want %q", got["PATH"], want)
	}
	if got["Path"] != "/a" {
		t.Errorf("Path %q, want /a", got["Path"])
	}
}
