package pwcode

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// piko in a terminal on this computer, on the Studio's chats: what
// `studio-server piko` runs (and `activate-studio piko` through it). Which
// of this host's daemons a chat is in, the folders it runs with, and its
// start are decided here only, the same as for the Studio's own requests,
// so a terminal and the Studio use one daemon: the endpoint daemon started
// as the Studio starts it, and proved this Studio's (endpointours.go), so
// the Studio takes the one a terminal started as its own and the other way
// round.

// Terminal is how pw opens piko in a terminal here.
type Terminal struct {
	// Daemon is the daemon it reaches: "endpoint", "own" or "account".
	Daemon string
	// PW is the pw the Studio runs.
	PW string
	// Args is pw's arguments, "code" first.
	Args []string
	// Env is pw's whole environment.
	Env []string
	// Dir is the folder pw runs in, "" for the terminal's: the Studio's
	// main folder where no chat is named, as piko's list of sessions to
	// resume shows those of the folder it runs in first.
	Dir string
}

// Resume words that name no chat: piko's list of sessions to pick from, and
// its latest.
const (
	ResumePick   = "pick"
	ResumeLatest = "latest"
)

// TerminalError is piko not opened in a terminal, and why, as a line for
// the person at it.
type TerminalError struct{ Why string }

func (e *TerminalError) Error() string { return e.Why }

// NoPiko is the line where this computer has no pw.
const NoPiko = "piko is not installed on this computer. Open the Studio and press Install piko, beside piko in a chat's menu of what answers."

// daemonOf is the daemon of this host that session id is in: the endpoint
// daemon's, the Studio's own, else the account's.
func (s *Service) daemonOf(id string) place {
	switch {
	case s.EndpointHas(id):
		return endpoints
	case s.ownHas(id):
		return studios
	}
	return accounts
}

// daemonVars is what pw is given to reach the daemon at: the endpoint
// daemon's state folder and its empty sign-in folder, the own daemon's
// state folder, nothing for the account's.
func (s *Service) daemonVars(at place) []string {
	switch at {
	case endpoints:
		return []string{"XDG_STATE_HOME=" + s.endpointState(), "PW_CREDENTIALS_DIR=" + s.NoSignIn()}
	case studios:
		return []string{"XDG_STATE_HOME=" + s.ownState()}
	}
	return nil
}

func placeName(at place) string {
	switch at {
	case endpoints:
		return "endpoint"
	case studios:
		return "own"
	}
	return "account"
}

// Terminal is piko in a terminal on session id, with rest after pw's own
// arguments; environ is the terminal's environment. With id "" or one of
// the resume words, it is the daemon the Studio starts new chats in: with
// "" and no rest piko's list of its sessions, with "" and rest what rest
// asks. The daemon is started first, as the Studio starts it, where it is
// the endpoint daemon or the Studio's own; the account's is pw's, which pw
// starts itself.
func (s *Service) Terminal(ctx context.Context, id string, rest, environ []string) (Terminal, error) {
	word := id == ResumePick || id == ResumeLatest
	if id == "" && len(rest) == 0 {
		id, word = ResumePick, true
	}
	named := id
	if word {
		named = ""
	}
	if named != "" && !IsRouteID(named) {
		return Terminal{}, &TerminalError{Why: id + " is not the id of a piko chat."}
	}
	// Looked for as the Studio looks for it: a pw the Studio was set to
	// that is not there is none.
	pw, _ := s.p.FindCLI()
	if pw == "" {
		return Terminal{}, &TerminalError{Why: NoPiko}
	}
	at, err := s.terminalAt(ctx, named)
	if err != nil {
		return Terminal{}, err
	}
	switch at {
	case endpoints:
		_, err = s.EnsureEndpoint(ctx)
	case studios:
		_, err = s.ensureOwn(ctx)
	}
	if err != nil {
		return Terminal{}, &TerminalError{Why: "piko could not be opened: " + err.Error()}
	}
	args := []string{"code"}
	// The flags the Studio's daemons start with, so piko's header names the
	// Studio's platform. The endpoint daemon has no sign-in, so none for it.
	if at != endpoints {
		args = append(args, s.p.ScreenTarget()...)
	}
	dir := ""
	switch {
	case word:
		args = append(args, "--resume="+id)
	case id != "":
		args = append(args, "--resume", id)
	}
	if named == "" {
		if fi, err := os.Stat(s.p.KBRoot()); err == nil && fi.IsDir() && filepath.IsAbs(s.p.KBRoot()) {
			dir = s.p.KBRoot()
		}
	}
	args = append(args, rest...)
	var env []string
	if at == endpoints {
		// The endpoint daemon's own environment, and nothing else of the
		// Studio's or the terminal's: no platform's variables, no key.
		env = s.endpointEnv()
	} else {
		// The terminal's environment, which pw gives the commands a session
		// runs, with the daemon's folders over it: nothing of the Studio's.
		vars := s.daemonVars(at)
		if dir != "" {
			vars = append(vars, "PWD="+dir)
		}
		env = setEnv(environ, vars)
	}
	return Terminal{Daemon: placeName(at), PW: pw, Args: args, Env: env, Dir: dir}, nil
}

