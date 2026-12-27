//go:build !linux

package main

// endShell: only Linux answers a launch that its window is closing.
func endShell(string) (int, bool) { return 0, false }
