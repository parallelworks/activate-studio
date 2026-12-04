//go:build linux

package dataless

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestMarkStandsInForDataless(t *testing.T) {
	dir := t.TempDir()
	on, off := filepath.Join(dir, "cloud.pdf"), filepath.Join(dir, "here.pdf")
	for _, p := range []string{on, off} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := unix.Setxattr(on, "user.studio.test-dataless", []byte("1"), 0); err != nil {
		t.Skipf("no user extended attributes here: %v", err)
	}
	st := func(p string) os.FileInfo { s, _ := os.Stat(p); return s }
	t.Setenv(MarkEnv, "")
	if Possible() || Is(on, st(on)) {
		t.Fatal("without the stand-in nothing is online only on Linux")
	}
	t.Setenv(MarkEnv, "user.studio.test-dataless")
	if !Possible() || !Is(on, st(on)) || Is(off, st(off)) {
		t.Fatal("the marked file is online only, the other is not")
	}
	if Is(dir, st(dir)) {
		t.Fatal("a folder is never online only")
	}
}
