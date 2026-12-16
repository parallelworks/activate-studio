//go:build darwin

package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestNotInstalled(t *testing.T) {
	for bundle, want := range map[string]bool{
		"/Volumes/ACTIVATE Studio/ACTIVATE Studio.app":                              true,
		"/private/var/folders/x1/abc/T/AppTranslocation/4F2A/d/ACTIVATE Studio.app": true,
		"/Users/someone/Applications/ACTIVATE Studio.app":                           false,
		"/Applications/ACTIVATE Studio.app":                                         false,
		"/Users/someone/Downloads/ACTIVATE Studio.app":                              false,
		"/Users/someone/Volumes/ACTIVATE Studio.app":                                false,
	} {
		if got := notInstalled(bundle); got != want {
			t.Errorf("notInstalled(%q) = %v, want %v", bundle, got, want)
		}
	}
}

// studioBundle is an ACTIVATE Studio.app in dir holding the real launcher
// and build-info.json at version v.
func studioBundle(t *testing.T, dir, v string) string {
	t.Helper()
	app := filepath.Join(dir, "ACTIVATE Studio.app")
	launcher, err := os.ReadFile(filepath.Join("..", "..", "deploy", "mac", "launcher.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for name, f := range map[string]struct {
		body string
		mode os.FileMode
	}{
		"Contents/MacOS/ACTIVATE Studio":         {"#!/bin/sh\n", 0o755},
		"Contents/Resources/launcher.sh":         {string(launcher), 0o755},
		"Contents/Resources/app/build-info.json": {`{"version": "` + v + `"}`, 0o644},
	} {
		p := filepath.Join(app, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(f.body), f.mode); err != nil {
			t.Fatal(err)
		}
	}
	return app
}

type offerRecord struct {
	asked, messages, opened []string
	states                  []ShellState
	quit                    bool
}

// testOffer is the window's offer for bundle, with each dialog answered by
// answers in turn and the open and quit recorded.
func testOffer(bundle string, answers ...bool) (installOffer, *offerRecord) {
	r := &offerRecord{}
	a := &App{cfg: Config{Bundle: bundle, Launcher: filepath.Join(bundle, "Contents", "Resources", "launcher.sh")}}
	o := a.newInstallOffer()
	o.ask = func(title, message, _ string) bool {
		r.asked = append(r.asked, title)
		r.messages = append(r.messages, message)
		yes := answers[0]
		answers = answers[1:]
		return yes
	}
	o.open = func(app string) error { r.opened = append(r.opened, app); return nil }
	o.show = func(s ShellState) { r.states = append(r.states, s) }
	o.quit = func() { r.quit = true }
	return o, r
}

func TestInstallOfferInstallsAndOpensTheCopy(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	o, r := testOffer(studioBundle(t, t.TempDir(), "v1.218"), true)
	o.run()

	dir := filepath.Join(home, "Applications")
	dest := filepath.Join(dir, "ACTIVATE Studio.app")
	if v := appVersion(filepath.Join(dest, "Contents", "Resources", "app")); v != "v1.218" {
		t.Fatalf("installed copy's version %q, want v1.218; states %+v", v, r.states)
	}
	if want := []string{"Install ACTIVATE Studio?"}; !reflect.DeepEqual(r.asked, want) {
		t.Errorf("asked %q, want %q", r.asked, want)
	}
	if !strings.Contains(r.messages[0], "("+dir+")") {
		t.Errorf("the Install dialog does not name %s: %q", dir, r.messages[0])
	}
	if want := []string{dest}; !reflect.DeepEqual(r.opened, want) {
		t.Errorf("opened %q, want %q", r.opened, want)
	}
	if !r.quit {
		t.Error("the copy on the image did not quit")
	}
	if last := r.states[len(r.states)-1]; last.Message != "Installing ACTIVATE Studio in "+dir+"…" {
		t.Errorf("last state %+v", last)
	}
}

func TestInstallOfferAsksBeforeReplacingAndCancelKeepsTheCopy(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, "Applications")
	dest := studioBundle(t, dir, "v1.217")
	o, r := testOffer(studioBundle(t, t.TempDir(), "v1.218"), true, false)
	o.run()

	if want := []string{"Install ACTIVATE Studio?", "Replace the copy in " + dir + "?"}; !reflect.DeepEqual(r.asked, want) {
		t.Fatalf("asked %q, want %q", r.asked, want)
	}
	if m := r.messages[1]; !strings.Contains(m, "installed there (version v1.217). Replace it with version v1.218?") {
		t.Errorf("the Replace dialog does not name both versions: %q", m)
	}
	if v := appVersion(filepath.Join(dest, "Contents", "Resources", "app")); v != "v1.217" {
		t.Errorf("Cancel replaced the installed copy (now %q)", v)
	}
	if len(r.opened) != 0 || !r.quit {
		t.Errorf("Cancel: opened %q, quit %v; want nothing opened and a quit", r.opened, r.quit)
	}
}

func TestInstallOfferShowsWhyTheInstallFailed(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, "Applications")
	if err := os.Mkdir(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	o, r := testOffer(studioBundle(t, t.TempDir(), "v1.218"), true)
	o.run()

	last := r.states[len(r.states)-1]
	if last.Phase != "failed" || !strings.HasPrefix(last.Message, "ACTIVATE Studio could not be installed.\n\n") ||
		!strings.Contains(last.Message, "is not writable for you") {
		t.Errorf("last state %+v, want the launcher's reason on the failure page", last)
	}
	if len(r.opened) != 0 || r.quit {
		t.Errorf("after a failed install: opened %q, quit %v; want the window left on its failure page", r.opened, r.quit)
	}
}
