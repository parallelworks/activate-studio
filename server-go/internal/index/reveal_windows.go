package index

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// canReveal: Explorer can show a file in its folder, as the Finder does on a
// Mac (reveal_other.go).
const canReveal = true

// revealFile opens the folder holding path in Explorer, the file selected
// (shellSelect). Where the shell cannot, explorer.exe /select, opens it with
// the file at least in focus. Its command line is written out: Go's quoting of /select,<path> as one
// argument puts the quotes around all of it when the path has a space, a
// form Explorer does not read. Explorer exits with 1 when it has opened the
// window, so only a failure to start it is an error.
func revealFile(ctx context.Context, path string) error {
	if shellSelect(path) == nil {
		return nil
	}
	exe := "explorer.exe"
	if root := os.Getenv("SystemRoot"); root != "" {
		exe = filepath.Join(root, "explorer.exe")
	}
	cmd := exec.CommandContext(ctx, exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: explorerSelect(path)}
	var exit *exec.ExitError
	if err := cmd.Run(); err != nil && !errors.As(err, &exit) {
		return err
	}
	return nil
}
