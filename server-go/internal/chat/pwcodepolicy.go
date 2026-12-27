package chat

import (
	"errors"
	"net/http"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
	"github.com/parallelworks/activate-studio/server-go/internal/sessions"
)

// This computer's piko limit, read and changed from Settings, piko: the
// widest mode piko takes from the Studio or ACTIVATE (its remote ceiling,
// remoteControl.maxPermissionMode in the person's piko settings file) and
// whether ACTIVATE may start sessions here (remoteControl.start). piko
// reads that file at each request, and the account's daemon and the
// endpoint daemon read the same one (the person's HOME), so one answer
// holds for both: it is asked of the daemon this computer's chats run in.
//
// Only on a Studio of one, where the Studio runs as the person whose
// computer it is: on a Studio several people use each person's piko runs
// on their own machine and is set there. A change comes only from this
// Studio's own pages (same origin, no token), never from a tool or another
// site, and never on a machine whose administrator sets the limit
// (managed). Bypass permissions is allowed only with confirm, after the
// page has said what it means. The Studio changes nothing here by itself.

// policyModes is the limits a person may pick, narrowest first.
var policyModes = []string{"read-only", "accept-edits", "auto", "bypass-permissions"}

// policySharedWhy is why a Studio several people use changes no limit.
const policySharedWhy = "On a Studio several people use, each person's piko sets its own limit: in piko, run /settings."

// policyRoutes: this computer's piko limit, read and changed.
func (m *Module) policyRoutes(h func(pattern string, fn func(http.ResponseWriter, *http.Request) error)) {
	h("GET /api/chat/pwcode/policy", m.policyGet)
	h("PATCH /api/chat/pwcode/policy", m.policyPatch)
	h("POST /api/chat/pwcode/policy/start", m.policyStart)
}

// policyDaemon is the daemon this computer's chats run in, and its name for
// the page ("account" or "endpoint"): the endpoint daemon where piko
// answers with an endpoint and no sign-in, else this host's daemon. Where
// that does not answer and the endpoint daemon runs, the endpoint daemon.
// Nothing is started (start: a change the person pressed starts the one
// the chats would use).
func (m *Module) policyDaemon(r *http.Request, start bool) (pwcode.Client, string, error) {
	s := pwSites()
	if s == nil || s.Daemon == nil {
		return nil, "", pwErr(409, "piko is not set up on this Studio.")
	}
	if m.endpointOnlyHere(r) {
		if start {
			if _, err := s.Daemon.EnsureEndpoint(r.Context()); err != nil {
				return nil, "", pwErr(409, "piko did not start: "+apiMessage(err))
			}
		}
		return s.Daemon.Endpoint(), "endpoint", nil
	}
	if err := m.localPWCodeRefused(); err != nil {
		return nil, "", err
	}
	if s.Daemon.Status(r.Context(), s.Daemon.Local()) != nil {
		return s.Daemon.Local(), "account", nil
	}
	if s.Daemon.EndpointsOn() && s.Daemon.Status(r.Context(), s.Daemon.Endpoint()) != nil {
		return s.Daemon.Endpoint(), "endpoint", nil
	}
	if start {
		if _, err := s.Daemon.EnsureDaemon(r.Context()); err != nil {
			return nil, "", pwErr(409, "piko did not start: "+apiMessage(err))
		}
	}
	return s.Daemon.Local(), "account", nil
}

// policyAnswer is what the page is told of piko's answer v, or of err.
func policyAnswer(v any, err error, daemon string) map[string]any {
	o := map[string]any{"daemon": daemon, "modes": policyModes}
	var de *pwcode.DaemonError
	switch {
	case err == nil:
		p := jsonv.Obj(v)
		o["policy"] = p
		if jsonv.Truthy(jsonv.Path(p, "managed")) {
			o["managed"] = true
		}
	case errors.As(err, &de) && de.Status == http.StatusNotFound:
		// A pw older than the route: piko's own /settings sets it.
		o["missing"] = "This pw is older than the Studio's piko settings. Update piko above, or in piko run /settings."
	case errors.As(err, &de) && de.Code == "machine_managed":
		o["managed"] = true
	case errors.As(err, &de) && de.NotStarted:
		// The Studio starts none here: why, as the chat says it.
		o["unread"] = de.Message
	case errors.As(err, &de) && de.Unreached && !de.Late:
		// No daemon runs yet (piko just installed, no chat so far): the
		// page offers to start the one the chats would use.
		o["stopped"] = "piko is not running yet, so its limit is not shown."
	default:
		o["unread"] = apiMessage(err)
	}
	return o
}

func (m *Module) policyGet(w http.ResponseWriter, r *http.Request) error {
	if m.A.Cfg.AuthEnabled() {
		return reqbody.OK(w, reqbody.O("shared", policySharedWhy))
	}
	c, daemon, err := m.policyDaemon(r, false)
	if err != nil {
		return reqbody.OK(w, reqbody.O("unread", apiMessage(err), "modes", policyModes))
	}
	v, err := c.Call(r.Context(), http.MethodGet, "/v1/remote-policy", nil, 0)
	return reqbody.OK(w, policyAnswer(v, err, daemon))
}

