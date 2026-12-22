//go:build !race

package transfers

// slowdown is how many times longer the timing budgets are: none without
// the race detector.
const slowdown = 1
