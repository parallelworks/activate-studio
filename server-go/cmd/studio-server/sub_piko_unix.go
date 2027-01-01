//go:build unix

package main

// `studio-server piko [-r ID] [piko's arguments]` opens piko in this
// terminal on the Studio's chats: piko's list of the sessions of the daemon
// the Studio starts new chats in, in the Studio's main folder, or with -r
// a chat, in the daemon it is in (pwcode.Service.Terminal decides which,
// and starts it as the Studio does). -r takes piko's session ID, the
// chat's ID in the Studio (#chat=ID in the page's address), or that whole
// address; a chat's session is found in the Studio's record of chats,
// read only. The rest of the line goes to piko. On the account's daemon it
// runs pw in place of itself, with no shell between; on the endpoint
// daemon and the Studio's own, as its child, and after it the line that
// opens the chat again, as piko's own does not. `activate-studio piko`
// runs it through studio-run.sh --piko, in the server's environment, on
// the Linux app and the Mac app.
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
	"os/exec"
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
	code, started := runPikoHere(args, stderr)
	if code != 0 && !started && fromWindow {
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

// runPikoHere is runPiko's work. It returns where piko was not started,
// having said why (started false), and, for the daemons whose piko runs as
// its child, with piko's exit code once piko ended (started true). On the
// account's daemon piko runs in place of this process.
func runPikoHere(args []string, stderr io.Writer) (code int, started bool) {
	id, rest := pikoArgs(args)
	environ, command, err := pikoFromLauncher()
	if err != nil {
		fmt.Fprintln(stderr, err.Error())
		return 1, false
	}
	cfg, err := config.Load(nil)
	if err != nil {
		fmt.Fprintln(stderr, err.Error())
		return 1, false
	}
	if why := pikoWhose(cfg, platform.PikoOff(os.Getenv, cfg.AuthEnabled()), os.Geteuid()); why != "" {
		fmt.Fprintln(stderr, why)
		return 1, false
	}
	// -r takes piko's session ID, the chat's ID (the page's #chat=ID), or
	// the page's whole address; a chat's is its session's, found in the
	// Studio's record of chats. given is what the closing line names.
	given := id
	if id != "" && id != pwcode.ResumePick && id != pwcode.ResumeLatest {
		id = pikoIDOf(id)
		given = id
		session, err := pikoChatSession(cfg.IndexBase, id)
		switch {
		case err == nil:
			id = session
		case !errors.Is(err, errNoSuchChat):
			fmt.Fprintln(stderr, err.Error())
			return 1, false
		}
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
		return 1, false
	}
	if t.Dir != "" {
		if err := os.Chdir(t.Dir); err != nil {
			fmt.Fprintln(stderr, "piko could not be started in "+t.Dir+": "+err.Error())
			return 1, false
		}
	}
	argv := append([]string{t.PW}, t.Args...)
	if t.Daemon == "account" {
		// piko's own closing line ("pw piko -r ID") is right for the
		// account's daemon: pw takes its place.
		err = pikoExec(t.PW, argv, t.Env)
		fmt.Fprintln(stderr, "piko could not be started: "+err.Error())
		return 1, false
	}
	// The endpoint daemon's and the Studio's own: a plain pw does not reach
	// them, so piko's closing line is wrong for them, and the line that is
	// right comes after it.
	code, err = pikoChild(t.PW, argv, t.Env)
	if err != nil {
		fmt.Fprintln(stderr, "piko could not be started: "+err.Error())
		return 1, false
	}
	if isTerminal(os.Stderr) {
		fmt.Fprintln(stderr, pikoAfter(given, command))
	}
	return code, true
}

// pikoChild runs pw as this process's child; tests replace it.
var pikoChild = runPikoChild

// runPikoChild runs pw (argv, env) as a child in this process's process
// group, on this terminal, and returns its exit code, 128 and the signal's
// number where a signal ended it. The terminal's signals (Ctrl+C, Ctrl+\,
// Ctrl+Z, a resize) reach piko by the process group; this process only
// keeps Ctrl+C and Ctrl+\ from ending it before piko, and stops and goes on
// with piko on Ctrl+Z and fg. SIGTERM and SIGHUP sent to this process go
// on to piko, and this process ends when piko does.
func runPikoChild(pw string, argv, env []string) (int, error) {
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, os.Interrupt, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	cmd := &exec.Cmd{Path: pw, Args: argv, Env: env, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}
	if err := cmd.Start(); err != nil {
		return 1, err
	}
	done := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-sigs:
				if s == syscall.SIGTERM || s == syscall.SIGHUP {
					cmd.Process.Signal(s)
				}
			case <-done:
				return
			}
		}
	}()
	cmd.Wait()
	close(done)
	if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal()), nil
	}
	return cmd.ProcessState.ExitCode(), nil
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

// pikoAfter is the line after piko ends, on the endpoint daemon or the
// Studio's own, below piko's own "pw piko -r ID", which a plain pw does not
// open there: the launcher's command (command) for the chat given, or
// with the ID piko printed where the chat was picked from piko's list.
func pikoAfter(given, command string) string {
	cmd := shellWord(command) + " piko -r"
	if given != "" && given != pwcode.ResumePick && given != pwcode.ResumeLatest {
		return "That is for piko outside the Studio. For this chat: " + cmd + " " + shellWord(given)
	}
	return "That is for piko outside the Studio. For this chat: " + cmd + " with the ID above."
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
