//go:build windows

package main

// bed: the multi-user bed's commands are for Linux hosts only.
func bed([]string) bool { return false }
