package main

// What the app does when Windows ends the session (sign-out, restart, shut
// down): sessionend_windows.go has the window that hears it. Here, what
// Windows is told while it waits, which the tests read on any system.

import (
	"strings"
	"time"
)

// sessionEndLimit is the longest a session's end waits for the server: its
// staged stop (stopStaged), and a moment for the process to go.
var sessionEndLimit = stopStaged + 5*time.Second

// sessionReason is the text Windows shows beside the app while the sign-out
// waits for it (ShutdownBlockReasonCreate): that the page holds text not
// saved, and what the server's stop waits for (its stage at stage). The
// unsaved text does not make the wait longer; the server's limits alone set
// it.
func sessionReason(unsaved bool, stage string) string {
	var parts []string
	if unsaved {
		parts = append(parts, "Text in the file editor is not saved.")
	}
	if s, ok := readStage(stage, time.Time{}); ok && len(s.Left) > 0 {
		parts = append(parts, "Waiting for "+stageWords(s)+".")
	} else {
		parts = append(parts, "Stopping the server.")
	}
	return strings.Join(parts, " ")
}

// watchSessionEnd is the window's part: the server it runs is stopped, or,
// where the background server runs it, the window waits for that to end
// (hostServer.endSession). The background server, first in the order
// Windows ends programs, starts the stop; the window only waits.
func (a *App) watchSessionEnd() {
	_, err := watchSessionEnd(sessionEnd{
		reason: func() string { return sessionReason(a.unsaved.Load(), stageFile(a.cfg.DataDir)) },
		end:    a.endSession,
		log:    func(m string) { shellLog(a.cfg.DataDir, m) },
	})
	if err != nil {
		shellLog(a.cfg.DataDir, "the window that hears a sign-out could not be made: "+err.Error())
	}
}

// endSession: the runner's own end where it has one (the background
// server's, which waits for it; the Supervisor's, which stops it and waits),
// else its stop.
func (a *App) endSession() {
	if r, ok := a.sup.(interface{ endSession() }); ok {
		r.endSession()
		return
	}
	a.sup.Stop()
}
