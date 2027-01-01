package main

import (
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"sort"

	"github.com/parallelworks/activate-studio/server-go/internal/memlimit"
	"github.com/parallelworks/activate-studio/server-go/internal/netx"
)

// A subcommand runs the binary as a helper process in place of the server:
// `studio-server <name> args...`. Work that loads native code or can crash
// (extraction, the ONNX embedder) runs this way as a child of the server, so a
// failure there cannot take the server down. Each subcommand registers itself
// from its own file (sub_<name>.go) in an init function, so adding one never
// touches main.go.
type subcommand struct {
	// Run gets the arguments after the name and returns the exit code.
	Run     func(args []string, stdin io.Reader, stdout, stderr io.Writer) int
	Summary string
	// Net is set where it calls a model endpoint, which then trusts the
	// certificates the server does (netx.Setup): a gateway that chat
	// reaches is reached from here too.
	Net bool
}

var subcommands = map[string]subcommand{}

func registerSubcommand(name string, c subcommand) {
	if _, dup := subcommands[name]; dup {
		panic("studio-server: subcommand registered twice: " + name)
	}
	subcommands[name] = c
}

// dispatchSubcommand runs os.Args[1] as a subcommand when one is registered
// under that name, and reports whether it did.
func dispatchSubcommand() (int, bool) {
	if len(os.Args) < 2 {
		return 0, false
	}
	if os.Args[1] == "help-subcommands" {
		names := make([]string, 0, len(subcommands))
		for n := range subcommands {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			fmt.Fprintf(os.Stdout, "%s\t%s\n", n, subcommands[n].Summary)
		}
		return 0, true
	}
	c, ok := subcommands[os.Args[1]]
	if !ok {
		return 0, false
	}
	// A program the server started collects garbage before its share of
	// the Studio's memory limit (internal/memlimit) runs out.
	if l := memlimit.Tool(); l > 0 {
		debug.SetMemoryLimit(int64(l / 10 * 8))
	}
	if c.Net {
		netx.Setup()
	}
	return c.Run(os.Args[2:], os.Stdin, os.Stdout, os.Stderr), true
}