// policyStart starts the daemon this computer's chats would use, where
// none runs yet, and answers its limit: Settings, piko's Start piko, so the
// limit can be set right after the install, before any chat.
func (m *Module) policyStart(w http.ResponseWriter, r *http.Request) error {
	if m.A.Cfg.AuthEnabled() {
		return pwErr(403, policySharedWhy)
	}
	if why := policyFromPage(r); why != "" {
		return pwErr(403, why)
	}
	c, daemon, err := m.policyDaemon(r, true)
	if err != nil {
		return err
	}
	m.A.Log.Info("piko: started from Settings, piko to read this computer's limit", "daemon", daemon)
	v, err := c.Call(r.Context(), http.MethodGet, "/v1/remote-policy", nil, 0)
	return reqbody.OK(w, policyAnswer(v, err, daemon))
}

// policyFromPage says why r is not a change the person made on this
// Studio's own page: another site's page, a request with no page behind it
// (a tool, a script), or one that carries a token. The server has already
// refused a request that is not at one of the Studio's own addresses
// (sessions.Own); one it answered only in warn mode is held to the rule
// before that check (sessions.WarnedFromOwnPage).
func policyFromPage(r *http.Request) string {
	if f := r.Header.Get("Sec-Fetch-Site"); f != "" && f != "same-origin" {
		return "piko's limit is changed only on this Studio's own pages."
	}
	if r.Header.Get("Authorization") != "" || !sessions.SameOrigin(r) {
		return "piko's limit is changed only on this Studio's own pages."
	}
	if !sessions.WarnedFromOwnPage(r) {
		return policyOwnAddress
	}
	return ""
}

// policyOwnAddress is why a warned request changes no limit.
const policyOwnAddress = "piko's limit is changed only from the Studio's own address. In piko, run /settings."

func (m *Module) policyPatch(w http.ResponseWriter, r *http.Request) error {
	if m.A.Cfg.AuthEnabled() {
		return pwErr(403, policySharedWhy)
	}
	if why := policyFromPage(r); why != "" {
		m.A.Log.Warn("piko: a change of this computer's limit was refused", "why", "not from the Studio's page", "origin", r.Header.Get("Origin"), "fetchSite", r.Header.Get("Sec-Fetch-Site"))
		return pwErr(403, why)
	}
	b, err := reqbody.Read(r)
	if err != nil {
		return pwErr(400, apiMessage(err))
	}
	patch := jsonv.NewObject()
	mode := strings.TrimSpace(b.Str("maxPermissionMode"))
	if b.Has("maxPermissionMode") {
		if !containsStr(policyModes, mode) {
			return pwErr(400, "The limit is one of "+strings.Join(policyModes, ", ")+".")
		}
		if mode == "bypass-permissions" && b.Get("confirm") != true {
			return pwErr(409, "Bypass permissions lets piko run every command without asking: confirm it on the page.")
		}
		patch.Set("maxPermissionMode", mode)
	}
	if b.Has("start") {
		on, ok := b.Get("start").(bool)
		if !ok {
			return pwErr(400, "start is true or false.")
		}
		patch.Set("start", on)
	}
	if patch.Len() == 0 {
		return pwErr(400, "Nothing to change: send maxPermissionMode or start.")
	}
	c, daemon, err := m.policyDaemon(r, true)
	if err != nil {
		return err
	}
	// Read first: a managed machine is refused by piko too, and said so
	// here in the Studio's words.
	if v, err := c.Call(r.Context(), http.MethodGet, "/v1/remote-policy", nil, 0); err == nil && jsonv.Truthy(jsonv.Path(v, "managed")) {
		return pwErr(403, "This computer's administrator sets piko's limit, so it is not changed here.")
	}
	v, err := c.Call(r.Context(), http.MethodPatch, "/v1/remote-policy", patch, 0)
	if err != nil {
		var de *pwcode.DaemonError
		switch {
		case errors.As(err, &de) && de.Status == http.StatusNotFound:
			return pwErr(409, "This pw is older than the Studio's piko settings. Update piko under Settings, piko, or in piko run /settings.")
		case errors.As(err, &de) && de.Code == "machine_managed":
			return pwErr(403, "This computer's administrator sets piko's limit, so it is not changed here.")
		}
		return pwErr(409, "piko did not take the change: "+apiMessage(err))
	}
	m.forgetHere()
	attrs := []any{"daemon", daemon}
	for _, k := range patch.Keys() {
		attrs = append(attrs, k, jsonv.Path(patch, k))
	}
	m.A.Log.Info("piko: this computer's limit was changed on the Studio's page", attrs...)
	return reqbody.OK(w, policyAnswer(v, nil, daemon))
}

// forgetHere drops what piko last said of itself for every viewer, so the
// next read of this computer's record (its limits) asks it again.
func (m *Module) forgetHere() {
	m.pw.mu.Lock()
	m.pw.here = nil
	m.pw.mu.Unlock()
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
