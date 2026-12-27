package updates

import (
	"errors"
	"time"
)

// On Windows the app is replaced once the server has exited for it and the
// window has quit, which ends the page in the window with whatever text
// it held not saved. So the page in the app's window says, while it holds
// text not saved, that it does (PUT /api/updates/held, renewed, and DELETE
// once it is saved or discarded), and an install, a picked version, a roll
// back and an automatic install alike wait before swapIn, which takes the
// snapshot, starts the helper and leads to the exit. A page in a browser
// keeps its text through the restart and is not asked.
//
// The wait has no end while the page holds text, as Reopen on macOS and
// Linux waits for Save or Discard; the old version runs meanwhile. A page
// that is gone stops holding once its lease (Timings.Held) runs out.

// holdsForText: the systems whose install waits; Windows alone, where the
// window quits for the install (a test widens it to follow Roll back).
var holdsForText = func(flavor string) bool { return flavor == "windows" }

// wallNow is the time by the wall clock, which goes on while the computer
// sleeps (a test moves it).
var wallNow = func() time.Time { return time.Now().Round(0) }

// heldLate is how much later than asked a look of the wait may come before
// it is taken for a computer that slept.
const heldLate = 30 * time.Second

// Hold records what the app window's page says: it holds text not saved
// (renewing its lease), or no longer does.
func (u *Updater) Hold(on bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if on {
		u.heldAt = time.Now()
	} else {
		u.heldAt = time.Time{}
	}
}

// waitUnheld: on Windows, waits while the app window's page holds text not
// saved. A look that comes much later than asked (the computer slept) gives
// the lease one more full length, so a computer waking does not install
// before the page has had a chance to renew it. An error where the server
// stops meanwhile.
func (u *Updater) waitUnheld() error {
	if k := u.kit(); k == nil || !holdsForText(k.flavor) {
		return nil
	}
	lease, poll := u.o.Timings.Held, u.o.Timings.HeldPoll
	defer func() {
		u.mu.Lock()
		u.heldWait = false
		u.mu.Unlock()
	}()
	for {
		u.mu.Lock()
		if u.heldAt.IsZero() || time.Since(u.heldAt) > lease {
			u.heldAt = time.Time{}
			u.mu.Unlock()
			return nil
		}
		if !u.heldWait {
			u.heldWait = true
			u.st.State = "installing"
			u.st.Progress = nil
			u.log("update: waiting to install until the text not saved in the app's window is saved or discarded")
		}
		u.mu.Unlock()
		asked := wallNow()
		select {
		case <-u.stop:
			return errors.New("the Studio stopped before the update was installed")
		case <-time.After(poll):
		}
		if wallNow().Sub(asked) > poll+heldLate {
			u.mu.Lock()
			if !u.heldAt.IsZero() {
				u.heldAt = time.Now()
			}
			u.mu.Unlock()
		}
	}
}
