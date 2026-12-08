//go:build windows

package main

import (
	"os"
	"path/filepath"
)

// fixedWebviewPath is the WebView2 runtime that ships inside the app folder
// (webview2\Microsoft.WebView2.FixedVersionRuntime.<version>.x64, unpacked
// by the installer), or "" when it is not there, and Wails uses the
// system's runtime. A machine with no network and no WebView2 — a fresh
// Windows Server image, for one — renders the window from this copy.
func fixedWebviewPath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	root := filepath.Join(filepath.Dir(exe), "webview2")
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(root, e.Name())
		if st, err := os.Stat(filepath.Join(dir, "msedgewebview2.exe")); err == nil && !st.IsDir() {
			return dir
		}
	}
	return ""
}
