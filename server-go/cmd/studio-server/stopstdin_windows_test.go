package main

import (
	"log/slog"
	"testing"

	"golang.org/x/sys/windows"
)

// The server given the shell's pipe is the last of the app's programs
// Windows ends at sign-out (the shell's background server asks to be first),
// and Windows does not wait on it with a retry dialog by then.
func TestTheServerIsEndedLastAtSignOut(t *testing.T) {
	shutDownLast(slog.Default())
	var level, flags uint32
	if err := windows.GetProcessShutdownParameters(&level, &flags); err != nil {
		t.Fatal(err)
	}
	if level != shutdownLevelServer || level >= 0x280 || flags&windows.SHUTDOWN_NORETRY == 0 {
		t.Fatalf("level %#x flags %#x", level, flags)
	}
}
