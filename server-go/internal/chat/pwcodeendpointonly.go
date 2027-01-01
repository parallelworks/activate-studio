package chat

import (
	"context"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/pikoinstall"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// A Studio of one with no ACTIVATE sign-in whose piko answers with an entry
// of its own list (piko's install on, its endpoint daemon running): piko is
// offered there, and a piko chat goes to the endpoint daemon only, checked
// before every use (pwcode.allowedEndpoint), never to the account's daemon.
// Nobody gets piko as what answers without having chosen it: a new chat
// starts with the Studio assistant unless the person's last choice was piko
// (Install and use counts as one). Where there is a sign-in nothing here
// applies.

// endpointOnlyHere says whether piko answers here with an endpoint and no
// sign-in: a Studio of one, piko's endpoint daemon on, no ACTIVATE sign-in,
// and piko ready with an entry of its own list (pikoinstall ReadyHere).
func (m *Module) endpointOnlyHere(r *http.Request) bool {
	if m.A.Cfg.AuthEnabled() {
		return false
	}
	s := pwSites()
	if s == nil || !s.Daemon.EndpointsOn() || m.chatSignedIn(r) {
		return false
	}
	return pikoinstall.Of(m.A).ReadyHere(r)
}

// endpointOnlyCheck is pwcodeCheck's answer for a viewer with no sign-in,
// and whether it applies (piko's install on, on a Studio of one): "" where
// the endpoint daemon answers; why it does not where pw is not on this
// computer or cannot run, is older than this Studio needs, piko has no
// entry of its own, or its daemon is refused or did not start. Each of
// those bars the viewer, so a chat of piko's is answered by the Studio
// assistant with a note that says why; a daemon that does not answer
// (stalled) does not. piko's state is read whether or not piko is offered
// to the viewer; where it is not (Engine set to the Studio), nothing is
// offered and the endpoint daemon is not started from here.
func (m *Module) endpointOnlyCheck(ctx context.Context, r *http.Request) (pikoAnswer, bool) {
	s := pwSites()
	pk := pikoinstall.Of(m.A)
	if m.A.Cfg.AuthEnabled() || s == nil || !s.Daemon.EndpointsOn() || !pk.On() {
		return pikoAnswer{}, false
	}
	shown := pk.ShownTo(r)
	o := pk.Look(r)
	if why := pikoHereWhy(o, shown); why != "" {
		return pikoAnswer{why: why, barred: true}, true
	}
	switch {
	case o.State == pikoinstall.StateNoModel || o.State == pikoinstall.StateEndpoint:
		if !shown {
			return pikoAnswer{why: m.notShownWhy(), barred: true}, true
		}
		return pikoAnswer{why: "piko has no endpoint of its own on this computer now, and this Studio is not signed in to ACTIVATE: give piko an endpoint in Settings, piko, or sign in with ACTIVATE.", barred: true}, true
	case o.State != pikoinstall.StateReady || o.SignIn != "endpoint":
		return pikoAnswer{}, false
	case !shown:
		// Ready, but new chats are the Studio's by the setting: the daemon
		// is started by a message in a chat that has a piko session.
		return pikoAnswer{why: m.notShownWhy(), barred: true}, true
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if _, err := s.Daemon.EnsureEndpoint(cctx); err != nil {
		if pwcode.Stalled(err) || cctx.Err() != nil {
			// It took the request and did not answer, or did not start in
			// time: said plainly, and what it said goes to the log.
			m.A.Log.Warn("piko chat: piko for the endpoint did not answer", "err", err.Error())
			return pikoAnswer{why: m.notAnswering(""), stalled: true, endpoint: true}, true
		}
		return pikoAnswer{why: endpointStartWhy(err), barred: true, endpoint: true}, true
	}
	return pikoAnswer{endpoint: true}, true
}

// engineStudioWhy is why a new chat is not piko's where Engine is set to
// the Studio and piko could answer on its endpoint.
const engineStudioWhy = "New chats start with the Studio: Engine is set to The Studio in Settings, External access, What answers in Assistant."

// notShownWhy is why piko is not offered to a viewer it could answer on a
// Studio of one: Engine set to the Studio, else the assistant's AI off
// (pikoinstall's Shown).
func (m *Module) notShownWhy() string {
	if m.eff().ChatEngine == engineStudio {
		return engineStudioWhy
	}
	return AIOff
}

// noSignInWhy is pwcodeCheck's answer for a viewer with no sign-in where
// the endpoint check does not apply. Someone with an endpoint of their own
// (the Studio's, or one in piko's list), where piko for an endpoint is off
// here or this is Windows, is told why piko cannot use it; anyone else that
// piko needs ACTIVATE (needs).
func (m *Module) noSignInWhy(needs string) string {
	pk := pikoinstall.Of(m.A)
	list, _ := pk.Endpoints()
	own := len(list) > 0
	if !own && pk.StudioEndpoint != nil {
		e := pk.StudioEndpoint()
		own = e != nil && e.Host() != ""
	}
	if !own {
		return needs
	}
	goos := pk.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	if why := endpointOffWhy(platform.PikoOff(pk.Getenv, m.A.Cfg.AuthEnabled()), goos); why != "" {
		return why
	}
	return needs
}

// endpointOffWhy says why piko cannot answer with an endpoint here: off,
// as platform.PikoOff says, or Windows; "" where neither.
func endpointOffWhy(off, goos string) string {
	switch off {
	case "":
	case platform.PikoOffAdministrator:
		return "piko cannot answer with your endpoint here: " + off + "."
	default:
		return "piko cannot answer with your endpoint here: " + off + ". It does where the Studio runs as your own account, outside a container."
	}
	if goos == "windows" {
		return "On Windows piko does not answer with an endpoint of its own yet, so it cannot use your endpoint here."
	}
	return ""
}

// pikoHereWhy is what is wrong with piko on this computer, as o (Look)
// finds it, with what mends it: pw missing, a pw that cannot run, or one
// older than this Studio needs. "" where none of those. What the Studio
// offers (Install piko, Settings, piko) is named only where piko is
// offered (shown); a pw the Studio did not put there is named by its path
// and left as it is.
func pikoHereWhy(o pikoinstall.Offer, shown bool) string {
	if o.State == pikoinstall.StateMissing {
		if shown {
			// pw is nowhere on this computer: what piko needs first is to
			// be installed, whatever it would answer with after.
			return pikoNotInstalled
		}
		return "piko is not installed on this computer."
	}
	if o.Installed == nil || o.Installed.Path == "" {
		return ""
	}
	path := o.Installed.Path
	yours := " This pw is not one the Studio installed, so the Studio leaves it as it is."
	if what := o.Installed.CannotRun; what != "" {
		why := "piko cannot start on this computer: the pw at " + path + " " + what + "."
		switch {
		case !o.Ours:
			return why + yours
		case shown:
			return why + " Remove piko in Settings, piko, then Install piko again."
		}
		return why
	}
	if o.Reason != "" {
		switch {
		case !o.Ours:
			return o.Reason + yours
		case shown:
			return o.Reason + " Update it in Settings, piko."
		}
		return o.Reason
	}
	return ""
}

// endpointStartWhy says once why piko for the endpoint did not start:
// pwcode's error names piko for your endpoint already, which the chat's
// menu and the line under a reply then said twice.
func endpointStartWhy(err error) string {
	msg := apiMessage(err)
	if cause, ok := strings.CutPrefix(msg, "could not start piko for your endpoint: "); ok {
		return "piko for your endpoint did not start: " + cause
	}
	if strings.HasPrefix(msg, "piko for your endpoint ") {
		return msg
	}
	return "piko for your endpoint did not start: " + msg
}

// pikoNotInstalled is why piko does not answer on a Studio with no sign-in
// where pw is not on this computer: the chat offers Install piko with it
// (the stream's error carries install).
const pikoNotInstalled = "piko is not installed on this computer. Install piko, then try again."

// endpointOnlyWhyFor is why piko cannot go on with c on a Studio that
// answers with an endpoint and no sign-in: a chat whose session is the
// account's daemon's needs the sign-in it was made with. "" where it can.
func (m *Module) endpointOnlyWhyFor(r *http.Request, c *conversations.Conversation) string {
	if c == nil || c.PWCode == nil || c.PWCode.Session == "" || c.PWCode.Endpoint != "" || c.PWCode.Relay {
		return ""
	}
	if !m.endpointOnlyHere(r) {
		return ""
	}
	return "This chat's piko session was made with ACTIVATE: sign in with ACTIVATE to go on with it, or start a new chat on your endpoint."
}

// endpointOnlyNote is the line in a chat that already has messages when
// the person's Install and use moves it to piko, naming model where it is
// one of the entry the Studio handed, so a wrong pick is seen.
// It is drawn as the fallback note is, a quiet line (its link carries
// engineNoteMark).
func (m *Module) endpointOnlyNote(model string) string {
	about := " [About switching](#view=help:chat?" + engineNoteMark + ")"
	e, ok := pikoinstall.Of(m.A).HandedEntry()
	if !ok || e.Host == "" {
		return "piko answers this chat from here on." + about
	}
	if bare, ok := strings.CutPrefix(model, "inference-server/"+e.Name+"/"); ok && bare != "" && len(bare) <= 256 {
		return "piko answers this chat from here on, with " + markdownText(bare) + " on your endpoint " + e.Host + "." + about
	}
	return "piko answers this chat from here on, with your endpoint " + e.Host + "." + about
}

// markdownText is s with each mark Markdown reads inside a line escaped,
// so a model's name is drawn as it is, never as a link, code or emphasis.
func markdownText(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '\\', '`', '*', '_', '[', ']', '<', '>', '~', '|', '!', '&':
			b.WriteByte('\\')
		case '\n', '\r':
			r = ' '
		}
		b.WriteRune(r)
	}
	return b.String()
}

// endpointOnlyModel is the model a new piko chat starts on where the person
// picked none, on a Studio that answers with an endpoint and no sign-in:
// their last when it is an endpoint's, else the entry the Studio handed.
func (m *Module) endpointOnlyModel(last string) string {
	if _, ok := pwcode.EndpointModel(last); ok {
		return last
	}
	return pikoinstall.Of(m.A).HandedModel()
}
