//go:build !linux && !darwin && !windows

package memlimit

// Total is not known here, so a share ("50%") is no limit; an amount
// ("6G") still sizes the index's workers.
func Total() uint64 { return 0 }

func bounded() bool { return false }
