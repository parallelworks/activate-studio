package main

// What the page can ask of the shell. Bound to Wails, so the shell's own
// start page reaches it as window.go.main.Bridge.<Method>(...) returning a
// Promise. The Studio's page is on the proxy's origin, where Wails loads no
// runtime, so the shim (shell/shim.js) speaks Wails' message protocol
// itself and turns
// window.webkit.messageHandlers.studioShell.postMessage({action, ...})
// into these calls, which is the contract web/src/nativeShell.ts expects
// from the macOS window. Wails refuses calls from any other origin
// (BindingsAllowedOrigins in main.go).

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/desktop/wails/reopenplace"
	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

type Bridge struct{ app *App }

// ShellState is what the start page shows: starting, ready (with the
// address to open) or failed (with the server's last lines).
func (b *Bridge) ShellState() ShellState { return b.app.State() }

// Retry starts the server again after it failed.
func (b *Bridge) Retry() { b.app.retry() }

// ToggleMaximise zooms the window, or puts it back: a double click on the
// empty part of the page's top row, where the window has no title bar
// (titleInsetPx).
func (b *Bridge) ToggleMaximise() {
	if b.app.ctx != nil {
		wruntime.WindowToggleMaximise(b.app.ctx)
	}
}

// SetCompactTitle moves the window controls for a classification banner:
// true when one is shown (the controls at a plain title bar's height over
// it), false when not (the controls in the page's 52px top row). It answers
// the row's height and the controls' reach in the new layout, which are 0
// where the window has a title bar of its own (titlebar.go).
func (b *Bridge) SetCompactTitle(compact bool) map[string]int { return b.app.setCompactTitle(compact) }

// SetBarColor paints the window's title bar (titlebar.go).
func (b *Bridge) SetBarColor(color string) error { return b.app.setBarColor(color) }

// Zoom changes the window's page zoom ("in", "out", "reset") or, with "",
// reports it, and answers the level (zoom.go).
func (b *Bridge) Zoom(op string) float64 { return b.app.setZoom(op) }

// OpenLogs opens the folder with the server's log in the file manager.
// (Wails' BrowserOpenURL takes web addresses only.)
func (b *Bridge) OpenLogs() { openFolder(filepath.Join(b.app.cfg.DataDir, "logs")) }

// ChooseFolder opens the system folder chooser at start. It returns the
// folder chosen, or "" when the person cancels (the shim turns "" into
// null, as the macOS window answers). In the self test it returns the test
// folder without opening a dialog, which nobody could click in CI.
func (b *Bridge) ChooseFolder(start, message, prompt string) (string, error) {
	if t := b.app.test; t != nil {
		t.note("chooseFolder", map[string]any{"start": start, "message": message})
		return b.app.cfg.TestFolder, nil
	}
	if strings.HasPrefix(start, "~") {
		if home, err := os.UserHomeDir(); err == nil {
			start = filepath.Join(home, strings.TrimPrefix(start, "~"))
		}
	}
	title := message
	if title == "" {
		title = "Choose a folder."
	}
	// Wails v2 has no field for the button's label (prompt); GTK and
	// Windows show their own "Select Folder".
	defer holdFocus(b.app.cfg.FocusGuard, func(string) {})()
	return wruntime.OpenDirectoryDialog(b.app.ctx, wruntime.OpenDialogOptions{
		DefaultDirectory:     start,
		Title:                title,
		CanCreateDirectories: true,
	})
}

// ChooseFile opens the system file chooser at start, for one program or
// file of any name (a pw built from source is often not called pw). It
// returns the file chosen, or "" when the person cancels. In the self test
// it answers "" without opening a dialog.
func (b *Bridge) ChooseFile(start, message string) (string, error) {
	if t := b.app.test; t != nil {
		t.note("chooseFile", map[string]any{"start": start, "message": message})
		return "", nil
	}
	if strings.HasPrefix(start, "~") {
		if home, err := os.UserHomeDir(); err == nil {
			start = filepath.Join(home, strings.TrimPrefix(start, "~"))
		}
	}
	title := message
	if title == "" {
		title = "Choose a file."
	}
	defer holdFocus(b.app.cfg.FocusGuard, func(string) {})()
	return wruntime.OpenFileDialog(b.app.ctx, wruntime.OpenDialogOptions{
		DefaultDirectory: start,
		Title:            title,
		ShowHiddenFiles:  true,
	})
}

// ChooseUpload asks for a folder and lists the files under it, with an id
// for the page to have each sent by. Nothing when the person cancels.
func (b *Bridge) ChooseUpload(message string) ([]DroppedFile, error) {
	folder, err := b.ChooseFolder("~", message, "")
	if err != nil || folder == "" {
		return nil, err
	}
	return b.app.proxy.dropped.list([]string{folder})
}

// StudioMoved: the server saved another port and is restarting on it.
// The window follows to that port, opening hash there, once it answers.
func (b *Bridge) StudioMoved(port int, hash string) (bool, error) {
	if port < 1024 || port > 65535 {
		return false, errors.New("not a port")
	}
	if hash != "" && !strings.HasPrefix(hash, "#") {
		hash = ""
	}
	b.app.followTo(port, hash)
	return true, nil
}

