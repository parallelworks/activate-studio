//go:build windows

package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestMissingDLLs(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "studio-test-beside.dll"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	got := missingDLLs([]string{"kernel32.dll", "studio-test-beside.dll", "studio-test-absent.dll"}, bin)
	if !slices.Equal(got, []string{"studio-test-absent.dll"}) {
		t.Fatalf("missing %v, want only studio-test-absent.dll: kernel32.dll is in System32 and the other is beside the server", got)
	}
	if got := missingDLLs(nil, bin); got == nil || len(got) != 0 {
		t.Fatalf("nothing to look for: %#v, want an empty list, which the self test's notes show as []", got)
	}
}
