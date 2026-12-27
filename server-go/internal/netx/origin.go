package netx

import (
	"net/url"
	"strings"
)

// Origin is where an http or https address goes: its scheme, its host name
// (lower case, without a trailing dot) and its port (the scheme's own where
// none is given).
type Origin struct{ Scheme, Host, Port string }

// OriginOf is raw's Origin. It is false for an empty or unparsable address,
// one with a user part, one with no host, and any scheme but http and https.
func OriginOf(raw string) (Origin, bool) {
	if strings.TrimSpace(raw) == "" {
		return Origin{}, false
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" {
		return Origin{}, false
	}
	o := Origin{Scheme: strings.ToLower(u.Scheme), Host: strings.TrimSuffix(strings.ToLower(u.Hostname()), "."), Port: u.Port()}
	if o.Host == "" {
		return Origin{}, false
	}
	switch o.Scheme {
	case "https":
		if o.Port == "" {
			o.Port = "443"
		}
	case "http":
		if o.Port == "" {
			o.Port = "80"
		}
	default:
		return Origin{}, false
	}
	return o, true
}

// SameOrigin is whether addr is at origin: both are http or https addresses
// (OriginOf) whose schemes, host names and ports are the same. An empty or
// unparsable origin matches nothing; no prefix of a string is compared.
func SameOrigin(addr, origin string) bool {
	a, ok := OriginOf(addr)
	if !ok {
		return false
	}
	o, ok := OriginOf(origin)
	return ok && a == o
}

// KeepsCredential is whether a credential sent to from goes on to to, a
// redirect from it: where to is at from's origin (SameOrigin), or has from's
// host name and goes from http on port 80 to https on port 443, the move a
// site makes to TLS. Any other hop, https to http on one host, another port,
// a subdomain or either address not http or https, goes without it.
func KeepsCredential(from, to string) bool {
	f, ok := OriginOf(from)
	if !ok {
		return false
	}
	t, ok := OriginOf(to)
	if !ok {
		return false
	}
	if f == t {
		return true
	}
	return f.Host == t.Host && f.Scheme == "http" && f.Port == "80" && t.Scheme == "https" && t.Port == "443"
}
