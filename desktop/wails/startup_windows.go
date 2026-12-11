package main

import "golang.org/x/sys/windows"

// showStartupError shows why the window cannot open: a program with a window
// has no console, so what it prints is seen by nobody.
func showStartupError(title, msg string) {
	t, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return
	}
	m, err := windows.UTF16PtrFromString(msg)
	if err != nil {
		return
	}
	_, _ = windows.MessageBox(0, m, t, windows.MB_OK|windows.MB_ICONERROR|windows.MB_SETFOREGROUND)
}
