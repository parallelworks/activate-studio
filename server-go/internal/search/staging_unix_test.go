//go:build unix

package search

import (
	"io/fs"
	"os"
	"path/filepath"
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
}
