package platform

import (
	"net"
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

// CLIHost is what pw's --platform-host names for the platform at base, a
// gateway or platform address. Where base is https it is its host with its
// port (none for 443), which every pw the Studio takes (from v8.3.0)
// reaches as it is, so a platform on another port is reached there and not
// on 443. Where base is not https it is the host name alone, as before:
// pw reaches a platform over TLS only. DaemonTarget leaves the flag out
// for such a platform, since a daemon is started with a context of the
// Studio's platform and takes its server from it; a command run with a
// person's key keeps naming the host instead, since pw with a key and no
// flag goes to the key's own platform, or the CLI's current context,
// which can be another. "" where base has no host.
func CLIHost(base string) string {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Hostname() == "" {
		return ""
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if port := u.Port(); strings.EqualFold(u.Scheme, "https") && port != "" && port != "443" {
		return net.JoinHostPort(host, port)
	}
	if strings.Contains(host, ":") {
		return "[" + host + "]"
	}
	return host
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
// later. A daemon keeps the flags it was started with. Its context is
// NoKeyContext's; where pw has no context at all it is PWContext, as
// before, and where pw has contexts and none is on the Studio's platform,
// *SignedInElsewhere, and nothing is started, unless PW_API_KEY in the
// Studio's environment, which the daemon inherits, signs it in instead.
func (p *Platform) DaemonTarget() ([]string, error) { return p.DaemonTargetWith("") }

// DaemonTargetWith is DaemonTarget for a daemon started with key as its
// PW_API_KEY ("" for none), which signs it in as one in the Studio's
// environment does: the key saved under Settings, Accounts, which the
// Studio gives its own daemon.
func (p *Platform) DaemonTargetWith(key string) ([]string, error) {
	var args []string
	c, err := p.NoKeyContext()
	if err != nil && p.envPWKey() == "" && key == "" {
		return nil, err
	}
	if err == nil && c == "" {
		c = p.PWContext()
	}
	if c != "" {
		args = append(args, "--context", c)
	}
	if h := p.StudioHost(); h != "" && p.httpsPlatform() {
		args = append(args, "--platform-host", h)
	}
	return args, nil
}

// ScreenTarget is the flags a piko screen the Studio opens on one of its
// daemons on this computer is given (pw code in a terminal, which signs in
// for itself): the daemon's own, DaemonTarget's, so piko's header names the
// platform the chat runs on and not the CLI's current context. Only where
// they name a context: --platform-host by itself would send the current
// context's sign-in, another platform's, to the Studio's host, so a daemon
// that runs on a key alone gives the screen none. No key is in them.
func (p *Platform) ScreenTarget() []string {
	args, err := p.DaemonTarget()
	if err != nil || len(args) < 2 || args[0] != "--context" {
		return nil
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
