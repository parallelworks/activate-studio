package terminal

// piko in the Studio's terminal: a chat on this computer opened in a tab of
// the panel, as `activate-studio piko -r ID` opens it in a terminal of the
// person's own. The page sends the chat's session ID only (kind=piko,
// session=ID), or nothing for piko's list of chats; the server finds the
// daemon and builds pw's arguments (pwcode.Service.Terminal), so no command
// comes from the page. It is a program on this computer, run as the
// Studio's account, so it is a Studio of one person's only, as a shell
// here is, and as `activate-studio piko` is.

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// pikoSide is what the terminal asks of the Studio's piko service.
type pikoSide interface {
	TerminalCheck(id string) error
	Terminal(ctx context.Context, id string, rest, environ []string) (pwcode.Terminal, error)
}

// pikoService is the Studio's one piko service, the one its chats use, so
// the terminal and the chats start a daemon under the same lock; nil where
// the Studio runs none.
func pikoService() pikoSide {
	if s := agentsites.Current(); s != nil && s.Daemon != nil {
		return s.Daemon
	}
	return nil
}

// pikoStartWait bounds a daemon's start before piko opens, as
// `activate-studio piko` bounds it.
const pikoStartWait = 90 * time.Second

// standing is a refusal that holds whatever the person does in the chat:
// the terminal off, sign-in on, Windows, the Studio's account. The page
// offers no button for one.
type standing struct{ err *apierr.Error }

func (e standing) Error() string { return e.err.Message }
func (e standing) Unwrap() error { return e.err }

func standingRefusal(status int, msg string) error {
	return standing{&apierr.Error{Status: status, Message: msg}}
}

// isStanding is whether err is a refusal the page offers no button for: a
// standing one, or the terminal's own 403s (switched off, not this
// computer's own address).
func isStanding(err error) bool {
	var st standing
	if errors.As(err, &st) {
		return true
	}
	var kb *apierr.Error
	return errors.As(err, &kb) && kb.Status == http.StatusForbidden
}

// pikoAllowed is why piko may not open in this Studio's terminal at all,
// nil where it may: a Studio of one person, run as their own account, not
// on Windows yet. An administrator's choice about piko's install does not
// count, as for `activate-studio piko`.
func (s *Routes) pikoAllowed(v *platform.Viewer) error {
	if s.goos() == "windows" {
		return standingRefusal(409, "piko in the Studio's terminal is not on Windows yet.")
	}
	if v.AuthEnabled {
		return standingRefusal(409, "piko in the Studio's terminal opens on a Studio of one person: here people sign in, and piko on this computer runs as the Studio's own account, which no person may have.")
	}
	off := s.pikoOff
	if off == nil {
		off = func() string { return platform.PikoOff(os.Getenv, false) }
	}
	if why := off(); why != "" && why != platform.PikoOffAdministrator {
		return standingRefusal(409, "piko in the Studio's terminal opens the chats of a Studio of one person, run as their own account, and here "+why+".")
	}
	return nil
}

func (s *Routes) goos() string {
	if s.os != "" {
		return s.os
	}
	return runtime.GOOS
}

func (s *Routes) pikoSide() pikoSide {
	if s.piko != nil {
		return s.piko()
	}
	return pikoService()
}

// pikoCheck is why piko would not open on t's chat, nil where it would,
// starting nothing: the chat on another computer, piko not installed, a
// chat piko has not answered in yet.
func (s *Routes) pikoCheck(r *http.Request, t target) error {
	svc := s.pikoSide()
	if svc == nil {
		return platform.KbError(409, "This Studio runs no piko on this computer.")
	}
	where, known := s.chatAt(r, t.piko)
	if known && where != "" {
		return platform.KbError(409, "This chat's piko runs on "+where+", not on this computer, and the Studio's terminal opens piko on this computer only. The command below opens it in a terminal of your own.")
	}
	err := svc.TerminalCheck(t.piko)
	var te *pwcode.TerminalError
	if !errors.As(err, &te) {
		return err
	}
	switch {
	case te.Why == pwcode.NoPiko:
		return platform.KbError(409, pikoNotInstalled)
	case known && te.Why == pwcode.NotKept(t.piko):
		return platform.KbError(409, "piko has not answered in this chat yet, so a terminal has nothing to open. Send it a message first.")
	}
	return platform.KbError(409, te.Why)
}

// pikoNotInstalled is pwcode.NoPiko as the Studio's own page says it.
const pikoNotInstalled = "piko is not installed on this computer. Press Install piko, beside piko in a chat's menu of what answers."

// chatAt is where the viewer's chat on session id runs, from the Studio's
// record of chats: "" for this computer, else the machine's name; known
// false where no chat of theirs has it.
func (s *Routes) chatAt(r *http.Request, id string) (where string, known bool) {
	if id == pwcode.ResumePick || s.a == nil || s.a.Providers.PikoChatAt == nil {
		return "", false
	}
	return s.a.Providers.PikoChatAt(r, id)
}

// pikoCommand is pw opening piko on t's chat, or piko's list of chats: the
// daemon started first where the Studio starts it, with the environment a
// shell here has (no deployment secrets) under the daemon's own folders,
// as pwcode.Service.Terminal gives it.
func (s *Routes) pikoCommand(ctx context.Context, r *http.Request, t target) (*exec.Cmd, error) {
	if err := s.pikoCheck(r, t); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, pikoStartWait)
	defer cancel()
	term, err := s.pikoSide().Terminal(ctx, t.piko, nil, platform.WithoutSecrets(os.Environ()))
	if err != nil {
		var te *pwcode.TerminalError
		if errors.As(err, &te) {
			if te.Why == pwcode.NoPiko {
				return nil, platform.KbError(409, pikoNotInstalled)
			}
			return nil, platform.KbError(409, te.Why)
		}
		return nil, platform.KbError(502, "piko could not be opened: "+err.Error())
	}
	cmd := &exec.Cmd{Path: term.PW, Args: append([]string{term.PW}, term.Args...), Env: term.Env, Dir: term.Dir}
	if cmd.Dir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			cmd.Dir = home
		}
	}
	return withTerm(cmd), nil
}
