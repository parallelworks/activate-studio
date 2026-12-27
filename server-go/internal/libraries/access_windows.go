//go:build windows

package libraries

import "os"

// writableDir: Windows has no access(2); a folder that opens is taken as
// writable unless it is read only.
func writableDir(dir string) bool {
	st, err := os.Stat(dir)
	return err == nil && st.IsDir() && st.Mode().Perm()&0o200 != 0
}
