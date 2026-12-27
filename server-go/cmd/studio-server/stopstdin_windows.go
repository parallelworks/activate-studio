package main

import (
	"log/slog"

	"golang.org/x/sys/windows"
)

// shutDownLast puts this server last among the user's programs when Windows
// ends them at sign-out or shutdown (SetProcessShutdownParameters: higher
// levels first, 0x100 the lowest an application may take). The shell that
// owns the server is asked first and stops it by its pipe; this order keeps
// Windows from ending the server while that stop runs.
func shutDownLast(log *slog.Logger) {
	if err := windows.SetProcessShutdownParameters(shutdownLevelServer, windows.SHUTDOWN_NORETRY); err != nil {
		log.Warn("the server's place in the sign-out order could not be set: " + err.Error())
	}
}

const shutdownLevelServer = 0x100
