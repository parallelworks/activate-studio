//go:build unix

package search

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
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

// fakePath is one entry of a test filesystem: a folder, a file or a link.
type fakePath struct {
	mode   os.FileMode
	uid    uint32
	dev    uint64
	target string
}

// fakeFS is a filesystem a test can give the owners and mount points that
// cannot be made without root.
type fakeFS map[string]fakePath

// dir adds a folder.
func (f fakeFS) dir(path string, perm os.FileMode, uid uint32, dev uint64) {
	f[path] = fakePath{mode: os.ModeDir | perm, uid: uid, dev: dev}
}

// link adds a link to target.
func (f fakeFS) link(path string, uid uint32, dev uint64, target string) {
	f[path] = fakePath{mode: os.ModeSymlink | 0o777, uid: uid, dev: dev, target: target}
}

type fakeInfo struct {
	name string
	mode os.FileMode
	uid  uint32
	dev  uint64
}

func (f fakeInfo) Name() string       { return f.name }
func (f fakeInfo) Size() int64        { return 0 }
func (f fakeInfo) Mode() os.FileMode  { return f.mode }
func (f fakeInfo) ModTime() time.Time { return time.Time{} }
func (f fakeInfo) IsDir() bool        { return f.mode.IsDir() }

// Sys gives the owner the checks read. It leaves Dev out, since that field is
// int32 on darwin and uint64 on Linux; sameFS compares fakeInfo.dev instead.
func (f fakeInfo) Sys() any { return &syscall.Stat_t{Uid: f.uid} }

// sameFS tells the fake folders' devices apart, so a test can place a mount
// point without root.
func (f fakeFS) sameFS(a, b fs.FileInfo) (bool, error) {
	fa, aok := a.(fakeInfo)
	fb, bok := b.(fakeInfo)
	if !aok || !bok {
		return false, errors.New("a fake filesystem was asked about a real file")
	}
	return fa.dev == fb.dev, nil
}

func (f fakeFS) lookup(path string) (fs.FileInfo, error) {
	p := filepath.Clean(path)
	e, ok := f[p]
	if !ok {
		return nil, &os.PathError{Op: "lstat", Path: p, Err: os.ErrNotExist}
	}
	return fakeInfo{name: filepath.Base(p), mode: e.mode, uid: e.uid, dev: e.dev}, nil
}

// checks gives the path checks this filesystem. The walk stats only paths it
// has already resolved, so stat and lstat read the same table.
func (f fakeFS) checks() pathChecks {
	c := pathChecks{sameFS: f.sameFS}
	c.stat = f.lookup
	c.lstat = f.lookup
	c.readlink = func(path string) (string, error) {
		e, ok := f[filepath.Clean(path)]
		if !ok {
			return "", &os.PathError{Op: "readlink", Path: path, Err: os.ErrNotExist}
		}
		return e.target, nil
	}
	return c
}

// A folder above the export folder that another account owns is refused even
// when no group or other write bit is set: its owner can make it writable and
// rename the export folder from it.
func TestExportDirSafeRefusesAForeignOwnedAncestor(t *testing.T) {
	me := uint32(os.Geteuid())
	f := fakeFS{}
	f.dir("/", 0o755, 0, 1)
	f.dir("/home", 0o755, me+1, 1)
	f.dir("/home/other", 0o755, me, 1)
	f.dir("/home/other/exports", 0o700, me, 1)
	err := f.checks().exportDirSafe("/home/other/exports")
	if err == nil {
		t.Fatal("an export folder under one another account owns was used")
	}
	if !strings.Contains(err.Error(), "/home") {
		t.Fatalf("the error does not name the foreign-owned folder: %v", err)
	}
}

