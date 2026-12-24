package chat

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
	"github.com/parallelworks/activate-studio/server-go/internal/codesessions"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
	"github.com/parallelworks/activate-studio/server-go/internal/userlibs"
)

// Whether pw code on a machine is signed in to ACTIVATE (pwcode/signin.go),
// in the chat: said before a first message where the machines are picked,
// checked before each message is sent there, and said in place of the
// daemon's error when a turn fails for want of it. Only machines reached
// as a cluster are asked (the Studio's own cluster under sign-in, and the
// person's clusters): a computer connected to ACTIVATE by its own pw code
// is signed in by being connected.

// signInError is a message not sent because pw code where it would go is
// not signed in.
type signInError struct{ si pwcode.SignIn }

func (e *signInError) Error() string { return e.si.Message }

// clusterKinds are the platform's kinds of machine reached as a cluster.
var clusterKinds = map[string]bool{"existing": true, "cloud": true, "instance": true}

// machineCluster is the cluster (pw://owner/name) a platform machine is, or ""
// for one that is not reached as a cluster.
func machineCluster(mach *jsonv.Object) string {
	str := func(k string) string { return jsonv.String(jsonv.Path(mach, k)) }
	name := str("name")
	if !clusterKinds[str("kind")] || name == "" || strings.ContainsAny(name, "/ \t\n") {
		return ""
	}
	if owner := str("owner"); owner != "" && !strings.ContainsAny(owner, "/ \t\n") {
		return "pw://" + owner + "/" + name
	}
	return name
}

// signInCheckable says whether this Studio asks machines how their pw code
// stands: under sign-in, with the viewer's key, where agents are set up.
func (m *Module) signInCheckable(r *http.Request) (string, bool) {
	if pwSites() == nil || !m.A.Cfg.AuthEnabled() {
		return "", false
	}
	key := m.viewerPlatformKey(r)
	return key, key != ""
}

// machineSignIn is how pw code on cluster stands, for r's viewer, named
// name; Unknown where nothing is asked.
func (m *Module) machineSignIn(ctx context.Context, r *http.Request, cluster, name string, fresh bool) pwcode.SignIn {
	key, ok := m.signInCheckable(r)
	if !ok || cluster == "" {
		return pwcode.SignIn{State: pwcode.SignInUnknown, Machine: name}
	}
	return pwSites().Daemon.CheckSignIn(ctx, cluster, key, name, fresh)
}

// signInBefore is the check before a message goes to cluster: what is
// kept, and a fresh look where what is kept says it would not go. A
// message is never refused on a kept answer alone, so a sign-in made at
// the machine's terminal is found by sending again, and one that only a
// failed turn showed (a session holding an older sign-in than the machine
// has now) does not stop a new session. needs: the message goes to the
// machine over pw ssh for the first time, so one that cannot be reached
// is said to be just that.
func (m *Module) signInBefore(ctx context.Context, r *http.Request, cluster, name, id string, needs bool) error {
	asked := time.Now()
	si := m.machineSignIn(ctx, r, cluster, name, false)
	if (si.Blocks() || needs && si.Unreached) && si.CheckedAt.Before(asked) {
		si = m.machineSignIn(ctx, r, cluster, name, true)
	}
	if si.Blocks() {
		si.MachineID = id
		return &signInError{si}
	}
	if needs && si.Unreached {
		return &unreachedMachine{name: name, said: si.Detail}
	}
	return nil
}

// unreachedMachine is a message not sent because pw ssh does not get to
// the machine it would go to.
type unreachedMachine struct{ name, said string }

func (e *unreachedMachine) Error() string {
	return "The Studio cannot reach " + e.name + " now, so your message was not sent. Try again in a minute."
}

// signInNow is how long a page waits for a machine that has not been asked
// yet before it says it is being checked.
const signInNow = 300 * time.Millisecond

// signInWait is how long a listing waits for the machines' answers;
// later ones are kept for the next read.
const signInWait = 4 * time.Second

