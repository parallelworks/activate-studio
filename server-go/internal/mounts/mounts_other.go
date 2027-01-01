//go:build !darwin

package mounts

// systemMountOf finds the mount in /proc/self/mountinfo, where there is
// one (Linux); elsewhere it cannot be told.
func systemMountOf(abs string) (Mount, bool) {
	return Longest(abs, Table("/proc/self/mountinfo"))
}
