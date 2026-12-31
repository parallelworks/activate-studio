package main

import (
	"context"
	"sync"
	"time"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// Closing the window on Linux stops the Studio (the server is the window's
// child), and every open terminal on it ends, with whatever runs there. A
// person's close (the window's close button, Alt+F4, the window menu's
// Close) asks the page first: where a program runs in a terminal, the page
// asks in the words its restart buttons use; with only idle shells open, or
// none, it answers at once and the window closes. The quits the shell makes
// itself (a log out's TERM, an update, Reopen now, setup replacing the app)
// never ask (App.quit), and neither does a page that does not answer.
//
// macOS and Windows close as before (window_other.go, window_windows.go).

// closeHeard is how long a close waits for the page's first answer: the
// start page, a page from before, and a page that has hung close the window.
var closeHeard = 2 * time.Second

// closeAgainAfter: a second close sooner than this after the first is the
// same press (a double click on the close button) and does not close.
var closeAgainAfter = time.Second

// The page's answers (Bridge.WindowClose).
const (
	closeNow    = "close"  // close: nothing in use, or the person went on
	closeAsking = "asking" // the page shows its question; wait for the person
	closeStay   = "stay"   // the person keeps the window open
	closeLeave  = "leave"  // the shell quits by itself meanwhile
)

// closeAsk is a close waiting for the page.
type closeAsk struct {
	mu      sync.Mutex
	waiting chan string // the page's answers while a close waits; nil otherwise
	since   time.Time   // when the close that waits began
	leaving bool        // the shell quits by itself: no question
}

// ask tells the page (tell) and waits for its answer; true keeps the window
// open. A second close while the page asks closes it, a second or more
// after the first: the person means it, and a question that cannot be
// answered does not keep the window open.
func (c *closeAsk) ask(tell func()) (keep bool) {
	c.mu.Lock()
	if c.leaving {
		c.mu.Unlock()
		return false
	}
	if c.waiting != nil {
		if time.Since(c.since) < closeAgainAfter {
			c.mu.Unlock()
			return true
		}
		// The first close stops waiting; this one closes the window.
		select {
		case c.waiting <- closeLeave:
		default:
		}
		c.mu.Unlock()
		return false
	}
	answers := make(chan string, 4)
	c.waiting = answers
	c.since = time.Now()
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if c.waiting == answers {
			c.waiting = nil
		}
		c.mu.Unlock()
	}()
	tell()
	heard := time.NewTimer(closeHeard)
	defer heard.Stop()
	limit := heard.C
	for {
		select {
		case <-limit:
			return false
		case a := <-answers:
			switch a {
			case closeAsking:
				// The person decides, however long that takes.
				limit = nil
			case closeStay, closeLeave:
				// closeLeave: the other close, or the shell's own quit, closes
				// the window.
				return true
			default:
				return false
			}
		}
	}
}

// answer is the page's word on the close it was told of; nothing when no
// close waits.
func (c *closeAsk) answer(a string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.waiting == nil {
		return
	}
	select {
	case c.waiting <- a:
	default:
	}
}

// leave: the shell quits by itself from now on, without a question, and a
// close waiting for the page stops waiting.
func (c *closeAsk) leave() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.leaving = true
	if c.waiting != nil {
		select {
		case c.waiting <- closeLeave:
		default:
		}
	}
}

// closeEvent is what the page hears (web/src/terminalsEnd.tsx).
const closeEvent = `window.dispatchEvent(new CustomEvent('studio-shell-close'))`

// askBeforeClose is Wails' OnBeforeClose on Linux, which Wails runs on a
// goroutine of its own, so it may wait for the page; true keeps the window
// open. Only the Studio's page is asked: the start page has no terminals.
func (a *App) askBeforeClose(context.Context) bool {
	a.mu.Lock()
	ready := a.state.Phase == "ready"
	a.mu.Unlock()
	if !ready {
		return false
	}
	return a.closing.ask(func() { a.execJS(closeEvent) })
}

// quit closes the window for the shell's own reasons, without asking.
func (a *App) quit() {
	a.closing.leave()
	wruntime.Quit(a.ctx)
}