// A sticky folder above the export folder is allowed only when it is this
// account's or root's: the owner of a sticky folder can rename its entries
// whatever the sticky bit says.
func TestExportDirSafeRefusesAForeignOwnedStickyAncestor(t *testing.T) {
	me := uint32(os.Geteuid())
	f := fakeFS{}
	f.dir("/", 0o755, 0, 1)
	f.dir("/tmp", os.ModeSticky|0o777, me+1, 1)
	f.dir("/tmp/exports", 0o700, me, 1)
	err := f.checks().exportDirSafe("/tmp/exports")
	if err == nil {
		t.Fatal("an export folder in a sticky folder another account owns was used")
	}
	if !strings.Contains(err.Error(), "/tmp") {
		t.Fatalf("the error does not name the foreign-owned sticky folder: %v", err)
	}
}

// A root-owned sticky folder is still allowed: root is the trusted owner.
func TestExportDirSafeAllowsARootOwnedStickyAncestor(t *testing.T) {
	me := uint32(os.Geteuid())
	f := fakeFS{}
	f.dir("/", 0o755, 0, 1)
	f.dir("/tmp", os.ModeSticky|0o777, 0, 1)
	f.dir("/tmp/exports", 0o700, me, 1)
	if err := f.checks().exportDirSafe("/tmp/exports"); err != nil {
		t.Fatalf("an export folder in a sticky root-owned folder was refused: %v", err)
	}
}

// The folders above a mount point are checked: renaming one of them moves the
// mount path with it, even though the mount point itself cannot be renamed.
func TestExportDirSafeChecksAboveAMountPoint(t *testing.T) {
	me := uint32(os.Geteuid())
	f := fakeFS{}
	f.dir("/", 0o755, 0, 1)
	f.dir("/srv", 0o775, me, 1) // writable by group
	f.dir("/srv/shared", 0o755, me, 1)
	f.dir("/srv/shared/mnt", 0o755, me, 2) // a mount point
	f.dir("/srv/shared/mnt/exports", 0o700, me, 2)
	err := f.checks().exportDirSafe("/srv/shared/mnt/exports")
	if err == nil {
		t.Fatal("a writable folder above a mount point was not checked")
	}
	if !strings.Contains(err.Error(), "/srv") {
		t.Fatalf("the error does not name the writable folder above the mount point: %v", err)
	}
}

// A link reached only while resolving another link's target is checked too: a
// folder above it that another account can write in could swap it.
func TestExportDirSafeChecksASymlinkInsideALinksTarget(t *testing.T) {
	me := uint32(os.Geteuid())
	f := fakeFS{}
	f.dir("/", 0o755, 0, 1)
	f.dir("/a", 0o755, me, 1)
	f.link("/a/link1", me, 1, "/wide/link2")
	f.dir("/wide", 0o775, me, 1) // writable by group
	f.link("/wide/link2", me, 1, "/safe/real")
	f.dir("/safe", 0o755, me, 1)
	f.dir("/safe/real", 0o700, me, 1)
	err := f.checks().exportDirSafe("/a/link1")
	if err == nil {
		t.Fatal("a link inside another link's target under a writable folder was used")
	}
	if !strings.Contains(err.Error(), "/wide") {
		t.Fatalf("the error does not name the writable folder: %v", err)
	}
}

// A safe path through a link passes when every folder and link on the way is
// this account's or root's and none can be renamed by another account.
func TestExportDirSafeAcceptsASafeLink(t *testing.T) {
	me := uint32(os.Geteuid())
	f := fakeFS{}
	f.dir("/", 0o755, 0, 1)
	f.dir("/tmp", os.ModeSticky|0o777, 0, 1)
	f.link("/tmp/link", me, 1, "/safe/real")
	f.dir("/safe", 0o755, me, 1)
	f.dir("/safe/real", 0o700, me, 1)
	if err := f.checks().exportDirSafe("/tmp/link"); err != nil {
		t.Fatalf("a safe link was refused: %v", err)
	}
}

// The components after a link are carried past it, not dropped: the export
// folder is the link's target plus that tail.
func TestExportDirSafeChecksThePathAfterALink(t *testing.T) {
	me := uint32(os.Geteuid())
	f := fakeFS{}
	f.dir("/", 0o755, 0, 1)
	f.dir("/a", 0o755, me, 1)
	f.link("/a/link1", me, 1, "/safe")
	f.dir("/safe", 0o700, me, 1)
	f.dir("/safe/exports", 0o777, me, 1) // the tail's folder, writable by other accounts
	if err := f.checks().exportDirSafe("/a/link1/exports"); err == nil {
		t.Fatal("the folders after a link were not checked")
	}
}

