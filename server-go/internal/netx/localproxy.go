package netx

import (
	"net/http"
	"net/url"
	"os"
	"strings"
)

// TransportProxy is http.ProxyFromEnvironment, except that with
// STUDIO_NO_PROXY_LOCAL=1 a host name without a dot goes direct: Windows'
// "<local>" proxy exception ("Don't use the proxy server for local
// addresses"), which the Windows app passes on from the system's setting and
// which NO_PROXY has no way to say. Without that variable it is
// http.ProxyFromEnvironment itself.
func TransportProxy(req *http.Request) (*url.URL, error) {
	if os.Getenv("STUDIO_NO_PROXY_LOCAL") == "1" && req != nil && req.URL != nil && simpleHost(req.URL.Hostname()) {
		return nil, nil
	}
	return http.ProxyFromEnvironment(req)
}

// simpleHost: a name with no dot, as "<local>" means it (an IPv4 address has
// dots, an IPv6 one colons).
func simpleHost(h string) bool {
	return h != "" && !strings.ContainsAny(h, ".:")
}

// Every client made from http.DefaultTransport, before Setup or after, takes
// the server's proxy rule.
func init() {
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		t.Proxy = TransportProxy
	}
}
