//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// webviewBrowserPath is where the window's WebView2 comes from.
//
// "" makes Wails use the WebView2 runtime installed on the machine: the
// Evergreen runtime Windows 11 ships, and the one Edge installs on Windows 10.
//
// A machine without that runtime renders from Microsoft Edge's own files
// instead. Edge carries the same WebView2 payload as the runtime
// (EBWebView\<arch>\EmbeddedBrowserWebView.dll) and every Windows 10 and 11
// machine has Edge. WebView2 refuses a browser folder whose path contains
// \Edge\Application\ (CreateCoreWebView2EnvironmentWithOptions answers
// ERROR_NOT_SUPPORTED), so the files are linked into our own folder under
// %LOCALAPPDATA% and that path is handed over. The Edge version is looked up
// at every launch because an Edge update replaces the versioned folder under
// Clients\{56EB18F8-…}.
func webviewBrowserPath() string {
	if runtimeInstalled() {
		debugf("runtime installed; using it")
		return ""
	}
	dir, pv := edgeWebviewDir()
	debugf("edge dir=%q pv=%q", dir, pv)
	if dir == "" {
		return ""
	}
	rt, err := edgeRuntimeFolder(dir, pv)
	debugf("runtime folder=%q err=%v", rt, err)
	return rt
}

// debugf writes diagnostics when STUDIO_WEBVIEW_DEBUG names a file.
func debugf(format string, args ...any) {
	p := os.Getenv("STUDIO_WEBVIEW_DEBUG")
	if p == "" {
		return
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	fmt.Fprintf(f, format+"\n", args...)
	f.Close()
}

// The Evergreen WebView2 runtime registers under EdgeUpdate ClientState, one
// GUID per channel: stable, beta, dev, canary.
var runtimeChannelIDs = []string{
	"{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}",
	"{2CD8A007-E189-409D-A2C8-9AF4EF3C72AA}",
	"{0D50BFEC-CD6A-4F9A-964C-C7416E3ACB10}",
	"{65C35B14-6C1D-4122-AC46-7148CC9D6497}",
}

// The Microsoft Edge browser's EdgeUpdate client.
const edgeClientID = "{56EB18F8-B008-4CBD-B6D2-8C97FE7E9062}"

// openEdgeUpdate opens an EdgeUpdate key per-machine or per-user. EdgeUpdate
// is a 32-bit program, so its keys live in the 32-bit view; both views are
// tried because a 64-bit install registers under the default one.
func openEdgeUpdate(root registry.Key, path string) (registry.Key, error) {
	for _, view := range []uint32{registry.WOW64_32KEY, 0} {
		k, err := registry.OpenKey(root, path, registry.QUERY_VALUE|view)
		if err == nil {
			return k, nil
		}
	}
	return 0, registry.ErrNotExist
}

// runtimeInstalled reports whether any Evergreen WebView2 runtime is
// registered, per-machine or per-user. A registration alone is not enough:
// an uninstalled runtime can leave its ClientState key behind (pv set, no
// folder), and handing Wails "" then fails instead of falling back to Edge.
func runtimeInstalled() bool {
	for _, id := range runtimeChannelIDs {
		for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
			k, err := openEdgeUpdate(root, `Software\Microsoft\EdgeUpdate\ClientState\`+id)
			if err != nil {
				continue
			}
			pv, _, pvErr := k.GetStringValue("pv")
			location, _, _ := k.GetStringValue("location")
			k.Close()
			if pvErr != nil || pv == "" {
				continue
			}
			if runtimePayload(location, pv) {
				return true
			}
		}
	}
	return false
}

// runtimePayload finds an Evergreen runtime's files: at the registered
// location when the key names one, else where the runtime installs.
func runtimePayload(location, pv string) bool {
	if location != "" && webviewPayload(filepath.Join(location, pv)) {
		return true
	}
	for _, root := range []string{os.Getenv("LOCALAPPDATA"), os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles")} {
		if root != "" && webviewPayload(filepath.Join(root, "Microsoft", "EdgeWebView", "Application", pv)) {
			return true
		}
	}
	return false
}

// edgeWebviewDir is Microsoft Edge's versioned install folder when it holds
// the WebView2 payload, or "" and its version.
func edgeWebviewDir() (string, string) {
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		k, err := openEdgeUpdate(root, `Software\Microsoft\EdgeUpdate\Clients\`+edgeClientID)
		if err != nil {
			continue
		}
		location, _, locErr := k.GetStringValue("location")
		pv, _, pvErr := k.GetStringValue("pv")
		k.Close()
		if locErr != nil || pvErr != nil || location == "" || pv == "" {
			continue
		}
		dir := filepath.Join(location, pv)
		if webviewPayload(dir) {
			return dir, pv
		}
	}
	return "", ""
}

// webviewPayload reports whether dir holds the WebView2 binaries the loader
// looks for when it is given a folder.
func webviewPayload(dir string) bool {
	st, err := os.Stat(filepath.Join(dir, "EBWebView", webviewArch(), "EmbeddedBrowserWebView.dll"))
	return err == nil && !st.IsDir()
}

func webviewArch() string {
	switch runtime.GOARCH {
	case "arm64":
		return "arm64"
	case "386":
		return "x86"
	}
	return "x64"
}

// edgeRuntimeFolder builds, once per Edge version, a folder WebView2 accepts
// as a fixed-version runtime: Edge's files are hardlinked (copied if a link
// fails) into our own path, and msedge.exe is copied under the name the
// runtime's browser process is started from, msedgewebview2.exe.
func edgeRuntimeFolder(edgeDir, pv string) (string, error) {
	base := filepath.Join(os.Getenv("LOCALAPPDATA"), "ACTIVATE Studio", "webview-runtime", pv)
	marker := filepath.Join(base, ".edge-source")
	if b, err := os.ReadFile(marker); err == nil && string(b) == edgeDir && webviewPayload(base) {
		pruneRuntimeFolders(filepath.Dir(base), pv)
		return base, nil
	}
	tmp := fmt.Sprintf("%s.new.%d", base, os.Getpid())
	_ = os.RemoveAll(tmp)
	if err := linkTree(edgeDir, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return "", fmt.Errorf("link %s: %w", edgeDir, err)
	}
	if err := copyFile(filepath.Join(edgeDir, "msedge.exe"), filepath.Join(tmp, "msedgewebview2.exe")); err != nil {
		_ = os.RemoveAll(tmp)
		return "", fmt.Errorf("browser exe: %w", err)
	}
	_ = os.WriteFile(filepath.Join(tmp, ".edge-source"), []byte(edgeDir), 0o644)
	_ = os.RemoveAll(base)
	if err := os.Rename(tmp, base); err != nil {
		_ = os.RemoveAll(tmp)
		return "", fmt.Errorf("rename: %w", err)
	}
	pruneRuntimeFolders(filepath.Dir(base), pv)
	return base, nil
}

// pruneRuntimeFolders removes the runtime folders an older Edge version left
// under root, so one Edge update does not leave another copy of the browser on
// the disk for good. Only a folder this package built goes: it must be named
// like an Edge version and hold the .edge-source marker. keep is the folder in
// use, and a .new.<pid> folder is a build under way in another process; both
// stay. So does a folder newer than keep: Edge may have updated again under a
// window that is already running, and that window still renders from it. A
// folder an older window still renders from has its files open, so its removal
// fails and the next launch tries again.
func pruneRuntimeFolders(root, keep string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		name := e.Name()
		if name == keep || !e.IsDir() || !versionLike(name) || !olderThan(name, keep) {
			continue
		}
		dir := filepath.Join(root, name)
		if _, err := os.Stat(filepath.Join(dir, ".edge-source")); err != nil {
			continue
		}
		_ = os.RemoveAll(dir)
	}
}

// versionLike reports whether name is an Edge version, digits and dots only:
// the names edgeRuntimeFolder builds its folders under.
func versionLike(name string) bool {
	if name == "" || name[0] < '0' || name[0] > '9' {
		return false
	}
	for _, r := range name {
		if (r < '0' || r > '9') && r != '.' {
			return false
		}
	}
	return true
}

// olderThan reports whether Edge version a comes before b, comparing the
// dotted numbers left to right. A name that does not compare is not older,
// so its folder stays.
func olderThan(a, b string) bool {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		x, err := strconv.ParseUint(as[i], 10, 32)
		if err != nil {
			return false
		}
		y, err := strconv.ParseUint(bs[i], 10, 32)
		if err != nil {
			return false
		}
		if x != y {
			return x < y
		}
	}
	return len(as) < len(bs)
}

func linkTree(src, dst string) error {
	return filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if err := os.Link(p, target); err == nil {
			return nil
		}
		return copyFile(p, target)
	})
}
