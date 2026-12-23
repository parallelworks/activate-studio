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
func (m *Module) removePikoEndpoint() {
	pk := pikoinstall.Of(m.A)
	if m.A.Cfg.AuthEnabled() || !pk.On() || pk.Handed() == "" {
		return
	}
	pk.RemoveHandedLater()
}
