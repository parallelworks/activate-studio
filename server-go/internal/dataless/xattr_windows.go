//go:build windows

package dataless

func hasXattr(string, string) bool { return false }

func xattrValue(string, string) string { return "" }
