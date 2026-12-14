//go:build !windows

package main

import (
	"net/http"
	"os"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/pwstand"
)

// bed runs the multi-user bed's commands (testdata/multiuser-bed), which
// are for Linux hosts only; it says whether args was one.
func bed(args []string) bool {
	switch {
	case len(args) >= 1 && args[0] == "code-daemon":
		exitOn(pwstand.RunDaemon(os.Getenv))
	case os.Getenv("PWSTAND_MACHINE") == "1":
		os.Exit(pwstand.NewMachine().Run(args))
	case len(args) == 3 && args[0] == "platform":
		srv := &http.Server{Addr: args[1], Handler: &pwstand.Platform{Config: args[2]}, ReadHeaderTimeout: 10 * time.Second}
		exitOn(srv.ListenAndServe())
	case len(args) == 6 && args[0] == "session-proxy":
		srv := &http.Server{Addr: args[1], Handler: &pwstand.SessionProxy{Upstream: args[2], Config: args[3], Priv: args[4], Prefix: args[5], WaitFile: "/run/bed/proxy-wait"}, ReadHeaderTimeout: 10 * time.Second}
		exitOn(srv.ListenAndServe())
	default:
		return false
	}
	return true
}
