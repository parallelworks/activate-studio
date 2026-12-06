//go:build unix

package search

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// otherOwner is a folder as another account made it.
type otherOwner struct {
	fs.FileInfo
	uid uint32
}

func (o otherOwner) Sys() any { return &syscall.Stat_t{Uid: o.uid} }

// A staging folder is used only when it is this account's own, whatever
// another account's permissions are: one it made could be swapped on the way.
func TestStagingOwnerOnly(t *testing.T) {
	private, err := os.MkdirTemp("", "staging-") // 0700, unlike t.TempDir
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(private)
	own, err := os.Lstat(private)
	if err != nil {
		t.Fatal(err)
	}
	if !stagingOwnerOnly(own) {
		t.Fatal("this account's own private folder was refused")
	}
	if stagingOwnerOnly(otherOwner{own, uint32(os.Geteuid() + 1)}) {
		t.Fatal("a folder another account owns was used")
	}
	wide := filepath.Join(t.TempDir(), "wide")
	os.Mkdir(wide, 0o755)
	os.Chmod(wide, 0o755) // the umask may have made it stricter
	st, err := os.Lstat(wide)
	if err != nil {
		t.Fatal(err)
	}
	if stagingOwnerOnly(st) {
		t.Fatal("a folder other accounts can enter was used")
	}
	// The export folder itself may be readable, but no other account may write it.
	if !exportDirOwned(st) {
		t.Fatal("an export folder no other account can write was refused")
	}
	if exportDirOwned(otherOwner{st, uint32(os.Geteuid() + 1)}) {
		t.Fatal("an export folder another account owns was used")
	}
	os.Chmod(wide, 0o777)
	if st, err = os.Lstat(wide); err != nil || exportDirOwned(st) {
		t.Fatalf("an export folder other accounts can write was used: %v", err)
	}
}

// A writable export folder is refused even before .studio-staging is made:
// another account could rename the staging folder away over the run.
func TestMakeStagingRefusesAWritableExportFolder(t *testing.T) {
	dir, err := os.MkdirTemp("", "exports-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	os.Chmod(dir, 0o777)
	if _, err := makeStaging(dir); err == nil {
		t.Fatal("a writable export folder was used")
	}
	os.Chmod(dir, 0o755)
	if _, err := makeStaging(dir); err != nil {
		t.Fatalf("a folder no other account can write was refused: %v", err)
	}
}

// A folder above the export folder that another account can write in is
// refused, naming it: it could rename the export folder after the check.
func TestMakeStagingRefusesAWritableAncestor(t *testing.T) {
	parent, err := os.MkdirTemp("", "exports-parent-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(parent)
	os.Chmod(parent, 0o775)
	dir := filepath.Join(parent, "exports")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	os.Chmod(dir, 0o700)
	if _, err := makeStaging(dir); err == nil {
		t.Fatal("an export folder under a writable one was used")
	} else if !strings.Contains(err.Error(), parent) {
		t.Fatalf("the error does not name the writable ancestor: %v", err)
	}
}

// A sticky folder above the export folder is allowed: another account cannot
// rename this account's entries there.
func TestMakeStagingAllowsAStickyAncestor(t *testing.T) {
	parent, err := os.MkdirTemp("", "exports-sticky-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(parent)
	if err := os.Chmod(parent, os.ModeSticky|0o777); err != nil {
		t.Skipf("a sticky folder cannot be made here: %v", err)
	}
	dir := filepath.Join(parent, "exports")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	os.Chmod(dir, 0o700)
	staging, err := makeStaging(dir)
	if err != nil {
		t.Fatalf("an export folder in a sticky one was refused: %v", err)
	}
	os.RemoveAll(staging)
}

// A safe path passes: the export folder and its ancestors are this account's
// own, or at least not writable by another account.
func TestMakeStagingAcceptsASafePath(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "a", "b", "exports")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	os.Chmod(dir, 0o755) // the umask may have made it stricter
	staging, err := makeStaging(dir)
	if err != nil {
		t.Fatalf("a safe export folder was refused: %v", err)
	}
	os.RemoveAll(staging)
}

// A symlinked export folder is accepted when its target passes the same
// checks, and refused when the target, or a folder above it, does not.
func TestMakeStagingSymlinkedExportFolder(t *testing.T) {
	target := t.TempDir()
	link := filepath.Join(t.TempDir(), "exports")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks are not available here: %v", err)
	}
	staging, err := makeStaging(link)
	if err != nil {
		t.Fatalf("a link to a safe folder was refused: %v", err)
	}
	os.RemoveAll(staging)
	// The target is checked, not just the folder the link is in.
	os.Chmod(target, 0o777)
	if _, err := makeStaging(link); err == nil {
		t.Fatal("a link to a writable folder was used")
	}
	// So are the folders above the target, which could rename it.
	unsafeParent := t.TempDir()
	os.Chmod(unsafeParent, 0o775)
	inner := filepath.Join(unsafeParent, "inner")
	if err := os.Mkdir(inner, 0o700); err != nil {
		t.Fatal(err)
	}
	os.Chmod(inner, 0o700)
	link2 := filepath.Join(t.TempDir(), "exports2")
	if err := os.Symlink(inner, link2); err != nil {
		t.Skipf("symlinks are not available here: %v", err)
	}
	if _, err := makeStaging(link2); err == nil {
		t.Fatal("a link to a folder under a writable one was used")
	}
}
