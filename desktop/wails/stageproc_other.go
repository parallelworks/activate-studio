//go:build !linux

package main

// procStart: where the system does not tell it here, a stage is checked by
// its server's pid and its time alone.
func procStart(int) (uint64, bool) { return 0, false }
