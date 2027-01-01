package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/desktop/wails/reopenplace"
)

// The start page opens the Studio where the window that reopened this one
// was, the first time it is ready, and at its plain address after that.
func TestTheStartPageOpensTheReopenedPlaceOnce(t *testing.T) {
	a := &App{cfg: Config{DataDir: t.TempDir()}}
	a.place = reopenplace.Place{Place: "#chat=abc", By: "ada"}
	a.setState(ShellState{Phase: "starting"})
	if u := a.State().StudioURL; strings.Contains(u, "#") {
		t.Errorf("before it is ready: %q", u)
	}
	a.setState(ShellState{Phase: "ready"})
	if u := a.State().StudioURL; !strings.HasSuffix(u, "/#reopen=%23chat%3Dabc&by=ada") {
		t.Errorf("first: %q", u)
	}
	if u := a.State().StudioURL; strings.Contains(u, "#") {
		t.Errorf("after: %q", u)
	}
}

// A Reopen that only restarts the server, or whose new window cannot be
// started, keeps no place: the page reloads with its own, and no later
// start opens an old one.
func TestAReopenThatDoesNotReopenKeepsNoPlace(t *testing.T) {
	dir := t.TempDir()
	a := &App{cfg: Config{DataDir: dir}}
	place := reopenplace.Place{Place: "#chat=abc"}
	if a.reopenAt(place) {
		t.Fatal("reopened with nothing to reopen")
	}
	// The whole app was replaced, but no launcher is there to start.
	os.MkdirAll(filepath.Join(dir, "updates"), 0o755)
	os.WriteFile(filepath.Join(dir, "updates", "relaunch.json"), []byte("{}"), 0o644)
	a.cfg.Tree = filepath.Join(dir, "no-tree")
	if a.reopenAt(place) {
		t.Fatal("reopened without a launcher")
	}
	if got := reopenplace.Take(dir); got != (reopenplace.Place{}) {
		t.Errorf("kept %+v", got)
	}
}
