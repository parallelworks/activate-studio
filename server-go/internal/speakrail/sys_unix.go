//go:build unix

package speakrail

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// diskFree is what can still be written in dir, or in the nearest folder
// above it that exists.
func diskFree(dir string) int64 {
	for {
		var st unix.Statfs_t
		if unix.Statfs(dir, &st) == nil {
			return int64(st.Bavail) * int64(st.Bsize)
		}
		up := filepath.Dir(dir)
		if up == dir {
			return 0
		}
		dir = up
	}
}

// allocated is the disk a file takes: Speakrail's downloads have their
// full length from the start, and fill it as they come.
func allocated(fi fs.FileInfo) int64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return min(st.Blocks*512, fi.Size())
	}
	return fi.Size()
}

// ownGroup starts cmd in a process group of its own.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	parentDeath(cmd.SysProcAttr)
}

func killGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

func terminate(pid int) { syscall.Kill(pid, syscall.SIGTERM) }
func kill(pid int)      { syscall.Kill(pid, syscall.SIGKILL) }

// userIDs are this account's ids, for a container that writes a file here.
func userIDs() (uid, gid int) { return os.Getuid(), os.Getgid() }
