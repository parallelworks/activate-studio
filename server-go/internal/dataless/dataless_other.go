//go:build !darwin

package dataless

import (
	"os"
	"strings"
)

const native = false

func flagged(os.FileInfo) bool { return false }

// marked: the file carries the attribute MarkEnv names.
func marked(path string) bool {
	name := strings.TrimSpace(os.Getenv(MarkEnv))
	return name != "" && hasXattr(path, name)
}
