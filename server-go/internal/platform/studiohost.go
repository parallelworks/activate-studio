package platform

import (
	"net/url"
	"os"
	"strings"
)

// NormalPlatformHost is a platform host as hosts are compared: lower case,
// without a scheme, a path or a trailing dot.
func NormalPlatformHost(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	if _, rest, ok := strings.Cut(h, "://"); ok {
		h = rest
	}
	if i := strings.IndexAny(h, "/?#"); i >= 0 {
		h = h[:i]
	}
	h = strings.TrimSuffix(h, ":443")
	return strings.TrimSuffix(h, ".")
}

// StudioHost is the host of the ACTIVATE platform the Studio itself uses,
// for its sign-ins, models and relays: the gateway's, which follows the
// Studio's pw CLI context, or that context's server where the gateway is
// no platform's. "" where it uses none.
func (p *Platform) StudioHost() string {
	if p.PlatformGateway() {
		return NormalPlatformHost(p.Host())
	}
	if i, ok := p.ReadStore().identity(p.ActiveContextName()); ok {
		return NormalPlatformHost(i.Server)
	}
	return ""
}

// StudioContext is the pw CLI context the Studio's own pw runs name: the
// one it uses, else the CLI's first on the Studio's platform, "" where the
// CLI has none on it.
func (p *Platform) StudioContext() string {
	s, host := p.ReadStore(), p.StudioHost()
	on := func(name string) bool {
		i, ok := s.identity(name)
		return ok && host != "" && NormalPlatformHost(i.Server) == host
	}
	if n := p.ActiveContextName(); on(n) {
		return n
	}
	if s != nil {
		for _, n := range s.Names {
			if on(n) {
				return n
			}
		}
	}
	return ""
}

// DaemonTarget is the flags that hold a pw code daemon the Studio starts to
// the Studio's platform, whatever the CLI's current context is then or
// later. A daemon keeps the flags it was started with.
func (p *Platform) DaemonTarget() []string {
	var args []string
	if c := p.StudioContext(); c != "" {
		args = append(args, "--context", c)
	} else if c := p.PWContext(); c != "" {
		args = append(args, "--context", c)
	}
	if h := p.StudioHost(); h != "" && p.httpsPlatform() {
		args = append(args, "--platform-host", h)
	}
	return args
}

// httpsPlatform is whether the Studio's platform is one pw reaches by its
// host name alone.
func (p *Platform) httpsPlatform() bool {
	if !p.PlatformGateway() {
		return p.StudioHost() != ""
	}
	u, err := url.Parse(p.Origin())
	return err == nil && u.Scheme == "https"
}

// ContextServers is the contexts in a pw CLI credentials file: each one's
// platform host by name, and which is current.
func ContextServers(file string) (map[string]string, string) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, ""
	}
	s := parseStore(b)
	if s == nil {
		return nil, ""
	}
	out := map[string]string{}
	for n, i := range s.Identities {
		out[n] = NormalPlatformHost(i.Server)
	}
	return out, s.CurrentIdentity
}