// annotateSignIns adds each cluster machine's sign-in to it (signIn), as
// far as the machines answer within wait, and as being checked past it;
// clusters maps a machine to the cluster it is.
func (m *Module) annotateSignIns(r *http.Request, machines []*jsonv.Object, clusters map[*jsonv.Object]string, wait time.Duration) {
	if _, ok := m.signInCheckable(r); !ok || len(clusters) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), wait)
	defer cancel()
	type answer struct {
		mach *jsonv.Object
		si   pwcode.SignIn
	}
	got := make(chan answer, len(clusters))
	asked := 0
	for _, mach := range machines {
		cluster := clusters[mach]
		// One that is off takes no chat: it is not asked.
		if st := jsonv.String(jsonv.Path(mach, "status")); cluster == "" || st != "" && st != "connected" {
			continue
		}
		// The cluster's name, as pw ssh and the chat's own message name
		// it: the Studio's own machine is listed by its host's name.
		name := firstNonEmpty(agentSiteName(cluster), jsonv.String(jsonv.Path(mach, "name")))
		asked++
		go func() {
			si := m.machineSignIn(ctx, r, cluster, name, false)
			si.MachineID = jsonv.String(jsonv.Path(mach, "id"))
			got <- answer{mach, si}
		}()
	}
	for range asked {
		a := <-got
		a.mach.Set("signIn", a.si)
	}
}

// ownCluster is the cluster the Studio drives the viewer's pw code on,
// "" without sign-in.
func (m *Module) ownCluster() string {
	if !m.A.Cfg.AuthEnabled() {
		return ""
	}
	return userlibs.HomeCluster()
}

// clusterFor is the cluster machine (an id from a listing, "studio" for
// the Studio's own) is, and its name.
func (m *Module) clusterFor(r *http.Request, machine string) (string, string, error) {
	if machine == "" || machine == directMachine {
		c := m.ownCluster()
		if c == "" {
			return "", "", pwErr(409, "This Studio does not reach piko as a cluster, so there is no sign-in to check.")
		}
		return c, agentSiteName(c), nil
	}
	if !pwcode.IsRouteID(machine) {
		return "", "", pwErr(400, "Not a machine.")
	}
	mach, err := codesessions.PlatformMachine(r, m.pf, machine)
	if err != nil {
		return "", "", err
	}
	c := machineCluster(mach)
	if c == "" {
		return "", "", pwErr(409, "That machine is connected to ACTIVATE by its own piko, which is signed in by being connected.")
	}
	return c, firstNonEmpty(jsonv.String(jsonv.Path(mach, "name")), agentSiteName(c)), nil
}

// reauthenticate has a session pw code made before the machine was signed
// in read the sign-in now there: a daemon builds a session's platform
// client once, when it makes it, so one made with no sign-in keeps no
// platform address until told. The daemon only reads its own credential
// store again; nothing is sent with it. Only the Studio's own machine is
// asked (the daemon refuses this from ACTIVATE's relay).
func (m *Module) reauthenticate(ctx context.Context, r *http.Request, c *conversations.Conversation) {
	l := c.PWCode
	if l == nil || l.Relay || l.Session == "" || l.Site != m.ownCluster() {
		return
	}
	t, err := m.pwcodeTarget(ctx, r, l)
	if err != nil {
		return
	}
	if err := pwcode.Reauthenticate(ctx, t.client, l.Session); err != nil {
		m.A.Log.Warn("piko chat: the session did not take the machine's sign-in", "session", l.Session, "err", err)
	}
}

// signInListing is the sign-ins kept for the viewer, the Studio's own
// machine first (asked when nothing is kept), for the status panel.
func (m *Module) signInListing(r *http.Request) []pwcode.SignIn {
	key, ok := m.signInCheckable(r)
	if !ok {
		return []pwcode.SignIn{}
	}
	d := pwSites().Daemon
	out := []pwcode.SignIn{}
	own := m.ownCluster()
	if own != "" {
		ctx, cancel := context.WithTimeout(r.Context(), signInWait)
		si := d.CheckSignIn(ctx, own, key, agentSiteName(own), false)
		si.MachineID = directMachine
		cancel()
		out = append(out, si)
	}
	for _, kept := range d.SignInsFor(key) {
		if kept.Cluster != own {
			out = append(out, kept.SignIn)
		}
	}
	return out
}

