//go:build !linux

package memlimit

// SelfRSS is 0 here: workers take new files without looking at memory,
// as the Governor, which needs the process tree, runs on Linux alone.
func SelfRSS() uint64 { return 0 }

// Tree is not read here.
func Tree(root int) (total uint64, below []Proc, ok bool) { return 0, nil, false }

// Proc is one process of the Studio's tree.
type Proc struct {
	PID, PGID int
	RSS       uint64
	Name      string
}
