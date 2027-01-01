package libapi

import (
	"os"
	"path/filepath"
	"strconv"
)

// studioRuns says whether pid is a running Studio server: this program,
// not another that has its pid since.
func studioRuns(pid int) bool {
	exe, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
	if err != nil {
		return false
	}
	self, err := os.Executable()
	return err == nil && filepath.Base(exe) == filepath.Base(self)
}