// TerminalCheck is why Terminal would not open piko on session id (""
// or a resume word for piko's list of chats), nil where it would: what
// Terminal checks before it starts anything. It starts no daemon and runs
// no pw, so a page may ask it before it offers to open one.
func (s *Service) TerminalCheck(id string) error {
	named := id
	if id == ResumePick || id == ResumeLatest {
		named = ""
	}
	if named != "" && !IsRouteID(named) {
		return &TerminalError{Why: id + " is not the id of a piko chat."}
	}
	if pw, _ := s.p.FindCLI(); pw == "" {
		return &TerminalError{Why: NoPiko}
	}
	_, err := s.terminalHere(named)
	return err
}

// NotKept is the line for a chat of this computer that piko holds nothing
// of, so a terminal has nothing to open: it has not answered there yet.
func NotKept(id string) string {
	return "This Studio has no piko chat " + id + " on this computer. A chat is kept once piko has answered in it."
}

// terminalHere is terminalAt's answer where it needs no daemon: the daemon
// session id is in, or for none the endpoint daemon on a Studio with no
// ACTIVATE sign-in; routed where the daemon the Studio starts new chats in
// decides (terminalAt asks it).
func (s *Service) terminalHere(id string) (at place, err error) {
	if id != "" {
		at := s.daemonOf(id)
		if at == accounts && !stored(s.stateHome(), id) {
			return 0, &TerminalError{Why: NotKept(id)}
		}
		return at, nil
	}
	if !s.p.HasActivate() && !s.AccountsKeyOn() {
		if !s.EndpointsOn() {
			return 0, &TerminalError{Why: "This Studio is not signed in to ACTIVATE and runs no piko for endpoints here, so it has no piko chats on this computer."}
		}
		return endpoints, nil
	}
	return routed, nil
}

// terminalAt is the daemon a terminal opens on session id: the one it is
// in; for none, the one the Studio starts new chats in, which is the
// endpoint daemon on a Studio with no ACTIVATE sign-in.
func (s *Service) terminalAt(ctx context.Context, id string) (place, error) {
	if at, err := s.terminalHere(id); err != nil || at != routed {
		return at, err
	}
	// Where the Studio's requests with no session go (dialFor); the
	// account's not running is pw's to start. Where the account's runs on
	// another platform, the Studio's own, which the Studio starts then.
	conn, at, err := s.dialFor(ctx, "")
	if conn != nil {
		conn.Close()
	}
	if pe := OnAnotherPlatform(err); at == accounts && pe != nil && !pe.unread && s.ownState() != "" {
		at = studios
	}
	return at, nil
}

// setEnv is environ with each of vars ("K=V") in place of what it had.
func setEnv(environ, vars []string) []string {
	out := make([]string, 0, len(environ)+len(vars))
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		keep := true
		for _, v := range vars {
			if vk, _, _ := strings.Cut(v, "="); vk == k {
				keep = false
			}
		}
		if keep {
			out = append(out, kv)
		}
	}
	return append(out, vars...)
}
