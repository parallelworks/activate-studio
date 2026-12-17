// ACTIVATE Studio desktop shell for Linux (and Windows, which shares the
// code): a native window around the Studio's server, as the macOS app's
// Swift shell is (deploy/mac/shell/StudioShell.swift).
//
// It starts the Studio's server on a loopback port, waits for
// GET /api/version, shows the Studio, starts the server again when it exits
// with 75 (a setting changed) or 76 (an update replaced the payload), shows
// an error with Try Again when it exits otherwise, and stops it, with every
// process it started, when the window closes, on TERM, and when the shell
// itself is killed. The window opens a reverse proxy the shell serves on
// 127.0.0.1 (proxy.go), which puts the shim first in each page; the shim
// (shell/shim.js) gives the page the macOS window's bridge,
// window.webkit.messageHandlers.studioShell.postMessage({action, ...}), so
// web/src/nativeShell.ts works unchanged: the folder chooser, following the
// server to another port, relaunch after an update, downloads into
// ~/Downloads and links that leave the Studio opening in the browser.
//
// One shell runs per data folder. A second launch asks the first to bring
// its window forward and exits.
//
// On Windows an installed app's server is not the window's child: the same
// program started with --background runs it, at login and whenever the
// window opens with none running, and keeps it running when the window
// closes, as the Mac's LaunchAgent does; the window attaches to it
// (bghost.go). --stop ends it, which the installers and uninstallers run.
//
// Environment:
//
//	STUDIO_TREE            the payload tree (studio-run.sh, app/); default: the
//	                       folder above the one this executable is in, when it has
//	                       studio-run.sh. The launcher sets it to the logical path of
//	                       the install's "current" link, which survives an update.
//	                       On Windows the tree has no run script: it is the folder
//	                       this executable is in, when it has app\bin\studio-server.exe
//	                       (payload.go).
//	STUDIO_DATA_DIR        per-user data (studio.env, index, logs, run/); default
//	                       ~/.local/share/activate-studio-data, on Windows
//	                       %LOCALAPPDATA%\ACTIVATE Studio
//	STUDIO_DEFAULT_KB      the documents folder when studio.env names none;
//	                       default ~/Documents/ACTIVATE Studio
//	STUDIO_APP_DIR         without a tree: the Studio checkout (server-go, web/dist)
//	STUDIO_GO_SERVER_BIN   without a tree: the server; default: the checkout's
//	                       server-go/bin/studio-server, with the semantic map beside it
//	                       (or STUDIO_SEMANTIC_MAP_BIN)
//	STUDIO_SHELL_TEST=1    the install check (selftest.go)
//
// Build (Linux): go build -tags desktop,production,webkit2_41 for WebKitGTK
// 4.1, without webkit2_41 for 4.0 (see desktop/linux/build_shell.sh).
// Build (Windows, from any system): GOOS=windows CGO_ENABLED=0 go build
// -tags desktop,production -ldflags -H=windowsgui, with the icon and manifest
// resources deploy/windows/build_app.sh makes.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/logger"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

const windowTitle = "ACTIVATE Studio"

// The window's size, in logical pixels, when the screen has room for it
// (fitWindow in app.go shrinks it on smaller screens).
const (
	windowWidth  = 1400
	windowHeight = 900
	windowMinW   = 720
	windowMinH   = 480
)

// version is set at build time (-ldflags "-X main.version=...").
var version = "dev"

