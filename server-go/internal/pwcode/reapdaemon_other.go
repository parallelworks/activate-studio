//go:build !linux

package pwcode

// daemonStart: only on Linux is the Studio the subreaper of what it
// starts, so no daemon ends as its zombie elsewhere.
func daemonStart(int) (int64, bool) { return 0, false }

func waitIfOurZombie(int, int64) bool { return true }
