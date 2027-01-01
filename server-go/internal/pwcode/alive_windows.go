//go:build windows

package pwcode

// processAlive: the endpoint daemon does not run on Windows.
func processAlive(int) bool { return false }
