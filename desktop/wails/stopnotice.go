package main

// What a person sees while a stop takes longer than a moment. A launch
// waiting for the last window's shell to end (instance.go, waitClosing; and
// the launch a Reopen starts, waitForPID) shows a small window after
// noticeAfter. A Restart or Reopen asked for in the window shows the
// shell's start page with the same words (App.whileStopping). The words
// come from the server's stage (stopstage.go): the waits it names, never
// a file's name, a chat's title or a path.

import (
	"os"
	"strings"
	"time"
)

// noticeAfter is how long a stop may take before it is shown.
var noticeAfter = 3 * time.Second

// What the stop is part of, for its first line.
const (
	stopClosing  = "closing"
	stopRestart  = "restart"
	stopReopen   = "reopen"
	noticeHeader = "ACTIVATE Studio"
)

// stopWords is what is shown for a stop of kind: a first line, then what it
// waits for, from the stage s where ok.
func stopWords(kind string, s serverStage, ok bool) string {
	first := "ACTIVATE Studio is still closing its last window."
	switch kind {
	case stopRestart:
		first = "ACTIVATE Studio is restarting."
	case stopReopen:
		first = "ACTIVATE Studio is reopening."
	}
	switch {
	case ok && len(s.Left) > 0:
		return first + "\n\nWaiting for " + strings.Join(s.Left, ", ") + "."
	case ok || kind != stopClosing:
		return first + "\n\nWaiting for the server to stop."
	}
	return first + "\n\nWaiting for the last window to close."
}

// noticeWindow is the small window: open makes it, not yet shown, and
// reports whether it could (false where there is no display); show puts it
// on the screen without taking the focus; pump handles its events; close
// takes it away.
type noticeWindow interface {
	open(title, text string) bool
	show()
	set(text string)
	pump()
	close()
}

// stopNotice is the small window of one wait.
type stopNotice struct {
	win    noticeWindow
	start  time.Time
	opened bool
	shown  bool
	text   string
	// words is what the window says now.
	words func() string
}

func newStopNotice(win noticeWindow, words func() string) *stopNotice {
	return &stopNotice{win: win, start: time.Now(), words: words}
}

// update opens the window once the wait has taken noticeAfter, and keeps
// its words up to date. gone is asked once the window is made and before it
// is shown: a wait that ended meanwhile closes it before it is drawn. It
// reports whether gone said so.
func (n *stopNotice) update(gone func() bool) bool {
	if n == nil || n.win == nil || time.Since(n.start) < noticeAfter {
		return false
	}
	text := n.words()
	if !n.opened {
		n.opened = true
		if !n.win.open(noticeHeader, text) {
			n.win = nil
			return false
		}
		n.text = text
		if gone() {
			n.close()
			return true
		}
		n.win.show()
		n.shown = true
		return false
	}
	if text != n.text {
		n.text = text
		n.win.set(text)
	}
	return false
}

// wait passes d, handling the window's events meanwhile.
func (n *stopNotice) wait(d time.Duration) {
	if n == nil || n.win == nil || !n.opened {
		time.Sleep(d)
		return
	}
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		n.win.pump()
	}
}

// close takes the window away, if it was made.
func (n *stopNotice) close() {
	if n != nil && n.win != nil && n.opened {
		n.win.close()
		n.win = nil
	}
}

// gdkBackendAsWails applies the rule Wails applies before its own GTK start
// (frontend.go, NewFrontend): X11 unless GDK_BACKEND is set or the session
// says otherwise. The small window starts GTK before Wails does, and GTK
// keeps the display it opened first. The terminal Open in a terminal gives
// takes startEnviron, read before this.
func gdkBackendAsWails() {
	if os.Getenv("GDK_BACKEND") != "" {
		return
	}
	switch os.Getenv("XDG_SESSION_TYPE") {
	case "", "unspecified", "x11":
		os.Setenv("GDK_BACKEND", "x11")
	}
}
