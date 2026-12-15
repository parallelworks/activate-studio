//go:build !windows

package terminal

import (
	"os"
	"os/exec"

	"github.com/creack/pty"
)

// startPTY starts cmd on a new pseudo-terminal of the given size.
func startPTY(cmd *exec.Cmd, size winsize) (*os.File, error) {
	return pty.StartWithSize(cmd, &pty.Winsize{Cols: size.Cols, Rows: size.Rows})
}

// resizePTY tells the shell its viewport changed.
func resizePTY(f *os.File, size winsize) error {
	return pty.Setsize(f, &pty.Winsize{Cols: size.Cols, Rows: size.Rows})
}
