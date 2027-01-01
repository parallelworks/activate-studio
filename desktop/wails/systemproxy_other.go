//go:build !windows

package main

// readSystemProxy: only a Windows tree has no run script to read the
// system's proxy (deploy/mac/studio-run.sh does on a Mac).
func readSystemProxy() (systemProxy, bool) { return systemProxy{}, false }