func (m *Module) pwcodeSignInRoutes(h func(pattern string, fn func(http.ResponseWriter, *http.Request) error)) {
	// The machines whose pw code sign-in the Studio knows of, for the
	// viewer.
	h("GET /api/chat/pwcode/signin", func(w http.ResponseWriter, r *http.Request) error {
		return reqbody.OK(w, reqbody.O("machines", m.signInListing(r)))
	})
	// How one machine stands now, without waiting for it: what is kept, or
	// that it is being checked, and a device sign-in that runs there. A
	// page asks as it opens, reloaded or not. offered says whether pw code
	// answers new chats for the viewer, so a page that has just signed them
	// in to ACTIVATE knows whether to go on to its sign-in.
	h("GET /api/chat/pwcode/signin/now", func(w http.ResponseWriter, r *http.Request) error {
		machine := firstNonEmpty(strings.TrimSpace(r.URL.Query().Get("machine")), directMachine)
		out := reqbody.O("signIn", nil, "device", nil, "offered", false)
		if _, ok := m.signInCheckable(r); !ok || machine == directMachine && m.ownCluster() == "" {
			return reqbody.OK(w, out)
		}
		cluster, name, err := m.clusterFor(r, machine)
		if err != nil {
			// Not a machine whose sign-in is checked.
			return reqbody.OK(w, out)
		}
		ctx, cancel := context.WithTimeout(r.Context(), signInNow)
		defer cancel()
		si := m.machineSignIn(ctx, r, cluster, name, false)
		si.MachineID = machine
		out.SetValue("signIn", si)
		out.SetValue("offered", m.eff().ChatEngine != engineStudio && m.pwcodeUnavailable(r.Context(), r) == "")
		if st, ok := pwSites().Daemon.DeviceState(cluster, m.viewerPlatformKey(r)); ok && st.Live() {
			out.SetValue("device", st)
		}
		return reqbody.OK(w, out)
	})
	// Check again: asks the machine afresh. A chat's session made there
	// before the sign-in reads it now.
	h("POST /api/chat/pwcode/signin/check", func(w http.ResponseWriter, r *http.Request) error {
		b, err := reqbody.Read(r)
		if err != nil {
			return err
		}
		body := struct{ Machine, Conversation string }{b.Str("machine"), b.Str("conversation")}
		if _, ok := m.signInCheckable(r); !ok {
			return pwErr(409, "This Studio does not check piko sign-ins: sign in with ACTIVATE first.")
		}
		cluster, name, err := m.clusterFor(r, strings.TrimSpace(body.Machine))
		if err != nil {
			return err
		}
		si := m.machineSignIn(r.Context(), r, cluster, name, true)
		si.MachineID = firstNonEmpty(strings.TrimSpace(body.Machine), directMachine)
		// A person's press: whether piko answers is asked afresh too.
		m.forgetPWCodeAvailability(userID(r))
		if si.State == pwcode.SignedIn && body.Conversation != "" {
			if c, err := m.ownPWChat(r, body.Conversation); err == nil && c.PWCode != nil && sameCluster(c.PWCode.Site, cluster) {
				m.reauthenticate(r.Context(), r, c)
			}
		}
		return reqbody.OK(w, si)
	})
}

// clusterOfTarget is the cluster a chat's own-machine target is reached
// as, "" for one not reached as a cluster (this computer).
func (m *Module) clusterOfTarget(t *pwTarget) string {
	if t == nil || t.relay || t.site == "" || t.site == agentsites.Local || !m.A.Cfg.AuthEnabled() {
		return ""
	}
	return t.site
}

// relayName is the name of the machine a relayed chat's session is on.
func relayName(l *conversations.PWCodeLink) string {
	if l == nil || !l.Relay {
		return ""
	}
	return firstNonEmpty(l.MachineName, strings.TrimPrefix(l.Site, "relay:"))
}
