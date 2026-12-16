//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPruneRuntimeFolders(t *testing.T) {
	root := t.TempDir()
	mk := func(name string, marker bool) string {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if marker {
			if err := os.WriteFile(filepath.Join(dir, ".edge-source"), []byte(`C:\Edge\Application\120.0.0.0`), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	keep := mk("121.0.2277.83", true)
	old := mk("120.0.2210.61", true)
	olderPatch := mk("121.0.2277.82", true)
	newer := mk("122.0.1.2", true)
	staging := mk("122.0.1.3.new.4242", true)
	notOurs := mk("notes", false)
	notVersion := mk("edge-copy", true)
	if err := os.WriteFile(filepath.Join(root, "readme.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	pruneRuntimeFolders(root, "121.0.2277.83")

	for _, dir := range []string{keep, newer, staging, notOurs, notVersion, filepath.Join(root, "readme.txt")} {
		if _, err := os.Stat(dir); err != nil {
			t.Errorf("%s was removed, want it kept", filepath.Base(dir))
		}
	}
	for _, dir := range []string{old, olderPatch} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("the older Edge version's folder %s was kept, want it removed (stat: %v)", filepath.Base(dir), err)
		}
	}
}

func TestPruneRuntimeFoldersWithoutRoot(t *testing.T) {
	// The first launch builds the folder; there is nothing to prune yet, and
	// a missing folder is not an error.
	pruneRuntimeFolders(filepath.Join(t.TempDir(), "absent"), "121.0.2277.83")
}

func TestVersionLike(t *testing.T) {
	for _, name := range []string{"121.0.2277.83", "1.0"} {
		if !versionLike(name) {
			t.Errorf("versionLike(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"", "edge", "121.0.new.1", "121.0 copy", ".edge-source", "121.0.1.2.new.4242"} {
		if versionLike(name) {
			t.Errorf("versionLike(%q) = true, want false", name)
		}
	}
}

func TestOlderThan(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"120.0.2210.61", "121.0.2277.83", true},
		{"121.0.2277.82", "121.0.2277.83", true},
		{"121.0.2277.82", "121.0.2277", false},
		{"121.0.2277.83", "121.0.2277.83", false},
		{"122.0.1.2", "121.0.2277.83", false},
		{"121.0.2277", "121.0.2277.83", true},
	}
	for _, c := range cases {
		if got := olderThan(c.a, c.b); got != c.want {
			t.Errorf("olderThan(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}
