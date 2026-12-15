//go:build windows

package index

import (
	"os"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// inodeOf is the file index os.Stat does not read on Windows: the inode
// GUFI records there, which a words row must match.
func inodeOf(path string, st os.FileInfo) uint64 {
	return kb.FileIndex(path, st.Mode()&os.ModeSymlink == 0)
}
