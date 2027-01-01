// Package pikoterm is what the window's Open in a terminal decides, apart
// from the window (desktop/wails/pikoterminal.go), so it is tested with no
// web view: which chat ids it takes, how each terminal program is given a
// program, the terminal's environment, the Mac's .command file, and one
// press a second.
package pikoterm

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ChatID is the form of a piko session id the Studio accepts (pwcode's
// route ids): it cannot start with '-', and holds no space, quote or other
// character a shell or a terminal program's options would read.
var ChatID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

// ErrNoTerminal is the answer where no terminal program or launcher is found.
var ErrNoTerminal = errors.New("this computer has no terminal program the Studio knows, or the Studio was not opened by its launcher")

// Terminal is a terminal program and the words before the program it is
// to run (no shell between).
type Terminal struct {
	Name string
	Run  []string
}

// LinuxTerminals are the terminal programs looked for, in order. ptyxis is
// in place of gnome-terminal on Fedora and RHEL 10; its form is from its
// manual page (ptyxis [OPTION]... [-- PROGRAM ARGUMENTS]).
var LinuxTerminals = []Terminal{
	{"x-terminal-emulator", []string{"-e"}},
	{"gnome-terminal", []string{"--"}},
	{"ptyxis", []string{"--"}},
	{"konsole", []string{"-e"}},
	{"xfce4-terminal", []string{"-x"}},
	{"xterm", []string{"-e"}},
}

// Argv is the command line that has program (at path) open a window
// running launcher piko -r id; nil for a program not in LinuxTerminals.
func Argv(program, path, launcher, id string) []string {
	for _, t := range LinuxTerminals {
		if t.Name == program {
			return slices.Concat([]string{path}, t.Run, []string{launcher, "piko", "-r", id})
		}
	}
	return nil
}

// Env is environ for the terminal: without the names the launcher lists as
// its own (STUDIO_LAUNCHER_ADDED, which it sets only for the window), that
// list, and the window's own variables, and with STUDIO_PIKO_FROM_WINDOW=1,
// so a refusal of piko's stays until Enter.
func Env(environ []string) []string {
	drop := map[string]bool{"STUDIO_LAUNCHER_ADDED": true, "STUDIO_WAIT_PID": true, "STUDIO_PIKO_FROM_WINDOW": true}
	for _, n := range strings.Fields(Value(environ, "STUDIO_LAUNCHER_ADDED")) {
		drop[n] = true
	}
	out := make([]string, 0, len(environ)+1)
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		if drop[k] || strings.HasPrefix(k, "STUDIO_SHELL_TEST") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "STUDIO_PIKO_FROM_WINDOW=1")
}

// Value is key's value in environ, "" where it has none.
func Value(environ []string, key string) string {
	for _, kv := range environ {
		if v, ok := strings.CutPrefix(kv, key+"="); ok {
			return v
		}
	}
	return ""
}

// CommandFile is the Mac's .command file that opens the chat in Terminal:
// it removes its own folder (dir, made for it alone) as it starts, then
// runs the app's command in its place.
func CommandFile(app, id, dir string) string {
	return "#!/bin/bash\n" +
		"rm -rf " + shQuote(dir) + "\n" +
		"STUDIO_PIKO_FROM_WINDOW=1 exec " + shQuote(app) + " piko -r " + shQuote(id) + "\n"
}

// shQuote is v as one word of a shell's, in single quotes.
func shQuote(v string) string {
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

// OnePerSecond lets one press through each second: more than one press in
// a second opens one terminal.
type OnePerSecond struct {
	mu   sync.Mutex
	last time.Time
}

// Allow reports whether a press at now opens a terminal.
func (o *OnePerSecond) Allow(now time.Time) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.last.IsZero() && now.Sub(o.last) < time.Second {
		return false
	}
	o.last = now
	return true
}

// Grace is how long a terminal program has to fail before it counts as
// opened: one that cannot open a window (gnome-terminal with no session
// bus, say) ends within it with an error.
const Grace = 2 * time.Second

// Ending is how a started terminal program ended: its exit status (-1
// where a signal ended it) and the last line it wrote on stderr.
type Ending struct {
	Code int
	Said string
}

// Start starts terminal program name; the channel gets its Ending once,
// when it ends.
type Start func(name string) (<-chan Ending, error)

// Open has each terminal program in names (in order) open the chat, until
// one does: one counts as opened where it is still running after grace,
// or ends with status 0 within it. One that cannot be started, or ends
// with another status within grace, is passed over with what it said.
// Where none opens, the error names each and what it said, for the person
// to copy the command instead; ErrNoTerminal where names is empty.
func Open(names []string, start Start, grace time.Duration) error {
	if len(names) == 0 {
		return ErrNoTerminal
	}
	var said []string
	for _, name := range names {
		ended, err := start(name)
		if err != nil {
			said = append(said, name+" could not be started: "+err.Error())
			continue
		}
		select {
		case e := <-ended:
			if e.Code == 0 {
				return nil
			}
			if e.Said != "" {
				said = append(said, name+" ended at once: "+e.Said)
			} else {
				said = append(said, name+" ended at once with status "+strconv.Itoa(e.Code))
			}
		case <-time.After(grace):
			return nil
		}
	}
	return errors.New("No terminal opened. " + strings.Join(said, "; ") + ". Copy the command and run it in a terminal.")
}

// LastLine is the last line of out that is not blank, trimmed, at most
// 300 bytes of it.
func LastLine(out []byte) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	l := strings.TrimSpace(lines[len(lines)-1])
	if len(l) > 300 {
		l = strings.ToValidUTF8(l[:300], "")
	}
	return l
}
