//go:build !windows

package main

// workArea is only read on Windows; elsewhere fitWindow asks Wails for the
// screens. See fitscreen_windows.go.
func workArea() (x, y, w, h int, ok bool) {
	return 0, 0, 0, 0, false
}
