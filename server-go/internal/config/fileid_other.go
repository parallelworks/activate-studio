//go:build !linux

package config

// fileID is Linux's.
func fileID(string) (dev, ino uint64, born int64, ok bool) { return 0, 0, 0, false }

// folderID is Linux's.
func folderID(string) (ino uint64, born int64, ok bool) { return 0, 0, false }
