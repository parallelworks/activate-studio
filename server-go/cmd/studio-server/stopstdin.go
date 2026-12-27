package main

// The stop signal of the Windows desktop shell, which has no TERM to send a
// server that has no console window: it gives the server a pipe as stdin and
// STUDIO_STOP_ON_STDIN=1, and closing its end of the pipe is the stop. The
// pipe also closes when the shell dies, however it dies. The server then
// stops as it does on SIGTERM: the same Drain, stage and limits.
//
// Only with the variable, and only where stdin is a pipe: a server started by
// hand, whose stdin is a terminal, NUL, or closed, never stops because its
// stdin ends.

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
)

// stopOnStdinEnv is the variable the desktop shell sets (proc_windows.go).
const stopOnStdinEnv = "STUDIO_STOP_ON_STDIN"

// errStdinClosed is the stop's cause when stdin ended.
var errStdinClosed = errors.New("the shell closed the server's stdin")

// takeStopOnStdin reads the variable and takes it out of this process's
// environment, so nothing the server starts (a Studio server started from one
// of its terminals, or by piko) stops when its own stdin ends.
func takeStopOnStdin() bool {
	on := os.Getenv(stopOnStdinEnv) == "1"
	os.Unsetenv(stopOnStdinEnv)
	return on
}

// stdinIsPipe: in is a pipe, the only stdin the stop is read from.
func stdinIsPipe(in *os.File) bool {
	fi, err := in.Stat()
	return err == nil && fi.Mode()&os.ModeNamedPipe != 0
}

// watchStdin reads in to its end and then stops the server with
// errStdinClosed. Nothing is written to the pipe; its end is the message.
func watchStdin(in io.Reader, stop context.CancelCauseFunc, log *slog.Logger) {
	go func() {
		_, _ = io.Copy(io.Discard, in)
		log.Info("stopping: " + errStdinClosed.Error())
		stop(errStdinClosed)
	}()
}
