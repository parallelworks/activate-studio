//go:build windows

package dataless

func hasXattr(string, string) bool { return false }