func main() {
	// Linux: the server's guard (pdeathsig_linux.go) is this executable.
	if maybeRunGuard() {
		return
	}
	// Started again by a window that is closing (reopen.go): let it end first.
	if v := os.Getenv("STUDIO_WAIT_PID"); v != "" {
		os.Unsetenv("STUDIO_WAIT_PID")
		waitForPID(v)
	}
	// macOS: the launcher's flags (--install, --stop, --uninstall, --help).
	if code, ok := maybePassThrough(); ok {
		os.Exit(code)
	}
	// Windows: the background server, and --stop, which ends it (bghost.go).
	if code, ok := maybeBackground(); ok {
		os.Exit(code)
	}
	if len(os.Args) > 1 && (os.Args[1] == "--version" || os.Args[1] == "-version") {
		fmt.Println("ACTIVATE Studio shell", version, webkitAPI)
		return
	}
	cfg, err := loadConfig()
	if err != nil {
		startupFailed(2, err.Error())
	}
	app := NewApp(cfg)

	// One shell per data folder: a second one shows the first's window.
	inst, other, err := acquireInstance(cfg.DataDir, app.show)
	if err != nil {
		startupFailed(1, err.Error())
	}
	if other {
		fmt.Fprintln(os.Stderr, "ACTIVATE Studio is already running; its window was brought forward.")
		return
	}
	app.inst = inst
	defer inst.Release()
	// This window is the current copy's program, so an update that asked
	// for the app to be reopened has had it (macOS: launcher.sh does the
	// same). Without this, Settings kept offering Reopen now.
	clearReopenMark(cfg.DataDir)

	// Before Run: the window's allowed origins name this port.
	if err := app.listenLocal(); err != nil {
		startupFailed(1, fmt.Sprint("The shell could not listen on 127.0.0.1: ", err))
	}

	useOwnTitleBar(windowTitle)
	app.restoreBarColor()
	app.restoreCompactTitle()
	app.restoreZoom()
	watchMacWindow()

	winOpts := &windows.Options{
		// The installed WebView2 runtime, or Microsoft Edge's own copy
		// on a machine without one (webview_windows.go).
		WebviewBrowserPath: webviewBrowserPath(),
		// The web view's own data (local storage, cache) with the
		// Studio's, not beside the executable.
		WebviewUserDataPath: filepath.Join(cfg.DataDir, "webview"),
		// The zoom the last launch ended with (zoom.go). Ctrl and the
		// wheel do not zoom on their own: the shell holds the level.
		ZoomFactor: app.launchZoom(),
	}
	// Windows: the caption in the page's color and the window maximized if
	// it was closed so (window_windows.go).
	startState := app.startWindows(winOpts)

	err = wails.Run(&options.App{
		Title:            windowTitle,
		Width:            windowWidth,
		Height:           windowHeight,
		MinWidth:         windowMinW,
		MinHeight:        windowMinH,
		WindowStartState: startState,
		AssetServer: &assetserver.Options{
			Handler: app.proxy.AssetHandler(),
		},
		OnStartup:  app.startup,
		OnShutdown: app.shutdown,
		// Windows: the window's place, kept for the next launch; nil
		// elsewhere, where Wails then quits at once rather than after it.
		OnBeforeClose: app.closeHook(),
		Bind:          []interface{}{app.bridge},
		// The Studio page on the proxy's port may call the bound methods.
		// Wails v2 refuses calls from any origin but its own unless listed
		// here; the shell holds this port from before the window exists
		// until it exits.
		BindingsAllowedOrigins: fmt.Sprintf("http://127.0.0.1:%d", app.localPort),
		// Copy and paste in the page's context menu, where shim.js leaves it
		// (over text and fields).
		EnableDefaultContextMenu: true,
		// WebKitGTK gives the page nothing of a drop from a file manager, so
		// the shell takes the drop too (droppedfiles.go). The web view keeps
		// its own, for the page's drag highlights.
		DragAndDrop:        &options.DragAndDrop{EnableFileDrop: runtime.GOOS == "linux"},
		LogLevel:           logger.INFO,
		LogLevelProduction: logger.WARNING,
		Linux: &linux.Options{
			ProgramName:      "activate-studio",
			WebviewGpuPolicy: linux.WebviewGpuPolicyOnDemand,
		},
		// macOS: the Swift window's menus and About panel (launcher_darwin.go);
		// Windows: its menu bar (menu.go).
		Menu:    appMenu(app),
		Mac:     macOptions(app.compactTitle),
		Windows: winOpts,
	})
	// The window is gone; its page's helper processes end before the shell
	// does (webkitreap_linux.go).
	reapWebKit(5 * time.Second)
	if err != nil {
		app.sup.Stop()
		inst.Release()
		startupFailed(1, fmt.Sprint("Error: ", err))
	}
}

// startupFailed reports why the shell cannot open its window and exits with
// code: on stderr, and on Windows, where a program with a window has no
// console to print to, in a message box too (startup_windows.go).
func startupFailed(code int, msg string) {
	fmt.Fprintln(os.Stderr, msg)
	showStartupError(windowTitle, msg)
	os.Exit(code)
}

