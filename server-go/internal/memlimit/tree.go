package memlimit

// Proc is one process below the server.
type Proc struct {
	PID, PPID, PGID int
	// RSS is the memory the process holds of its own (status).
	RSS    uint64
	Name   string
	UID    int
	Zombie bool
}

// Tree is the memory process root and every process below it hold.
func Tree(root int) (total uint64, ok bool) {
	self, below, ok := Snapshot(root)
	total = self
	for _, p := range below {
		total += p.RSS
	}
	return total, ok
}
