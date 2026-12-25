//go:build !windows

package pikoinstall

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Without a stand-in, the Studio's endpoint goes by RemoveHanded: the entry
// and its key; where that fails, the note's place is the key's file.
func TestRemoveForgetsTheHandedEndpointByRemoveHanded(t *testing.T) {
	b := newEndpointBed(t, "")
	b.m.Getenv = withEnv(b.m.Getenv, "STUDIO_PIKO_TOKEN", "file")
	ctx := context.Background()
	if _, err := b.m.Hand(ctx, lab, ""); err != nil {
		t.Fatal(err)
	}
	if b.m.handedName() != "lab" {
		t.Fatalf("handed: %q", b.m.handedName())
	}
	if left, err := b.m.forgetHanded(ctx); err != nil || left != "" {
		t.Fatalf("forget: %q %v", left, err)
	}
	if l := b.list(t); len(l) != 0 || b.m.Handed() != "" {
		t.Fatalf("still listed: %v", l)
	}

	b = newEndpointBed(t, "")
	b.m.Getenv = withEnv(b.m.Getenv, "STUDIO_PIKO_TOKEN", "file")
	if _, err := b.m.Hand(ctx, lab, ""); err != nil {
		t.Fatal(err)
	}
	file := b.m.readHanded()["lab"].File
	// piko's list says no to the removal.
	broken := filepath.Join(t.TempDir(), "pw")
	os.WriteFile(broken, []byte("#!/bin/sh\necho '[ERROR] cannot write the list'\nexit 1\n"), 0o755)
	b.m.FindPW = func() string { return broken }
	left, err := b.m.forgetHanded(ctx)
	if err == nil || left != file {
		t.Fatalf("forget: %q %v (key at %s)", left, err, file)
	}
}
