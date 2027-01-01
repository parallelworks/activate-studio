//go:build !linux && !darwin

package memlimit

// SelfRSS is 0 here: workers take new files without looking at memory,
// as the Governor, which needs the process tree, runs on Linux alone.
func SelfRSS() uint64 { return 0 }

// Snapshot is not read here.
func Snapshot(root int) (self uint64, below []Proc, ok bool) { return 0, nil, false }

func cmdline(pid int) []string { return nil }

func environ(pid int) map[string]string { return nil }

func procStart(pid int) uint64 { return 0 }