// Unsaved: the page's file editor holds text not saved (held), or no longer
// does. Windows says so while a sign-out waits for the app (sessionend.go).
func (b *Bridge) Unsaved(held bool) (bool, error) {
	b.app.unsaved.Store(held)
	return true, nil
}

// WindowClose: the page's answer to a close it was told of (closeask.go):
// "close", "asking" while it asks the person, or "stay".
func (b *Bridge) WindowClose(answer string) (bool, error) {
	b.app.closing.answer(answer)
	return true, nil
}

// Relaunch: on macOS the app quits and opens again so an updated copy
// runs. Here the server is a child of the shell, so the shell restarts it
// through the payload's run script, which is the updated copy, and reloads
// the page. The window itself keeps running the shell it started with until
// it is next opened. place and by are where the page was and who for: a
// window that opens again as a new program opens there (package reopenplace).
func (b *Bridge) Relaunch(place, by string) (bool, error) {
	b.app.relaunch(reopenplace.Place{Place: place, By: by})
	return true, nil
}

// KeepPlace: where the page is now and who for, as it moves; the page on
// Windows says it, where an update reopens the window with no word from the
// page. Held in memory only, until the window quits for an update
// (reopenplace.BeforeSwap). "" clears it.
func (b *Bridge) KeepPlace(place, by string) (bool, error) {
	return b.app.pagePlace.Set(reopenplace.Place{Place: place, By: by}), nil
}

// OpenExternal opens a page outside the Studio in the default browser.
func (b *Bridge) OpenExternal(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "mailto") {
		return errors.New("not a web address")
	}
	if b.app.test != nil {
		b.app.test.note("openExternal", raw)
		return nil
	}
	// Under WSL the page opens in a Windows browser (wslopen_unix.go).
	if !openInWindows(u.String(), true) {
		wruntime.BrowserOpenURL(b.app.ctx, u.String())
	}
	return nil
}

// SaveDownload writes a file the page made (a blob: or data: link with a
// download attribute, as Export CSV makes) to the Downloads folder, under a
// name not taken yet, and returns its path.
func (b *Bridge) SaveDownload(name, dataBase64 string) (string, error) {
	data, err := base64.StdEncoding.DecodeString(dataBase64)
	if err != nil {
		return "", err
	}
	path, err := saveInDownloads(name, data)
	if err == nil {
		revealDownload(path)
	}
	if err == nil && b.app.test != nil {
		b.app.test.note("saveDownload", path)
	}
	return path, err
}

// SaveURL downloads a path on the Studio's server (a same-origin link
// with a download attribute) to the Downloads folder.
func (b *Bridge) SaveURL(path, name string) (string, error) {
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return "", errors.New("not a path on the Studio")
	}
	// The Studio answers within minutes; a folder's zip is made as it is
	// sent, so the whole transfer may take far longer.
	client := &http.Client{Timeout: 2 * time.Hour, Transport: &http.Transport{ResponseHeaderTimeout: 5 * time.Minute}}
	res, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d%s", b.app.sup.Port(), path))
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the Studio answered %s", res.Status)
	}
	if name == "" {
		name = filepath.Base(path)
	}
	dest, err := uniqueDownloadPath(name)
	if err != nil {
		return "", err
	}
	f, err := os.Create(dest)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := f.ReadFrom(res.Body); err != nil {
		return "", err
	}
	revealDownload(dest)
	return dest, nil
}

// TestHello, TestReport and TestLog are the self test's (selftest.go);
// outside test mode they refuse.
func (b *Bridge) TestHello(info map[string]any) (map[string]any, error) {
	if b.app.test == nil {
		return nil, errors.New("not in test mode")
	}
	return b.app.test.hello(info), nil
}

func (b *Bridge) TestReport(phase string, data map[string]any) error {
	if b.app.test == nil {
		return errors.New("not in test mode")
	}
	b.app.test.report(phase, data)
	return nil
}

func (b *Bridge) TestLog(msg string) {
	if b.app.test != nil {
		b.app.test.logf("page: %s", msg)
	}
}

func saveInDownloads(name string, data []byte) (string, error) {
	dest, err := uniqueDownloadPath(name)
	if err != nil {
		return "", err
	}
	return dest, os.WriteFile(dest, data, 0o644)
}

// uniqueDownloadPath is name in the Downloads folder, numbered as the
// macOS window numbers it ("report 2.csv") when the name is taken.
func uniqueDownloadPath(name string) (string, error) {
	dir := downloadsDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	if name == "" || name == "." || name == "/" {
		name = "download"
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	dest := filepath.Join(dir, name)
	for n := 2; ; n++ {
		if _, err := os.Stat(dest); errors.Is(err, os.ErrNotExist) {
			return dest, nil
		}
		dest = filepath.Join(dir, fmt.Sprintf("%s %d%s", base, n, ext))
	}
}
