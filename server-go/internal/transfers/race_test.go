//go:build race

package transfers

// slowdown is how many times longer the timing budgets are under the race
// detector, which makes code run 2 to 20 times slower (Go's documentation).
const slowdown = 10
