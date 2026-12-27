package chat

import (
	"net/http"
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// This computer's machine record (ownMachine) carries the limits of its
// piko: the widest mode it takes from the Studio (remoteMaxPermissionMode)
// and the modes it knows (permissionModes). They are read from the daemon
// this computer's chats run in. Where piko answers with an endpoint and no
// sign-in (endpointOnlyHere), and for a chat on an endpoint, that is the
// endpoint daemon (pwcodeendpoint.go); a record read from the account's
// daemon there named no limits, and the mode list stopped at Accept edits,
// the package's guess for a machine that names none. The endpoint daemon
// runs this computer's pw in the person's own HOME, with the same settings
// file, so its limits are this computer's.

// ownStatus is the status of this computer's piko for the viewer, and the
// host it names: the endpoint daemon's for a chat on an endpoint or where
// piko answers with an endpoint and no sign-in, else the viewer's
// daemon's. nil where none answered, which is logged; nothing of it is
// kept, so the page's next read asks again.
func (m *Module) ownStatus(r *http.Request, onEndpoint bool) (any, string) {
	st, host := m.ownStatusRead(r, onEndpoint)
	// Its limit is the last one known, should piko not answer at a start
	// or a mode change (pwcodelimitnow.go).
	if o, ok := st.(*jsonv.Object); ok {
		m.noteLimit(r, o)
	}
	return st, host
}

// ownStatusRead is ownStatus, read.
func (m *Module) ownStatusRead(r *http.Request, onEndpoint bool) (any, string) {
	if onEndpoint || m.endpointOnlyHere(r) {
		st := m.endpointStatus(r)
		if st == nil {
			m.limitsUnread("the endpoint daemon did not answer")
			return nil, ""
		}
		m.limitsUnread("")
		return st, jsonv.String(jsonv.Path(st, "hostname"))
	}
	h, err := m.pwcodeHereCached(r.Context(), r)
	if err != nil || h == nil {
		why := "piko did not answer"
		if err != nil {
			why = err.Error()
		}
		return m.endpointLimits(r, why)
	}
	m.limitsUnread("")
	return h.status, h.hostname
}

// endpointLimits is the endpoint daemon's status where the account's
// daemon gave none (why): signed in, with no network to the platform or a
// start refused. The endpoint daemon runs this computer's pw with the same
// settings file. It is asked only where it runs already, and not started for
// this; nil, logged with why, where it gives none either.
func (m *Module) endpointLimits(r *http.Request, why string) (any, string) {
	if st := m.endpointStatus(r); st != nil {
		m.limitsUnread("")
		return st, jsonv.String(jsonv.Path(st, "hostname"))
	}
	m.limitsUnread(why)
	return nil, ""
}

// endpointStatus is the endpoint daemon's status, nil where it does not
// run here (a Studio several people use, piko's install off) or did not
// answer. Asking does not start it (pwcode.Service.Status).
func (m *Module) endpointStatus(r *http.Request) *jsonv.Object {
	s := pwSites()
	if s == nil || s.Daemon == nil || m.A.Cfg.AuthEnabled() || !s.Daemon.EndpointsOn() {
		return nil
	}
	return s.Daemon.Status(r.Context(), s.Daemon.Endpoint())
}

// unreadWhy is the last reason this computer's limits went unread, so each
// is logged once, not at every read of the page.
var unreadWhy struct {
	sync.Mutex
	why string
}

// limitsUnread logs why this computer's piko gave no limits, once for each
// reason; "" marks them read again.
func (m *Module) limitsUnread(why string) {
	unreadWhy.Lock()
	same := unreadWhy.why == why
	unreadWhy.why = why
	unreadWhy.Unlock()
	if same || why == "" {
		return
	}
	m.A.Log.Warn("piko: this computer's limits were not read, so the mode list is short until piko answers", "err", why)
}
