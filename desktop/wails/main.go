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
//	STUDIO_TREE            the payload tree (studio-run.sh, node/, app/); default: the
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
//	                       default ACTIVATE Studio in the Documents folder
//	STUDIO_APP_DIR         without a tree: the Studio checkout (server/dist/main.js, web/dist)
//	STUDIO_NODE            without a tree: the node binary; default: node on PATH
//	STUDIO_SHELL_TEST=1    the install check (selftest.go)
//	STUDIO_GO_SERVER=1     run the Go front server (studio-server, Node behind it) in
//	                       place of Node, from app/bin in the tree or server-go/bin in a
//	                       checkout, or STUDIO_GO_SERVER_BIN; the Go semantic map
//	                       beside it is used for STUDIO_SEMANTIC_MAP_BIN. On by default
//	                       for a Go release (the tree's manifest.json says "server":
//	                       "go"), off otherwise; STUDIO_GO_SERVER=0 turns it off where
//	                       the tree still has a Node.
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
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/desktop/wails/reopenplace"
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

// windowMaxSize is the most the window may grow to: no limit (0 x 0) but on
// Linux. There Wails takes 0 as the size of the monitor the window opened on
// (SetMinMaxSize in its window.c), so a window opened on a laptop's screen
// could not be maximized past it on a larger monitor plugged in later, or
// moved to. A size past any screen leaves maximizing to the window manager,
// which fills the screen the window is on.
func windowMaxSize(goos string) (w, h int) {
	if goos == "linux" {
		return 16384, 16384
	}
	return 0, 0
}

// programName is the Linux windows' name and class (WM_CLASS
// activate-studio, Activate-studio), which the desktop entry's
// StartupWMClass names; the small window sets it too (closing_linux.go).
const programName = "activate-studio"

// version is set at build time (-ldflags "-X main.version=...").
var version = "dev"

func main() {
	// Before Wails or GTK change it: the environment Open in a terminal
	// gives the terminal (pikoterminal.go).
	startEnviron = os.Environ()
	// Linux: the server's guard (pdeathsig_linux.go) is this executable.
	if maybeRunGuard() {
		return
	}
	// Started again by a window that is closing (reopen.go): let it end first.
	if v := os.Getenv("STUDIO_WAIT_PID"); v != "" {
		data := os.Getenv("STUDIO_WAIT_DATA")
		os.Unsetenv("STUDIO_WAIT_PID")
		os.Unsetenv("STUDIO_WAIT_DATA")
		waitForPID(v, data)
	}
	// macOS: the launcher's flags (--install, --stop, --uninstall, --help)
	// and piko.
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
	// The first window takes the place a reopened one left, used or not.
	app.place = reopenplace.Take(cfg.DataDir)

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
		// No ZoomFactor: nativeWindow gives the zoom the last launch ended
		// with (zoom_windows.go). Ctrl and the wheel do not zoom on their
		// own: the shell holds the level.
	}
	// Windows: the caption in the page's color and the window maximized if
	// it was closed so (window_windows.go).
	startState := app.startWindows(winOpts)
	maxW, maxH := windowMaxSize(runtime.GOOS)

	err = wails.Run(&options.App{
		Title:            windowTitle,
		Width:            windowWidth,
		Height:           windowHeight,
		MinWidth:         windowMinW,
		MinHeight:        windowMinH,
		MaxWidth:         maxW,
		MaxHeight:        maxH,
		WindowStartState: startState,
		AssetServer: &assetserver.Options{
			Handler: app.proxy.AssetHandler(),
		},
		OnStartup:  app.startup,
		OnShutdown: app.shutdown,
		// Windows: the window's place, kept for the next launch. Linux: a
		// person's close asks the page first where a program runs in a
		// terminal (closeask.go). nil on macOS, where Wails then quits at
		// once rather than after it.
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
			ProgramName:      programName,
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
		cfg.Node = nodeInTree(tree)
	} else {
		cfg.AppDir = os.Getenv("STUDIO_APP_DIR")
		if cfg.AppDir == "" {
			cfg.AppDir = findAppDir()
		}
		if cfg.AppDir == "" {
			return cfg, fmt.Errorf("the Studio was not found: set STUDIO_TREE to the folder holding studio-run.sh, or STUDIO_APP_DIR to the folder holding server/dist/main.js")
		}
		cfg.Node = envOr("STUDIO_NODE", "node")
		if p, err := exec.LookPath(cfg.Node); err == nil {
			cfg.Node = p
		}
	}
	if cfg.Tree != "" && cfg.RunScript == "" {
		if cfg.GoServer, cfg.SemanticMap = payloadServer(runtime.GOOS, os.Getenv, cfg.Tree); cfg.GoServer == "" {
			return cfg, fmt.Errorf("%s has no Go server (%s)", cfg.Tree, filepath.Join("app", "bin", "studio-server.exe"))
		}
		if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
			return cfg, err
		}
		return cfg, nil
	}
	cfg.GoServer, cfg.SemanticMap = goServerPaths(os.Getenv, cfg.Tree, cfg.AppDir)
	if os.Getenv("STUDIO_GO_SERVER") == "1" && cfg.GoServer == "" {
		fmt.Fprintln(os.Stderr, "STUDIO_GO_SERVER=1, but studio-server was not found; starting Node")
	}
	if cfg.Tree != "" && cfg.GoServer == "" {
		if _, noNode := treeServer(cfg.Tree); noNode {
			return cfg, fmt.Errorf("%s has no Node and no Go server (app/bin/studio-server)", cfg.Tree)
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

// nodeInTree is the tree's node binary, when it has a real one (a Go-only
// payload has node/PLACEHOLDER instead).
func nodeInTree(tree string) string {
	if fileExists(filepath.Join(tree, "node", "PLACEHOLDER")) {
		return ""
	}
	for _, p := range []string{
		filepath.Join(tree, "node", "bin", "node"),
		filepath.Join(tree, "node", "node.exe"),
	} {
		if fileExists(p) {
			return p
		}
	}
	return ""
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// findAppDir looks for server/dist/main.js beside and above the
// executable, then the working directory.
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
			if _, err := os.Stat(filepath.Join(d, "server", "dist", "main.js")); err == nil {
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
