//go:build !windows

package index

import (
	"context"
	"os/exec"
	"runtime"
)

// canReveal: the Finder can show a file in its folder (macOS). Elsewhere the
// server has no file manager it knows to ask, and says where the file is.
const canReveal = runtime.GOOS == "darwin"

// revealFile shows path selected in the Finder.
func revealFile(ctx context.Context, path string) error {
	return exec.CommandContext(ctx, "open", "-R", path).Run()
}
