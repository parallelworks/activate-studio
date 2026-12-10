package chat

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/codesessions"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

// pw code on another ACTIVATE platform than the Studio's, which it sends
// nothing to (pwcode/daemonplatform.go): said in the chat, and started
// again on the Studio's when the person asks.

// platformWhyTTL is how long pw code being refused for its platform is
// kept for the menu, short since a restart of it changes the answer.
const platformWhyTTL = 5 * time.Second

// relayMachineSeen is a machine the relay reaches, as its viewer's.
type relayMachineSeen struct {
	// cluster is what pw ssh reaches its daemon by; "" where the daemon is
	// on the Studio's platform by how the relay reaches it.
	cluster string
	at      time.Time
	wrong   *pwcode.PlatformError
	wrongAt time.Time
}

// relayCluster is what pw ssh reaches a relayed machine's daemon by, or ""
// where it need not: a computer connected by its own pw code is connected
// to the platform that daemon is on, and the platform starts and signs in
// a pod's.
func relayCluster(mach *jsonv.Object) string {
	if jsonv.Path(mach, codesessions.HostOf) != nil {
		return ""
	}
	if jsonv.String(jsonv.Path(mach, "kind")) == "workspace" {
		return "workspace"
	}
	return machineCluster(mach)
}

// relayPlatform refuses what the relay would take to machine where its pw
// code is not on the Studio's platform.
func (m *Module) relayPlatform(ctx context.Context, r *http.Request, machine, key string) error {
	s := pwSites()
	if s == nil {
		return nil
	}
	seen, err := m.relaySeen(r, machine)
	if err != nil || seen.cluster == "" {
		return err
	}
	err = s.Daemon.CheckMachine(ctx, seen.cluster, key)
	m.pw.mu.Lock()
	seen.wrong, seen.wrongAt = pwcode.OnAnotherPlatform(err), time.Now()
	m.pw.mu.Unlock()
	return err
}

// relaySeen is machine as the platform lists it to r's viewer, looked up
// at most once a minute.
func (m *Module) relaySeen(r *http.Request, machine string) (*relayMachineSeen, error) {
	id := userID(r) + "|" + machine
	m.pw.mu.Lock()
	seen := m.pw.relays[id]
	if seen != nil && time.Since(seen.at) < time.Minute {
		m.pw.mu.Unlock()
		return seen, nil
	}
	m.pw.mu.Unlock()
	mach, err := codesessions.PlatformMachine(r, m.pf, machine)
	if err != nil {
		return nil, err
	}
	now := &relayMachineSeen{cluster: relayCluster(mach), at: time.Now()}
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	if m.pw.relays == nil {
		m.pw.relays = map[string]*relayMachineSeen{}
	}
	if seen != nil {
		now.wrong, now.wrongAt = seen.wrong, seen.wrongAt
	}
	m.pw.relays[id] = now
	return now, nil
}

// relayRefused is why the relay last sent machine nothing, within a
// minute, or nil.
func (m *Module) relayRefused(r *http.Request, machine string) *pwcode.PlatformError {
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	seen := m.pw.relays[userID(r)+"|"+machine]
	if seen == nil || time.Since(seen.wrongAt) > time.Minute {
		return nil
	}
	return seen.wrong
}

// signedOutFirst is err, or where t's pw code did not say its platform for
// want of any sign-in on its machine, that.
func (m *Module) signedOutFirst(ctx context.Context, r *http.Request, t *pwTarget, err error) error {
	pe := pwcode.OnAnotherPlatform(err)
	if pe == nil || pe.Daemon != "" || t.relay {
		return err
	}
	si := m.machineSignIn(ctx, r, m.clusterOfTarget(t), agentSiteName(t.site), true)
	if !si.Blocks() {
		return err
	}
	pwSites().Daemon.ForgetRefused(t.client)
	m.forgetPWCodeAvailability(userID(r))
	si.MachineID = directMachine
	return &signInError{si}
}

// platformRefused is the platform pw code is on where that is why it
// cannot answer c (why), for the page; nil otherwise.
func (m *Module) platformRefused(r *http.Request, c *conversations.Conversation, why string) any {
	if why == "" {
		return nil
	}
	pe := m.lastRefused(r, why)
	if c != nil && c.PWCode != nil && c.PWCode.Relay {
		if pe = m.relayRefused(r, c.PWCode.Machine); pe != nil && pe.Error() != why {
			pe = nil
		}
	}
	if pe == nil {
		return nil
	}
	return pe.JSON()
}

// lastRefused is the refusal of the pw code the Studio drives for r's
// viewer that why says, or nil.
func (m *Module) lastRefused(r *http.Request, why string) *pwcode.PlatformError {
	client, _, err := m.pwcodeDaemon(r)
	if err != nil {
		return nil
	}
	if pe := pwSites().Daemon.LastRefused(client); pe != nil && pe.Error() == why {
		return pe
	}
	return nil
}

// pwcodeRestart stops the viewer's pw code and starts it on the Studio's
// platform: that of the conversation or the machine named, or the one the
// Studio drives for them. sessions is how many live sessions the person
// agreed to end; where there are more, none is stopped and the answer says
// how many.
func (m *Module) pwcodeRestart(w http.ResponseWriter, r *http.Request) error {
	if codesessions.CrossSite(r) {
		return pwErr(403, "pw code is restarted from the Studio's own pages.")
	}
	b, err := reqbody.Read(r)
	if err != nil {
		return err
	}
	agreed, _ := jsonv.Num(b.M()["sessions"])
	client, _, err := m.pwcodeDaemon(r)
	if id := jsString(b.M()["conversation"]); id != "" {
		if c, cerr := m.ownPWChat(r, id); cerr == nil && c.PWCode != nil && c.PWCode.Relay {
			client, err = m.relayedDaemon(r, c.PWCode.Machine)
		}
	}
	if machine := jsString(b.M()["machine"]); machine != "" && machine != directMachine {
		client, err = m.relayedDaemon(r, machine)
	}
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	_, err = pwSites().Daemon.Restart(ctx, client, int(agreed))
	var live *pwcode.SessionsError
	if errors.As(err, &live) {
		return reqbody.OK(w, reqbody.O("restarted", false, "sessions", live.Sessions))
	}
	m.forgetPWCodeAvailability(userID(r))
	if err != nil {
		return m.plainReach(err, "pw code did not restart")
	}
	m.pw.mu.Lock()
	m.pw.relays = nil
	m.pw.mu.Unlock()
	return reqbody.OK(w, reqbody.O("restarted", true))
}

// relayedDaemon is the viewer's daemon on a machine the relay reaches, by
// pw ssh.
func (m *Module) relayedDaemon(r *http.Request, machine string) (pwcode.Client, error) {
	s := pwSites()
	if s == nil {
		return nil, pwErr(409, "pw code is not set up on this Studio.")
	}
	key, err := codesessions.ViewerKey(r, m.pf)
	if err != nil {
		return nil, err
	}
	seen, err := m.relaySeen(r, machine)
	if err != nil {
		return nil, err
	}
	if seen.cluster == "" {
		return nil, pwErr(409, "pw code there is on this Studio's platform.")
	}
	return s.Daemon.Remote(seen.cluster, key), nil
}
