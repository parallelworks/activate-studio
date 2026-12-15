package main

// explorerSelect is the command line that has Explorer open the folder a
// file is in with the file selected: /select, then the path in quotes. Go's
// own quoting of /select,<path> as one argument puts the quotes around the
// whole of it when the path has a space, a form Explorer does not read.
func explorerSelect(path string) string {
	return `explorer.exe /select,"` + path + `"`
}
