//go:build darwin

package main

// The offer to install, as the Swift window made it (StudioShell.swift,
// offerInstall): opened from its disk image, or from the read-only copy
// macOS runs a download from (App Translocation), the app asks to install
// itself in ~/Applications, asking again before it replaces a copy there,
// then runs `launcher.sh --install`, opens the installed copy and quits.
// Cancel quits. Under the window the launcher only prints how to install
// (STUDIO_NO_BROWSER=1), so the window has to ask.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// notInstalled is launcher.sh's not_installed.
func notInstalled(bundle string) bool {
	return strings.HasPrefix(bundle, "/Volumes/") || strings.Contains(bundle, "/AppTranslocation/")
}

// offerInstall starts the offer when this copy is not installed yet, and
// reports whether it did.
func (a *App) offerInstall() bool {
	if a.cfg.Bundle == "" || !notInstalled(a.cfg.Bundle) {
		return false
	}
	go a.newInstallOffer().run()
	return true
}

type installOffer struct {
	bundle, home string
	ask          func(title, message, yes string) bool
	install      func(dir string) (string, error)
	open         func(app string) error
	show         func(ShellState)
	quit         func()
}

func (a *App) newInstallOffer() installOffer {
	home, _ := os.UserHomeDir()
	return installOffer{
		bundle: a.cfg.Bundle,
		home:   home,
		ask: func(title, message, yes string) bool {
			b, _ := wruntime.MessageDialog(a.ctx, wruntime.MessageDialogOptions{
				Type: wruntime.QuestionDialog, Title: title, Message: message,
				Buttons: []string{yes, "Cancel"}, DefaultButton: yes, CancelButton: "Cancel",
			})
			return b == yes
		},
		install: func(dir string) (string, error) { return a.runLauncher("--install", dir) },
		open: func(app string) error {
			// The installed copy would find this one holding the data
			// folder's lock, show this window and exit.
			a.inst.Release()
			return exec.Command("/usr/bin/open", "-n", app).Run()
		},
		show: a.setState,
		quit: func() { wruntime.Quit(a.ctx) },
	}
}

func (o installOffer) run() {
	dir := filepath.Join(o.home, "Applications")
	dest := filepath.Join(dir, filepath.Base(o.bundle))
	o.show(ShellState{Phase: "starting", Message: "ACTIVATE Studio is not installed yet."})
	if !o.ask("Install ACTIVATE Studio?", "It runs from its disk image or the folder it was downloaded to. Install puts it in the "+
		"Applications folder in your home folder ("+dir+"), with no administrator rights needed, and opens it from there. "+
		"It updates itself there.", "Install") {
		o.quit()
		return
	}
	if _, err := os.Stat(dest); err == nil {
		there, mine := "", "this copy"
		if v := appVersion(filepath.Join(dest, "Contents", "Resources", "app")); v != "" {
			there = " (version " + v + ")"
		}
		if v := appVersion(filepath.Join(o.bundle, "Contents", "Resources", "app")); v != "" {
			mine = "version " + v
		}
		if !o.ask("Replace the copy in "+dir+"?", "ACTIVATE Studio is already installed there"+there+". Replace it with "+mine+
			"? Your index, settings and libraries stay as they are, in ~/Library/Application Support/ACTIVATE Studio.", "Replace") {
			o.quit()
			return
		}
	}
	o.show(ShellState{Phase: "starting", Message: "Installing ACTIVATE Studio in " + dir + "…"})
	if out, err := o.install(dir); err != nil {
		msg := "ACTIVATE Studio could not be installed."
		if out = lastLines(out, 6); out != "" {
			msg += "\n\n" + out
		}
		o.show(ShellState{Phase: "failed", Message: msg})
		return
	}
	if err := o.open(dest); err != nil {
		o.show(ShellState{Phase: "failed", Message: "Installed in " + dest + ", but it did not open: " + err.Error()})
		return
	}
	o.quit()
}
