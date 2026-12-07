//go:build windows

package search

import "io/fs"

// stagingOwnerOnly: Windows keeps access in ACLs, not unix modes, and the
// Studio runs as one account there, so the folder is taken as it is.
func stagingOwnerOnly(fs.FileInfo) bool { return true }

// exportDirMine: Windows keeps access in ACLs, not unix modes, and the Studio
// runs as one account there, so the folder is taken as it is.
func exportDirMine(fs.FileInfo) bool { return true }

// exportDirWritable: Windows keeps access in ACLs, not unix modes, so no
// write bit is read and nothing is warned about.
func exportDirWritable(fs.FileInfo) bool { return false }

// exportDirSafe: the checks below are Unix-only, since they read unix
// permission bits. Windows keeps access in ACLs and the Studio runs as one
// account there, so nothing is checked; a Windows GUFI that opens the paths it
// is given by name as the Studio's account would need them written for ACLs
// before an export there could be kept safe.
func exportDirSafe(string) (string, error) { return "", nil }
