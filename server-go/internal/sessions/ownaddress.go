package sessions

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

// FromOwnAddress is whether a request comes from a page the Studio served at
// an address of its own, by the request's Origin alone: an IP address,
// localhost or a name under .localhost (the app windows on Linux, macOS and
// Windows load the page from 127.0.0.1), or the host of selfURL
// (STUDIO_SELF_URL), where it is set. Host and X-Forwarded-Host are not
// consulted. A request without an Origin is not from such a page. For the
// routes that change what this computer allows, beside SameOrigin.
func FromOwnAddress(r *http.Request, selfURL string) bool {
	o := r.Header.Get("Origin")
	if o == "" || o == "null" {
		return false
	}
	u, err := url.Parse(o)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || net.ParseIP(host) != nil {
		return true
	}
	if s, err := url.Parse(strings.TrimSpace(selfURL)); err == nil && s.Hostname() != "" {
		return strings.EqualFold(strings.TrimSuffix(s.Hostname(), "."), host)
	}
	return false
}
