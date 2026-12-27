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
	"bufio"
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

func runPiko(args []string, stdin io.Reader, _, stderr io.Writer) int {
	// Opened by the window's Open in a terminal, whose terminal closes with
	// this command: a refusal of its own stays on the screen until Enter.
	fromWindow := pikoFromWindow()
	code := runPikoHere(args, stderr)
	if code != 0 && fromWindow {
		fmt.Fprintln(stderr, "Press Enter to close.")
		bufio.NewReader(stdin).ReadString('\n')
	}
	return code
}

// pikoFromWindow reports whether the window's Open in a terminal opened
// this (STUDIO_PIKO_FROM_WINDOW=1), and takes the variable out of this
// process's environment, so no daemon started from here has it.
func pikoFromWindow() bool {
	v := os.Getenv("STUDIO_PIKO_FROM_WINDOW") == "1"
	os.Unsetenv("STUDIO_PIKO_FROM_WINDOW")
	return v
}

// runPikoHere is runPiko's work: it returns only where piko was not
// started, having said why.
func runPikoHere(args []string, stderr io.Writer) int {
	id, rest := pikoArgs(args)
	environ, command, err := pikoFromLauncher()
	if err != nil {
		fmt.Fprintln(stderr, err.Error())
		return 1
	}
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
	t, err := pwcode.New(p).Terminal(ctx, id, rest, environ)
	cancel()
	stop()
	if err != nil {
		fmt.Fprintln(stderr, err.Error())
		return 1
	}
	if line := pikoAgain(t, id, command); line != "" && isTerminal(os.Stderr) {
		fmt.Fprintln(stderr, line)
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

// pikoFromLauncher is what the launcher and studio-run.sh --piko pass:
// the terminal's environment (pikoTerminalEnv) and the launcher's command
// (STUDIO_PIKO_COMMAND, activate-studio where none). Both variables are
// taken out of this process's environment, so no daemon started from here
// has them.
func pikoFromLauncher() (environ []string, command string, err error) {
	command = os.Getenv("STUDIO_PIKO_COMMAND")
	os.Unsetenv("STUDIO_PIKO_COMMAND")
	if command == "" {
		command = "activate-studio"
	}
	environ, err = pikoTerminalEnv()
	return environ, command, err
}

// pikoTerminalEnv is the environment of the terminal piko is opened in:
// where studio-run.sh --piko ran this, what it wrote on descriptor 3 before
// it set the server's environment (STUDIO_PIKO_TERMINAL_ENV=3), else this
// process's. The variable is taken out of this process's environment, so
// no daemon started from here has it.
func pikoTerminalEnv() ([]string, error) {
	fd := os.Getenv("STUDIO_PIKO_TERMINAL_ENV")
	os.Unsetenv("STUDIO_PIKO_TERMINAL_ENV")
	if fd == "" {
		return os.Environ(), nil
	}
	if fd != "3" {
		return nil, errors.New("piko was not given the terminal's environment (STUDIO_PIKO_TERMINAL_ENV=" + fd + ")")
	}
	f := os.NewFile(3, "the terminal's environment")
	defer f.Close()
	env, err := readTerminalEnv(f)
	if err != nil {
		return nil, errors.New("piko was not given the terminal's environment: " + err.Error())
	}
	return env, nil
}

// readTerminalEnv is r's KEY=VALUE entries, each ended by a NUL; a value
// may hold newlines.
func readTerminalEnv(r io.Reader) ([]string, error) {
	b, err := io.ReadAll(io.LimitReader(r, 8<<20))
	if err != nil {
		return nil, err
	}
	var env []string
	for _, kv := range strings.Split(string(b), "\x00") {
		if k, _, ok := strings.Cut(kv, "="); ok && k != "" {
			env = append(env, kv)
		}
	}
	return env, nil
}

// pikoAgain is the line that says how to open what t opens again, for a
// chat whose daemon a plain pw does not reach (the endpoint daemon's, the
// Studio's own); "" for the account's. command is the launcher.
func pikoAgain(t pwcode.Terminal, id, command string) string {
	if t.Daemon == "account" {
		return ""
	}
	cmd := shellWord(command) + " piko"
	if id != "" && id != pwcode.ResumePick && id != pwcode.ResumeLatest {
		return "To open this chat again: " + cmd + " -r " + id
	}
	return "To open these chats again: " + cmd
}

// isTerminal reports whether f is a terminal.
func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// shellWord is v as one word of a shell's.
func shellWord(v string) string {
	if v != "" && !strings.ContainsFunc(v, func(r rune) bool {
		return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_@%+=:,./-", r)
	}) {
		return v
	}
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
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
