package main

// The server's environment on Windows: Windows' own keys match whatever
// their case, and the inherited PATH is usually spelled Path. A lookup for
// PATH in a case-sensitive map misses it, and the child loses the inherited
// PATH (C:\Windows among it). Run on any system: the Windows rules are
// asked for by name.

import (
	"os"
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
	for _, d := range []string{"gufi/bin", "ocr/bin", "ocr/share/tessdata"} {
		if err := os.MkdirAll(filepath.Join(tree, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	inherited := `C:\Windows;C:\Windows\System32`
	s := &Supervisor{Tree: tree, DataDir: data, KBRoot: filepath.Join(data, "kb")}
	list := s.serverEnvFor("windows", []string{"Path=" + inherited, "TEMP=C:\\Temp"}, 4181, nil)
	paths := pathEntries(t, list)
	if len(paths) != 1 {
		t.Fatalf("%d PATH entries in %q; want one", len(paths), list)
	}
	front := filepath.Join(tree, "ocr", "bin") + string(os.PathListSeparator) +
		filepath.Join(tree, "gufi", "bin")
	if want := front + string(os.PathListSeparator) + inherited; paths[0] != want {
		t.Errorf("PATH %q, want %q", paths[0], want)
	}
}

func TestServerEnvKeepsPathExactElsewhere(t *testing.T) {
	tree, data := t.TempDir(), t.TempDir()
	s := &Supervisor{Tree: tree, DataDir: data, KBRoot: filepath.Join(data, "kb")}
	list := s.serverEnvFor("linux", []string{"Path=/a", "PATH=/b"}, 4181, nil)
	got := map[string]string{}
	for _, kv := range list {
		if k, v, ok := strings.Cut(kv, "="); ok && (k == "Path" || k == "PATH") {
			got[k] = v
		}
	}
	if len(got) != 2 {
		t.Fatalf("%d PATH entries in %q; want two (Path and PATH are different keys)", len(got), list)
	}
	front := filepath.Join(tree, "ocr", "bin") + string(os.PathListSeparator) +
		filepath.Join(tree, "gufi", "bin")
	if want := front + string(os.PathListSeparator) + "/b"; got["PATH"] != want {
		t.Errorf("PATH %q, want %q", got["PATH"], want)
	}
	if got["Path"] != "/a" {
		t.Errorf("Path %q, want /a", got["Path"])
	}
}
