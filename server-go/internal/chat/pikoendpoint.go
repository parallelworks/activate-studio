package chat

import (
	"context"
	"errors"
	"maps"
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/modelkeys"
	"github.com/parallelworks/activate-studio/server-go/internal/pikoinstall"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// studioEndpointForPiko is the Studio's own endpoint as piko can take it,
// on a Studio of one: the person's, as Settings keeps it.
// ACTIVATE is the platform's host and the gateway's origin, each with its
// port (pikoinstall.FromCred).
func (m *Module) studioEndpointForPiko() *pikoinstall.StudioEndpoint {
	if m.A.Cfg.AuthEnabled() || m.Keys == nil {
		return nil
	}
	p := platform.Of(m.A)
	e := pikoinstall.FromCred(m.Keys.ResolveEndpoint(modelkeys.SingleOwner), p.StudioHost(), p.Origin())
	if e != nil {
		e.Kept = m.Keys.KeepsOnDisk(modelkeys.SingleOwner)
	}
	return e
}

// endpointWindows is the context size the Studio's own endpoint gave each
// of its models in its list, as the assistant's list of models last read
// it (computeListing), and the endpoint's address then.
type endpointWindows struct {
	mu      sync.Mutex
	base    string
	windows map[string]int64
	read    bool
}

// noteEndpointWindows keeps the sizes a listing of the Studio's endpoint
// at base read, and gives piko's entry of it what changed (pikoinstall's
// SyncSizes, in the background): an entry handed over before the Studio
// gave sizes gets them as the list is first read after the start.
func (m *Module) noteEndpointWindows(base string, w map[string]int64) {
	m.endpointSizes.mu.Lock()
	same := m.endpointSizes.read && m.endpointSizes.base == base && maps.Equal(m.endpointSizes.windows, w)
	m.endpointSizes.base, m.endpointSizes.windows, m.endpointSizes.read = base, w, true
	m.endpointSizes.mu.Unlock()
	if same || m.A.Cfg.AuthEnabled() {
		return
	}
	if pk := pikoinstall.Of(m.A); pk.On() && pk.Handed() != "" {
		pk.SyncSizesLater()
	}
}

// endpointWindowsForPiko is the context size the Studio's endpoint gives
// each of its models, by model id, for piko's entry of it (pikoinstall's
// SyncSizes): as the Studio's own list of models last read it, at the
// address the endpoint has now. Nothing is asked of the endpoint here; an
// error where its list has not been read at that address since the start.
func (m *Module) endpointWindowsForPiko(context.Context) (map[string]int64, error) {
	if m.A.Cfg.AuthEnabled() || m.Keys == nil {
		return nil, errors.New("this Studio has no endpoint of its own")
	}
	cred := m.Keys.ResolveEndpoint(modelkeys.SingleOwner)
	if cred == nil || cred.Base() == "" {
		return nil, errors.New("this Studio has no endpoint of its own")
	}
	if cred.Endpoint != nil && len(cred.Endpoint.Models) > 0 {
		// Its models are set by hand: the list the Studio reads is not the
		// endpoint's, and says nothing of sizes.
		return nil, errors.New("the endpoint's models are set by hand")
	}
	m.endpointSizes.mu.Lock()
	defer m.endpointSizes.mu.Unlock()
	if !m.endpointSizes.read || m.endpointSizes.base != cred.Base() {
		return nil, errors.New("the endpoint's list of models is not read yet")
	}
	return maps.Clone(m.endpointSizes.windows), nil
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
