//go:build windows

package terminal

import (
	"errors"
	"os"
	"os/exec"
)

// startPTY has no PTY on Windows yet: the Studio's terminal asks for macOS
// or Linux. Keeping this here lets every package still compile for the
// Windows desktop build, which runs the Studio in WSL2.
func startPTY(*exec.Cmd, winsize) (*os.File, error) {
	return nil, errors.New("the Studio's terminal needs macOS or Linux")
}

func resizePTY(*os.File, winsize) error {
	return errors.New("the Studio's terminal needs macOS or Linux")
}
