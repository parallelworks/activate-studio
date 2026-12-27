//go:build !windows

package main

// Only Windows asks programs whether its session may end, and tells them it
// does (sessionend_windows.go). Elsewhere the session's end is a signal to
// the server, which the shell's guard and the system handle.

type sessionEnd struct {
	reason func() string
	end    func()
	log    func(string)
}

type sessionWatch struct{}

func watchSessionEnd(sessionEnd) (*sessionWatch, error) { return nil, nil }
func (w *sessionWatch) close()                          {}
func shutDownFirst() error                              { return nil }
