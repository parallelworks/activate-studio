//go:build !windows

package main

// fixedWebviewPath is the Windows-only runtime inside the app folder;
// macOS and Linux use the web view their system gives them.
func fixedWebviewPath() string { return "" }
