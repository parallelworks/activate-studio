package extract

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// lowBeforeStart has the helper made below normal priority; its job
// object's processes inherit it.
func lowBeforeStart(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.BELOW_NORMAL_PRIORITY_CLASS
}

func lowAfterStart(*exec.Cmd) {}
