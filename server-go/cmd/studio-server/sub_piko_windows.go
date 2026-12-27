package main

// `studio-server piko` on Windows: not built yet. It would need the endpoint
// daemon, which Windows does not run (pwcode.EndpointsOn), and a command
// that starts pw in the console in place of itself, as sub_piko_unix.go does
// with exec.

import (
	"fmt"
	"io"
)

func init() {
	registerSubcommand("piko", subcommand{Summary: "piko in this terminal on the Studio's chats (not on Windows yet)", Run: func(_ []string, _ io.Reader, _, stderr io.Writer) int {
		fmt.Fprintln(stderr, "activate-studio piko is not on Windows yet.")
		return 1
	}})
}
