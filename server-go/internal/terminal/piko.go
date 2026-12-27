package terminal

// piko in the Studio's terminal: a chat opened in a tab of the panel, as
// `activate-studio piko -r ID` opens it in a terminal of the person's own.
// The page sends the chat's session ID only (kind=piko, session=ID), or
// nothing for piko's list of chats; the server builds pw's arguments, so no
// command comes from the page.
//
// The rule to keep: piko's screen runs on the Studio's host only for a
// Studio of one person, never where people sign in, whatever the target
// says. piko's screen starts local programs as its own children (an editor
// for a plan, $VISUAL or vim, from which :!sh is a shell; other agents'
// programs; a file read by path), so on the host it is a shell as the
// Studio's account, which sign-in on refuses to every person. A chat on a
// cluster opens with piko's screen there instead, over the person's own
// pw ssh (pwcode.Service.TerminalThere), where they have that shell
// already.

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
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// pikoSide is what the terminal asks of the Studio's piko service.
type pikoSide interface {
	TerminalCheck(id string) error
	Terminal(ctx context.Context, id string, rest, environ []string) (pwcode.Terminal, error)
	TerminalThere(resource, key, id string) (*exec.Cmd, bool)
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
	known := s.chatAt(r, t.piko).Known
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
// record of chats (app.PikoPlace); not known where no chat of theirs has
// it, nor for piko's list.
func (s *Routes) chatAt(r *http.Request, id string) app.PikoPlace {
	if id == pwcode.ResumePick || s.a == nil || s.a.Providers.PikoChatAt == nil {
		return app.PikoPlace{}
	}
	return s.a.Providers.PikoChatAt(r, id)
}

// pikoPlace is t where the chat runs: on this computer as it was, or on
// a cluster the Studio drives the chat on over pw ssh, which the terminal
// reaches as the person (the rules of a pw target hold). A relayed chat, or
// one on a host over plain ssh, is not opened here: the dialog's command
// opens it in a terminal there.
func (s *Routes) pikoPlace(r *http.Request, t target) (target, error) {
	at := s.chatAt(r, t.piko)
	switch {
	case !at.Known || at.Name == "":
		return t, nil
	case at.Resource != "" && pwSiteRe.MatchString(at.Resource):
		return target{site: at.Resource, label: t.label, piko: t.piko, pikoThere: true}, nil
	}
	return target{}, platform.KbError(409, "This chat's piko runs on "+at.Name+", and the Studio's terminal does not open it there. The command below opens it in a terminal of your own.")
}

// pikoThereAllowed is why piko on a cluster may not open in this Studio's
// terminal: only not on Windows yet. Its screen runs there as the person,
// with their own ACTIVATE sign-in, so sign-in on is no bar.
func (s *Routes) pikoThereAllowed(*platform.Viewer) error {
	if s.goos() == "windows" {
		return standingRefusal(409, "piko in the Studio's terminal is not on Windows yet.")
	}
	return nil
}

// pikoThereCommand is pw ssh to the chat's cluster as the person, with a
// terminal, running piko on the chat there with the pw, state folder and
// flags its daemon was started with (pwcode.Service.TerminalThere). Where
// the Studio does not know those for sure, nothing is offered and nothing
// said (a standing refusal): the dialog's command stays.
func (s *Routes) pikoThereCommand(t target, key string) (*exec.Cmd, error) {
	if key == "" {
		return nil, platform.KbError(409, "piko on "+remote.ShortName(t.site)+" opens with your own ACTIVATE sign-in. Sign in with ACTIVATE under Settings, Accounts, then try again.")
	}
	svc := s.pikoSide()
	if svc == nil {
		return nil, standingRefusal(409, "This Studio runs no piko.")
	}
	cmd, ok := svc.TerminalThere(t.site, key, t.piko)
	if !ok {
		return nil, standingRefusal(409, "The Studio does not know yet how piko on "+remote.ShortName(t.site)+" was started.")
	}
	if cmd.Err != nil {
		return nil, platform.KbError(409, cmd.Err.Error())
	}
	return withTerm(cmd), nil
}

// pikoCommand is pw opening piko on t's chat, or piko's list of chats: the
// daemon started first where the Studio starts it, with the environment a
// shell here has (no deployment secrets) under the daemon's own folders,
// as pwcode.Service.Terminal gives it.
func (s *Routes) pikoCommand(ctx context.Context, r *http.Request, t target) (*exec.Cmd, error) {
	// The rule at the top of this file, held here too, whatever prepare
	// decided: no piko screen on the Studio's host where people sign in.
	if v, err := s.viewer(r); err != nil || v == nil || v.AuthEnabled || t.pikoThere {
		return nil, standingRefusal(409, "piko's screen opens on this computer only on a Studio of one person.")
	}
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
