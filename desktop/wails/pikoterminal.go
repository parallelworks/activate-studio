package main

// Open in a terminal, in Continue in a terminal: piko opened on one of the
// Studio's chats in this computer's own terminal program, by the Studio's
// launcher (activate-studio piko -r ID; the Mac app's command). The page
// gives only the chat's id. The program, the launcher and the environment
// are the window's own: the launcher is this window's (STUDIO_LAUNCHER on
// Linux, the app's own executable on the Mac), and the environment is the
// one the window started with, without what the launcher added for it
// (pikoterm.Env). The launcher's piko refuses a Studio people sign in to,
// an account that does not own the Studio's data, and a chat that is not
// on this computer; opened from here, its refusal waits for Enter.

import (
	"errors"
	"time"

	"github.com/parallelworks/activate-studio/desktop/wails/pikoterm"
)

// startEnviron is the environment this process started with, before Wails
// or GTK changed it (main sets it first).
var startEnviron []string

var pikoPresses pikoterm.OnePerSecond

// TerminalProgram is the terminal program Open in a terminal would use, ""
// where there is none (and the page hides the button).
func (b *Bridge) TerminalProgram() string {
	name, _, _ := findTerminal()
	return name
}

// OpenPikoTerminal opens piko on chat id in this computer's terminal. More
// than one press in a second opens one terminal.
func (b *Bridge) OpenPikoTerminal(id string) error {
	if !pikoterm.ChatID.MatchString(id) {
		return errors.New("not the id of a piko chat")
	}
	if !pikoPresses.Allow(time.Now()) {
		return nil
	}
	if b.app.test != nil {
		b.app.test.note("openPikoTerminal", id)
		return nil
	}
	return openPikoTerminal(id)
}
