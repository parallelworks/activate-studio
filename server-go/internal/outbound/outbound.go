// Package outbound decides what the Studio's server signs in with at an
// address it reaches for a person, such as the voice service Settings
// name, so each feature that takes an address does it the same way:
//
//   - a service on this computer (a loopback address): nothing;
//   - an ACTIVATE endpoint the person may open: their own ACTIVATE
//     credential, as a bearer;
//   - any other https service: the access token or header an administrator
//     stored for that address (store.go);
//   - anything else: nothing.
//
// ACTIVATE's session proxy stands before every endpoint
// (https://<name>.<sessions domain>). It sends a request without a sign-in
// to its sign-in page, and passes on one with the person's credential,
// WebSockets included, after taking the credential off; the service behind
// it gets a signed token that names the person (X-PW-User-Token) instead.
//
// Any site can send a redirect to a sign-in page, so a redirect never gets
// the credential: the platform itself must list the address among the
// sessions the person may open, theirs or shared with them.
package outbound

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/sessions"
)

// Kind is where a credential comes from.
type Kind string

const (
	None     Kind = ""
	Activate Kind = "activate" // the person's ACTIVATE credential
	Stored   Kind = "stored"   // what an administrator stored for the address
)

// Credential is the header a request to an address carries, if any.
type Credential struct {
	Kind          Kind
	Header, Value string

	lookup lookup // what asking for the person's ACTIVATE credential found
	err    error  // why the platform could not be asked
}

// lookup is what asking for the person's ACTIVATE credential found, where
// it is not used.
type lookup int

const (
	notAsked lookup = iota
	noKey           // they have none here
	refused         // the platform does not accept theirs
	failed          // the platform could not be asked
	unlisted        // the platform does not list the address for them
)

// Set puts the credential on a request's headers.
func (c Credential) Set(h http.Header) {
	if c.Header != "" {
		h.Set(c.Header, c.Value)
	}
}

// NeedsActivate says an address asks for an ACTIVATE sign-in that the
// Studio does not have for the person, or that the platform at Host no
// longer accepts. The page offers to connect ACTIVATE in place.
type NeedsActivate struct {
	Host    string
	Message string
}

func (e *NeedsActivate) Error() string { return e.Message }

// Outbound decides for one Studio.
type Outbound struct {
	P     *platform.Platform
	Store *Store
}

// Of is a's.
func Of(a *app.App) *Outbound {
	return &Outbound{P: platform.Of(a), Store: NewStore(a.Cfg.IndexBase)}
}

// For is the credential for a request to target for the person r is from.
func (o *Outbound) For(r *http.Request, target *url.URL) Credential {
	if target.Scheme != "https" || Loopback(target.Host) {
		return Credential{}
	}
	return o.orStored(o.activate(r, target), target)
}

// orStored is c, else what an administrator stored for target.
func (o *Outbound) orStored(c Credential, target *url.URL) Credential {
	if c.Kind == None && o.Store != nil {
		if h, v, ok := o.Store.Get(target); ok {
			return Credential{Kind: Stored, Header: h, Value: v, lookup: c.lookup, err: c.err}
		}
	}
	return c
}

// ForKey is For with the person's ACTIVATE key given, as a tool that runs
// with it has it, in place of the one the request's viewer has; "" for
// none. The rule is For's.
func (o *Outbound) ForKey(ctx context.Context, key string, target *url.URL) Credential {
	if target.Scheme != "https" || Loopback(target.Host) {
		return Credential{}
	}
	return o.orStored(o.activateKey(ctx, key, target), target)
}

// activate is the person's ACTIVATE credential, where the platform lists
// target among the sessions they may open.
func (o *Outbound) activate(r *http.Request, target *url.URL) Credential {
	v, err := o.P.ViewerOf(r)
	if err != nil {
		return Credential{lookup: failed, err: err}
	}
	if !o.P.PlatformAvailable(v) {
		return Credential{lookup: noKey}
	}
	key, _ := o.P.KeyFor(v)
	return o.activateKey(r.Context(), key, target)
}

// activateKey is key as a bearer, where the platform lists target among
// the sessions key's account may open.
func (o *Outbound) activateKey(ctx context.Context, key string, target *url.URL) Credential {
	if key == "" {
		return Credential{lookup: noKey}
	}
	rows, err := sessions.List(ctx, o.P, key)
	if err != nil {
		var ke *apierr.Error
		if errors.As(err, &ke) && ke.Status == http.StatusConflict {
			return Credential{lookup: refused}
		}
		return Credential{lookup: failed, err: err}
	}
	for _, s := range rows {
		if serves(s, target, o.P.Host()) {
			return Credential{Kind: Activate, Header: "Authorization", Value: "Bearer " + key}
		}
	}
	return Credential{lookup: unlisted}
}

// serves is whether s is the session at target: one with a host of its own
// by that host, one without by its path on the platform.
func serves(s *sessions.SessionRow, target *url.URL, platformHost string) bool {
	u, err := url.Parse(s.URL)
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, target.Host) {
		return false
	}
	if s.OwnHost {
		return true
	}
	at := strings.TrimRight(u.Path, "/")
	return strings.EqualFold(u.Host, platformHost) && at != "" && (target.Path == at || strings.HasPrefix(target.Path, at+"/"))
}

// Redirected says why target answered a request that carried c with the
// redirect res in place of an answer of its own: mostly that it is an
// ACTIVATE endpoint and the request had no sign-in it takes
// (*NeedsActivate). A redirect is never followed.
func (o *Outbound) Redirected(target *url.URL, c Credential, res *http.Response) error {
	to, err := res.Location()
	if err != nil {
		return platform.KbError(502, target.Host+" answers with a redirect. Check the address.")
	}
	if target.Scheme == "http" && to.Scheme == "https" && strings.EqualFold(to.Hostname(), target.Hostname()) {
		return platform.KbError(502, "The address starts with https://, not http://.")
	}
	ours := o.P.Host()
	if !to.Query().Has("sessionRedirect") && !strings.EqualFold(to.Host, ours) {
		return platform.KbError(502, target.Host+" sends requests on to "+to.Host+". Check the address.")
	}
	switch {
	case target.Scheme != "https":
		return platform.KbError(502, target.Host+" is an ACTIVATE endpoint: its address must start with https://.")
	case c.Kind == Activate || c.lookup == refused:
		return &NeedsActivate{Host: ours, Message: "ACTIVATE (" + ours + ") did not accept your sign-in or API key for " + target.Host + ". Connect ACTIVATE again."}
	case c.lookup == failed:
		return platform.KbError(502, "This Studio could not ask ACTIVATE whether you may open "+target.Host+": "+c.err.Error())
	case !strings.EqualFold(to.Host, ours) && (c.lookup != noKey || o.P.AuthEnabled()):
		return platform.KbError(502, target.Host+" is an ACTIVATE endpoint on "+to.Host+", and this Studio signs in to "+ours+".")
	case c.lookup == noKey:
		return &NeedsActivate{Host: to.Host, Message: target.Host + " is an ACTIVATE endpoint, and this Studio has no ACTIVATE sign-in or API key of yours to open it with. Connect ACTIVATE to use it."}
	}
	return platform.KbError(502, target.Host+" is an ACTIVATE endpoint that "+ours+" does not list for you, so this Studio does not send it your sign-in. Check the address, and that the service is running.")
}

// Loopback is whether host (with or without a port) names this computer.
func Loopback(host string) bool {
	h := host
	if x, _, err := net.SplitHostPort(host); err == nil {
		h = x
	}
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
