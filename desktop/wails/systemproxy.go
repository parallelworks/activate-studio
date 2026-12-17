package main

// The system's proxy for the server, as the Mac's run script gives it
// (deploy/mac/studio-run.sh, system_proxy): HTTPS_PROXY, HTTP_PROXY and
// NO_PROXY from the proxy the person set for the desktop, unless the
// environment or studio.env names a proxy itself, read again at each start
// of the server since a laptop changes networks. A proxy set by an automatic
// configuration (PAC) script is not followed, and the server's log says so.
// Windows keeps the setting in the registry (systemproxy_windows.go); here is
// what it means.

import (
	"fmt"
	"strconv"
	"strings"
)

// systemProxy is the desktop's proxy setting, as the server's environment
// names it: proxy URLs, the NO_PROXY list, whether names without a dot go
// direct ("<local>", which NO_PROXY cannot say: the server reads it as
// STUDIO_NO_PROXY_LOCAL, netx.TransportProxy), and a PAC script's address, for the
// log.
type systemProxy struct {
	HTTPS, HTTP, NoProxy, PAC string
	Local                     bool
}

// wininetProxy reads the per-user proxy Windows' Settings, Network & internet,
// Proxy writes (HKCU\Software\Microsoft\Windows\CurrentVersion\Internet
// Settings): ProxyEnable, ProxyServer ("host:port" for every protocol, or
// "http=host:port;https=host:port;..."), ProxyOverride (the exceptions, ';'
// between them) and AutoConfigURL. A SOCKS proxy is left out, as the Mac
// leaves it out.
func wininetProxy(enabled bool, server, override, autoConfigURL string) systemProxy {
	sp := systemProxy{PAC: strings.TrimSpace(autoConfigURL)}
	server = strings.TrimSpace(server)
	if !enabled || server == "" {
		return sp
	}
	if !strings.Contains(server, "=") {
		u := proxyURL(strings.TrimRight(server, "; "))
		sp.HTTPS, sp.HTTP = u, u
	} else {
		for _, part := range strings.Split(server, ";") {
			k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
			if !ok {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(k)) {
			case "https":
				sp.HTTPS = proxyURL(v)
			case "http":
				sp.HTTP = proxyURL(v)
			}
		}
	}
	if sp.HTTPS == "" && sp.HTTP == "" {
		return sp
	}
	no := []string{"localhost", "127.0.0.1", "::1"}
	for _, e := range strings.Split(override, ";") {
		if strings.EqualFold(strings.TrimSpace(e), "<local>") {
			sp.Local = true
		} else if v := noProxyEntry(e); v != "" {
			no = append(no, v)
		}
	}
	sp.NoProxy = strings.Join(no, ",")
	return sp
}

// proxyURL is a proxy address as HTTPS_PROXY takes it: http://host:port when
// the setting names no scheme.
func proxyURL(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || strings.Contains(v, "://") {
		return v
	}
	return "http://" + v
}

// noProxyEntry is one of Windows' proxy exceptions as a NO_PROXY entry, or ""
// for one NO_PROXY cannot say: "*.example.com" is ".example.com", as on the
// Mac; "10.*" and "192.168.1.*" are the networks 10.0.0.0/8 and
// 192.168.1.0/24; "<local>" (names without a dot, systemProxy.Local) and
// other wildcards have no NO_PROXY form.
func noProxyEntry(e string) string {
	e = strings.TrimSpace(e)
	switch {
	case e == "" || strings.EqualFold(e, "<local>"):
		return ""
	case e == "*":
		return e
	case strings.HasPrefix(e, "*."):
		e = e[1:]
	}
	if !strings.Contains(e, "*") {
		return e
	}
	// An address with its last parts left open: a.*, a.b.*, a.b.c.*, with
	// any further .* after them.
	parts := strings.Split(e, ".")
	if len(parts) > 4 {
		return ""
	}
	var fixed []string
	for i, p := range parts {
		if p == "*" {
			for _, rest := range parts[i:] {
				if rest != "*" {
					return ""
				}
			}
			break
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || n > 255 {
			return ""
		}
		fixed = append(fixed, strconv.Itoa(n))
	}
	if len(fixed) == 0 || len(fixed) == 4 {
		return ""
	}
	bits := 8 * len(fixed)
	for len(fixed) < 4 {
		fixed = append(fixed, "0")
	}
	return fmt.Sprintf("%s/%d", strings.Join(fixed, "."), bits)
}

// applySystemProxy gives the server the system's proxy, as studio-run.sh's
// serve() does: only when neither the inherited environment nor studio.env
// names a proxy, and NO_PROXY only when neither names that. It returns the
// PAC script's address when the system's setting has one and was consulted,
// for the log; "" otherwise.
func applySystemProxy(e *envList, sp systemProxy) string {
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		if v, _ := e.get(k); v != "" {
			return ""
		}
	}
	if sp.HTTPS != "" {
		e.set("HTTPS_PROXY", sp.HTTPS)
	}
	if sp.HTTP != "" {
		e.set("HTTP_PROXY", sp.HTTP)
	}
	if sp.NoProxy != "" {
		a, _ := e.get("NO_PROXY")
		b, _ := e.get("no_proxy")
		if a == "" && b == "" {
			e.set("NO_PROXY", sp.NoProxy)
			if sp.Local {
				e.set("STUDIO_NO_PROXY_LOCAL", "1")
			}
		}
	}
	return sp.PAC
}

// pacNote is the log's line for a proxy set by a PAC script, the Mac's words.
func pacNote(pac string) string {
	return "the system's proxy is set by an automatic configuration file (" + pac + "), which the Studio does not follow; set HTTPS_PROXY in studio.env if it cannot reach the internet"
}
