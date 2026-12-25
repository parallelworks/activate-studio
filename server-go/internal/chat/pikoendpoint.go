package chat

import (
	"github.com/parallelworks/activate-studio/server-go/internal/modelkeys"
	"github.com/parallelworks/activate-studio/server-go/internal/pikoinstall"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// studioEndpointForPiko is the Studio's own endpoint as piko can take it,
// on a Studio of one: the person's, as Settings keeps it.
func (m *Module) studioEndpointForPiko() *pikoinstall.StudioEndpoint {
	if m.A.Cfg.AuthEnabled() || m.Keys == nil {
		return nil
	}
	p := platform.Of(m.A)
	e := pikoinstall.FromCred(m.Keys.ResolveEndpoint(modelkeys.SingleOwner), p.StudioHost(), hostOf(p.GatewayBase()))
	if e != nil {
		e.Kept = m.Keys.KeepsOnDisk(modelkeys.SingleOwner)
	}
	return e
}

// followPikoEndpoint makes the entry the Studio gave piko what the Studio's
// endpoint is now, after the change and in the background: a key changed
// here is changed for piko too. An endpoint the Studio cannot read now is
// left as piko has it.
func (m *Module) followPikoEndpoint() {
	pk := pikoinstall.Of(m.A)
	if m.A.Cfg.AuthEnabled() || !pk.On() || pk.Handed() == "" {
		return
	}
	pk.FollowLater(m.studioEndpointForPiko)
}

// linkedEndpointURL is the endpoint and address the chat whose session is
// session keeps in its link: what the endpoint daemon's sends are compared
// with where the addresses kept beside it are lost.
func (m *Module) linkedEndpointURL(session string) (name, u string) {
	for _, c := range m.Conv.List() {
		if l := c.PWCode; l != nil && l.Session == session && l.Endpoint != "" {
			return l.Endpoint, l.EndpointURL
		}
	}
	return "", ""
}

// removePikoEndpoint takes away the entry the Studio gave piko, on the
// person's own removal of the Studio's endpoint.
// pikoNoKey is what a chat on endpoint name says when piko could not read
// its key, and whether the Studio handed it over (then it can give it
// again).
func (m *Module) pikoNoKey(name string) (string, bool) {
	ours := false
	if list, err := pikoinstall.Of(m.A).Endpoints(); err == nil {
		for _, e := range list {
			ours = ours || e.Name == name && e.Ours
		}
	}
	return pikoinstall.NoKey(name, ours), ours
}

// pikoModelGone is what a chat says for a reply on model of piko's entry
// name that the endpoint does not serve: the sentence first, then, where
// the entry's list of models is fixed, where to change it.
func (m *Module) pikoModelGone(name, model string) string {
	said := pikoinstall.ModelGoneSaid(model, name)
	if list, err := pikoinstall.Of(m.A).Endpoints(); err == nil {
		for _, e := range list {
			if e.Name == name {
				if line := pikoinstall.FixedLine(e, model); line != "" {
					said += "\n\n" + line
				}
			}
		}
	}
	return said
}

func (m *Module) removePikoEndpoint() {
	pk := pikoinstall.Of(m.A)
	if m.A.Cfg.AuthEnabled() || !pk.On() || pk.Handed() == "" {
		return
	}
	pk.RemoveHandedLater()
}