// A ".." after a link applies to the path the link resolved to, as the
// operating system resolves it, not to the written path cleaned lexically.
func TestExportDirSafeResolvesDotDotAfterALink(t *testing.T) {
	me := uint32(os.Geteuid())
	f := fakeFS{}
	f.dir("/", 0o755, 0, 1)
	f.dir("/srv", 0o755, me, 1)
	f.link("/srv/exports", me, 1, "../shared/current/../out")
	f.dir("/shared", 0o755, me, 1)
	f.link("/shared/current", me, 1, "/project/releases")
	f.dir("/shared/out", 0o700, me, 1) // what a lexical clean would check, safely
	f.dir("/project", 0o755, me, 1)
	f.dir("/project/releases", 0o755, me, 1)
	f.dir("/project/out", 0o777, me, 1) // what the system resolves to, unsafe
	if err := f.checks().exportDirSafe("/srv/exports"); err == nil {
		t.Fatal("a .. after a link was cleaned instead of resolved")
	}
}

// The same holds for an absolute link target with a link before a "..".
func TestExportDirSafeResolvesDotDotAfterAnAbsoluteLink(t *testing.T) {
	me := uint32(os.Geteuid())
	f := fakeFS{}
	f.dir("/", 0o755, 0, 1)
	f.dir("/srv", 0o755, me, 1)
	f.link("/srv/exports", me, 1, "/abs/current/../out")
	f.dir("/abs", 0o755, me, 1)
	f.link("/abs/current", me, 1, "/project/releases")
	f.dir("/abs/out", 0o700, me, 1) // what a lexical clean would check, safely
	f.dir("/project", 0o755, me, 1)
	f.dir("/project/releases", 0o755, me, 1)
	f.dir("/project/out", 0o777, me, 1) // what the system resolves to, unsafe
	if err := f.checks().exportDirSafe("/srv/exports"); err == nil {
		t.Fatal("a .. after an absolute link was cleaned instead of resolved")
	}
}

// A mount point's own entry is skipped: its parent may be writable by another
// account, but the mount point cannot be renamed. The walk carries on below.
func TestExportDirSafeSkipsAMountPointsOwnEntry(t *testing.T) {
	me := uint32(os.Geteuid())
	f := fakeFS{}
	f.dir("/", 0o755, 0, 1)
	f.dir("/srv", 0o755, me, 1)
	f.dir("/srv/mnt", 0o775, me, 2)      // a mount point writable by group
	f.dir("/srv/mnt/data", 0o700, me, 3) // a mount point whose own entry would be refused
	f.dir("/srv/mnt/data/exports", 0o700, me, 3)
	if err := f.checks().exportDirSafe("/srv/mnt/data/exports"); err != nil {
		t.Fatalf("a mount point's own entry was checked: %v", err)
	}
}

// The walk carries on below a mount point: a writable folder inside it is
// still refused, where stopping at the mount point would not see it.
func TestExportDirSafeChecksBelowAMountPoint(t *testing.T) {
	me := uint32(os.Geteuid())
	f := fakeFS{}
	f.dir("/", 0o755, 0, 1)
	f.dir("/srv", 0o755, me, 1)
	f.dir("/srv/mnt", 0o755, me, 2)      // a mount point
	f.dir("/srv/mnt/data", 0o775, me, 2) // writable by group, inside the mount
	f.dir("/srv/mnt/data/exports", 0o700, me, 2)
	err := f.checks().exportDirSafe("/srv/mnt/data/exports")
	if err == nil {
		t.Fatal("a writable folder inside a mount point was not checked")
	}
	if !strings.Contains(err.Error(), "/srv/mnt/data") {
		t.Fatalf("the error does not name the writable folder inside the mount: %v", err)
	}
}
