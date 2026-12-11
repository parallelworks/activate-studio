//go:build !windows

package main

// webviewBrowserPath is the Windows-only WebView2 choice; macOS and Linux use
// the web view their system gives them.
func webviewBrowserPath() string { return "" }
