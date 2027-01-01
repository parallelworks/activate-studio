package index

import "path/filepath"

// explorerSelect is the command line that has Explorer open the folder a file
// is in with the file selected: /select, then the path in quotes
// (reveal_windows.go).
func explorerSelect(path string) string {
	return `explorer.exe /select,"` + filepath.FromSlash(path) + `"`
}
