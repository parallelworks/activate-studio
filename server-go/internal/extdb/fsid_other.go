//go:build !darwin

package extdb

// systemMountOf finds the mount in /proc/self/mountinfo, where there is
// one (Linux); elsewhere it cannot be told.
func systemMountOf(abs string) (Mount, bool) {
	return longestMount(abs, mountInfo("/proc/self/mountinfo"))
}
