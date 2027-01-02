//go:build !(linux || darwin || freebsd || netbsd || openbsd || dragonfly || windows)

package extract

import "os/exec"

func lowBeforeStart(*exec.Cmd) {}
func lowAfterStart(*exec.Cmd)  {}

// LowerPriority does nothing here.
func LowerPriority() {}
