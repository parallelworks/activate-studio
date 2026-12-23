package chat

import (
	"context"

	"github.com/parallelworks/activate-studio/server-go/internal/modelkeys"
	"github.com/parallelworks/activate-studio/server-go/internal/pikoinstall"
)

// studioEndpointForPiko is the Studio's own endpoint as piko can take it,
// on a Studio of one: the person's, as Settings keeps it.
func (m *Module) studioEndpointForPiko() *pikoinstall.StudioEndpoint {
	if m.A.Cfg.AuthEnabled() || m.Keys == nil {
		return nil
	}
	return pikoinstall.FromCred(m.Keys.ResolveEndpoint(modelkeys.SingleOwner))
}

// followPikoEndpoint makes the entry the Studio gave piko what the Studio's
// endpoint is now: a key changed here is changed for piko too.
func (m *Module) followPikoEndpoint() {
	pk := pikoinstall.Of(m.A)
	if m.A.Cfg.AuthEnabled() || !pk.On() || pk.Handed() == "" {
		return
	}
	if err := pk.Follow(context.Background(), m.studioEndpointForPiko()); err != nil {
		m.A.Log.Warn("piko: its entry of the Studio's endpoint did not follow it", "error", err)
	}
}
