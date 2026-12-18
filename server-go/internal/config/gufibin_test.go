package config

import (
	"os"
	"path/filepath"
	"testing"
)

// GUFI_BIN wins whether or not it exists; then the copy bundled with the
// app, passed over when it has no gufi_query; then an install near the app.
func TestFindGufiBinOrder(t *testing.T) {
	dir := t.TempDir()
	install := func(prefix string) string {
		bin := filepath.Join(dir, prefix, "bin")
		os.MkdirAll(bin, 0o755)
		os.WriteFile(filepath.Join(bin, "gufi_query"), []byte("#!/bin/sh\n"), 0o755)
		return filepath.Join(dir, prefix)
	}
	bundled := install("bundled")
	project := filepath.Join(dir, "app")
	os.MkdirAll(project, 0o755)
	nearby := install(filepath.Join("app", "gufi-install"))
	hollow := filepath.Join(dir, "hollow")
	os.MkdirAll(filepath.Join(hollow, "bin"), 0o755)
	env := func(kv ...string) Getenv {
		m := map[string]string{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return func(k string) string { return m[k] }
	}
	for _, c := range []struct {
		name string
		env  Getenv
		want string
	}{
		{"GUFI_BIN, though it does not exist", env("GUFI_BIN", "/nowhere/bin", "STUDIO_GUFI_PREFIX", bundled), "/nowhere/bin"},
		{"the bundled copy", env("STUDIO_GUFI_PREFIX", bundled), filepath.Join(bundled, "bin")},
		{"a bundled prefix without gufi_query", env("STUDIO_GUFI_PREFIX", hollow), filepath.Join(nearby, "bin")},
		{"an install near the app", env(), filepath.Join(nearby, "bin")},
	} {
		if got := findGufiBin(c.env, project); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}
