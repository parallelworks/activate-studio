//go:build darwin

package mounts

import (
	"testing"

	"golang.org/x/sys/unix"
)

// On macOS the mount comes from statfs of the path itself: a firmlinked
// home folder is on the data volume, not on /.
func TestDarwinStatfsMount(t *testing.T) {
	old := statfs
	t.Cleanup(func() { statfs = old })
	statfs = func(path string, st *unix.Statfs_t) error {
		copy(st.Mntonname[:], "/System/Volumes/Data")
		copy(st.Mntfromname[:], "/dev/disk3s5")
		return nil
	}
	m, ok := systemMountOf("/Users/tester/Documents")
	if !ok || m.Point != "/System/Volumes/Data" || m.Source != "/dev/disk3s5" {
		t.Fatalf("%+v %v", m, ok)
	}
	statfs = func(string, *unix.Statfs_t) error { return unix.ENOENT }
	if _, ok := systemMountOf("/nowhere"); ok {
		t.Error("a failed statfs gave a mount")
	}
}