func loadConfig() (Config, error) {
	cfg := Config{
		DataDir:    envOr("STUDIO_DATA_DIR", defaultDataDir()),
		Test:       os.Getenv("STUDIO_SHELL_TEST") == "1",
		TestPlan:   envOr("STUDIO_SHELL_TEST_PLAN", "install"),
		TestDir:    os.Getenv("STUDIO_SHELL_TEST_DIR"),
		TestFolder: os.Getenv("STUDIO_SHELL_TEST_FOLDER"),
		TestSearch: os.Getenv("STUDIO_SHELL_TEST_SEARCH"),
		// Windows: deploy/windows/test_install.ps1.
		TestVCRuntime: os.Getenv("STUDIO_SHELL_TEST_VCRUNTIME"),
		FocusGuard:    true,
	}
	// Wails' asset origin: WebKitGTK uses a wails:// scheme, WebView2
	// intercepts http://wails.localhost.
	cfg.StartOrigin = "wails://wails"
	if runtime.GOOS == "windows" {
		cfg.StartOrigin = "http://wails.localhost"
	}
	if cfg.Test && cfg.TestDir == "" {
		cfg.TestDir = filepath.Join(cfg.DataDir, "selftest")
	}
	cfg.KBRoot = envOr("STUDIO_DEFAULT_KB", filepath.Join(documentsDir(), "ACTIVATE Studio"))

	platformConfig(&cfg)
	if cfg.Launcher != "" {
		// macOS: the launcher runs the server (launcher_darwin.go).
	} else if tree := findTree(); tree != "" {
		cfg.Tree = tree
		// Linux starts the server through the payload's run script. A
		// Windows tree has none (the shell sets the same environment
		// itself, see Supervisor.serverEnv), so the Go server runs directly.
		if p := filepath.Join(tree, "studio-run.sh"); fileExists(p) {
			cfg.RunScript = p
		}
		cfg.AppDir = filepath.Join(tree, "app")
		if cfg.RunScript == "" {
			if server, _ := payloadServer(runtime.GOOS, os.Getenv, tree); server == "" {
				return cfg, fmt.Errorf("%s has no Go server (%s)", tree, filepath.Join("app", "bin", binName(runtime.GOOS, "studio-server")))
			}
		}
	} else {
		cfg.AppDir = os.Getenv("STUDIO_APP_DIR")
		if cfg.AppDir == "" {
			cfg.AppDir = findAppDir()
		}
		if cfg.AppDir == "" {
			return cfg, fmt.Errorf("the Studio was not found: set STUDIO_TREE to the folder holding studio-run.sh, or STUDIO_APP_DIR to the checkout holding server-go")
		}
		cfg.Server, cfg.SemanticMap = checkoutServer(runtime.GOOS, os.Getenv, cfg.AppDir)
		if cfg.Server == "" {
			return cfg, fmt.Errorf("%s has no server-go/bin/studio-server: build it there (go build -o bin/ ./cmd/studio-server ./cmd/semantic-map in server-go), or set STUDIO_GO_SERVER_BIN", cfg.AppDir)
		}
	}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// findTree is the payload tree: STUDIO_TREE, else the folder above the one
// this executable is in (<tree>/bin/activate-studio-wk41), or on Windows
// the folder this executable is in (<tree>/ACTIVATE Studio.exe). A tree
// holds studio-run.sh (Linux and macOS), or the manifest and the server
// (a Windows tree, which has no run script). The path is used as given, not
// resolved: an install's "current" link points at a different folder after
// an update, and the next start of the server must read the new one.
func findTree() string {
	if t := os.Getenv("STUDIO_TREE"); t != "" {
		if isTree(t) {
			return t
		}
		return ""
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if strings.Contains(exe, "(deleted)") {
		return ""
	}
	dir := filepath.Dir(exe)
	// Windows: the shell sits at the tree's root.
	if isTree(dir) {
		return dir
	}
	// Linux: <tree>/bin/<shell>.
	t := filepath.Dir(dir)
	if isTree(t) {
		return t
	}
	return ""
}

// isTree reports whether dir is a payload tree: it holds studio-run.sh, or
// (a Windows tree) manifest.json and the Go server under app/bin.
func isTree(dir string) bool {
	if fileExists(filepath.Join(dir, "studio-run.sh")) {
		return true
	}
	if !fileExists(filepath.Join(dir, "manifest.json")) {
		return false
	}
	return fileExists(filepath.Join(dir, "app", "bin", binName(runtime.GOOS, "studio-server")))
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// findAppDir looks for a checkout (server-go/go.mod) beside and above
// the executable, then the working directory.
func findAppDir() string {
	var starts []string
	if exe, err := os.Executable(); err == nil {
		starts = append(starts, filepath.Dir(exe))
	}
	if wd, err := os.Getwd(); err == nil {
		starts = append(starts, wd)
	}
	for _, dir := range starts {
		for d := dir; ; d = filepath.Dir(d) {
			if _, err := os.Stat(filepath.Join(d, "server-go", "go.mod")); err == nil {
				return d
			}
			if filepath.Dir(d) == d {
				break
			}
		}
	}
	return ""
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
