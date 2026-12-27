//go:build unix

package main

// `studio-server piko [-r ID] [piko's arguments]` opens piko in this
// terminal on the Studio's chats: piko's list of the sessions of the daemon
// the Studio starts new chats in, in the Studio's main folder, or with -r
// the chat ID, in the daemon it is in
// (pwcode.Service.Terminal decides which, and starts it as the Studio
// does). The rest of the line goes to piko. It runs pw in place of itself,
// with no shell between. `activate-studio piko` runs it through
// studio-run.sh --piko, in the server's environment, on the Linux app and
// the Mac app.
//
// It only reads the Studio's data: it takes no port and no lock, starts,
// stops or changes no Studio, and writes no setting. What it may write is a
// daemon's, as the Studio would: the folders of the endpoint daemon or the
// Studio's own, where they are not there yet, and the proof that this
// Studio started the endpoint daemon (endpointours.go). On a Studio that
// was never opened it writes nothing.
//
// It is for a Studio of one person, run by them: it refuses on a Studio
// people sign in to, as root or a system account, in a container, and as
// any account but the one that owns the Studio's data.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/state"
)

func init() {
	registerSubcommand("piko", subcommand{Summary: "piko in this terminal on the Studio's chats (activate-studio piko)", Run: runPiko})
}

// pikoExec runs pw in place of this process; tests replace it.
var pikoExec = syscall.Exec

// pikoStartWait bounds the start of a daemon.
const pikoStartWait = 90 * time.Second

func runPiko(args []string, _ io.Reader, _, stderr io.Writer) int {
	id, rest := pikoArgs(args)
	cfg, err := config.Load(nil)
	if err != nil {
		fmt.Fprintln(stderr, err.Error())
		return 1
	}
	if why := pikoWhose(cfg, platform.PikoOff(os.Getenv, cfg.AuthEnabled()), os.Geteuid()); why != "" {
		fmt.Fprintln(stderr, why)
		return 1
	}
	p := platform.New(platform.Options{IndexBase: cfg.IndexBase, KBRoot: cfg.KBRoot,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), AuthEnabled: func() bool { return false }})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	ctx, cancel := context.WithTimeout(ctx, pikoStartWait)
	t, err := pwcode.New(p).Terminal(ctx, id, rest, os.Environ())
	cancel()
	stop()
	if err != nil {
		fmt.Fprintln(stderr, err.Error())
		return 1
	}
	if t.Dir != "" {
		if err := os.Chdir(t.Dir); err != nil {
			fmt.Fprintln(stderr, "piko could not be started in "+t.Dir+": "+err.Error())
			return 1
		}
	}
	err = pikoExec(t.PW, append([]string{t.PW}, t.Args...), t.Env)
	fmt.Fprintln(stderr, "piko could not be started: "+err.Error())
	return 1
}

// pikoArgs is the chat named with -r ID, --resume ID or --resume=ID (-r
// alone is piko's list to pick from), and the rest of the line in its order.
func pikoArgs(args []string) (id string, rest []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-r" || a == "--resume":
			// Alone, piko's list to pick from, as pw code's.
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				id = pwcode.ResumePick
				continue
			}
			id = args[i+1]
			i++
		case strings.HasPrefix(a, "--resume="):
			id = strings.TrimPrefix(a, "--resume=")
		default:
			rest = append(rest, a)
		}
	}
	return id, rest
}

// pikoWhose is why this account may not open the Studio's chats in a
// terminal, "" where it may: the Studio is one person's (off is
// platform.PikoOff's answer, of which an administrator's choice, about
// piko's install, does not count), its data is there, the Studio was opened
// once, and the data is this account's.
func pikoWhose(cfg config.Config, off string, euid int) string {
	if why := off; why != "" && why != platform.PikoOffAdministrator {
		return "piko in a terminal opens the chats of a Studio of one person, run as their own account, and here " + why + "."
	}
	fi, err := os.Stat(cfg.IndexBase)
	if errors.Is(err, fs.ErrNotExist) {
		return "The Studio has not been opened on this account yet: open it once, then try again."
	}
	if err != nil {
		return "The Studio's data cannot be read: " + err.Error()
	}
	if owner, ok := fileOwner(fi); !ok || owner != euid {
		return "The Studio's data (" + cfg.IndexBase + ") is another account's: run this as that account."
	}
	if _, err := os.Stat(filepath.Join(cfg.IndexBase, state.MarkerName)); err != nil {
		return "The Studio has not been opened on this account yet: open it once, then try again."
	}
	return ""
}

func fileOwner(fi os.FileInfo) (int, bool) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int(st.Uid), true
	}
	return 0, false
}
