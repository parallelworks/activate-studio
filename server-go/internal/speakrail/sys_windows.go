package speakrail

import (
	"io/fs"
	"os/exec"
)

// Voice is not set up on Windows (fit); these let the package build there.

func memory() int64                  { return 0 }
func diskFree(string) int64          { return 0 }
func allocated(fi fs.FileInfo) int64 { return fi.Size() }
func ownGroup(*exec.Cmd)             {}
func killGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		cmd.Process.Kill()
	}
}
func terminate(int)           {}
func kill(int)                {}
func userIDs() (uid, gid int) { return 0, 0 }
