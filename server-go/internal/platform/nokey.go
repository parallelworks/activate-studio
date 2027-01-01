package platform

import (
	"encoding/base64"
	"net/http"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
)

// A pw command the Studio runs with no key of its own takes a sign-in from
// pw's contexts on this computer. Where the command names the Studio's
// platform (--platform-host), pw sends that context's sign-in there, so
// the context it names must be one of that platform's: one whose server
// is the Studio's host and port, or one whose key that platform issued.
// Where pw has contexts and none of them is, nothing is run. Where pw has
// no context at all there is nothing to send, and the command runs as it
// always has: a person who has not signed in yet, or uses an endpoint
// only, still gets their daemon and the sign-in that goes through it.

// KeyHost is the platform an ACTIVATE key names before its first dot
// (pwt_<host in base64>), as hosts are compared (NormalPlatformHost); ""
// for a key that names none. Only that part of the key is read.
func KeyHost(key string) string {
	named, _, _ := strings.Cut(key, ".")
	enc, ok := strings.CutPrefix(named, "pwt_")
	if !ok {
		return ""
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(enc, "="))
	if err != nil {
		if b, err = base64.StdEncoding.DecodeString(enc); err != nil {
			return ""
		}
	}
	h := NormalPlatformHost(string(b))
	if NormalizeHost(h) == "" {
		return ""
	}
	return h
}

// SignedInElsewhere is a pw command not run: it has no key of its own, and
// pw on this computer has contexts, none of them on the Studio's platform.
type SignedInElsewhere struct {
	// Signed is the platform pw is signed in to (its current context's,
	// else its first); Studio is the Studio's.
	Signed, Studio string
}

func (e *SignedInElsewhere) Error() string {
	return "pw on this computer is signed in to " + e.Signed + "; this Studio uses " + e.Studio +
		", so it does not send that sign-in there. Run pw auth " + e.Studio +
		", or sign in with ACTIVATE under Settings, Accounts. Where " + e.Signed +
		" is the same platform under another name, setting the Studio's PW_GATEWAY_URL to " + e.Signed + " also works."
}

// Unwrap gives the routes the status and the words to answer with.
func (e *SignedInElsewhere) Unwrap() error {
	return apierr.New(http.StatusConflict, "%s", e.Error())
}

// NoKeyContext is the context of pw's on this computer that a command with
// no key of its own names with the Studio's platform: the one whose server
// is the Studio's host and port (StudioContext), else one whose API key
// that platform issued (KeyHost), under another name; the current context
// first. "" with no error where pw has no context at all or the Studio no
// platform, so nothing is sent; *SignedInElsewhere where pw has contexts
// and none is on the Studio's platform. A sign-in by code keeps a token,
// not such a key, and is taken only under the Studio's own name. No key is
// printed or logged.
func (p *Platform) NoKeyContext() (string, error) {
	host := p.StudioHost()
	s := p.ReadStore()
	if host == "" || s == nil || len(s.Names) == 0 {
		return "", nil
	}
	if c := p.StudioContext(); c != "" {
		return c, nil
	}
	order := s.Names
	active := p.ActiveContextName()
	if _, ok := s.identity(active); ok {
		order = append([]string{active}, s.Names...)
	}
	for _, n := range order {
		if i, ok := s.identity(n); ok && i.APIKey != "" && KeyHost(i.APIKey) == host {
			return n, nil
		}
	}
	signed := ""
	for _, n := range order {
		if i, ok := s.identity(n); ok && i.Server != "" {
			signed = NormalPlatformHost(i.Server)
			break
		}
	}
	if signed == "" {
		signed = "another platform"
	}
	return "", &SignedInElsewhere{Signed: signed, Studio: host}
}

// PlatformFlags is the flags that name the Studio's platform to a pw
// command the Studio runs with Environ and key ("" for none):
// --platform-host CLIHost of the gateway, and without a key, before it,
// --context NoKeyContext. Where the command runs with no sign-in at all
// (no key on a Studio several people use, or after Stop using the pw CLI:
// EnvironFor), or pw has no context, the host alone, as before. nil where
// the gateway has no host.
func (p *Platform) PlatformFlags(key string) ([]string, error) {
	host := CLIHost(p.GatewayBase())
	if host == "" {
		return nil, nil
	}
	flags := []string{"--platform-host", host}
	if key != "" || p.runsSignedOut() {
		return flags, nil
	}
	c, err := p.NoKeyContext()
	if err != nil {
		return nil, err
	}
	if c != "" {
		flags = append([]string{"--context", c}, flags...)
	}
	return flags, nil
}

// runsSignedOut is whether a CLI run for a person with no key of theirs
// gets no sign-in at all (EnvironFor): on a Studio several people use, or
// after Stop using the pw CLI.
func (p *Platform) runsSignedOut() bool {
	return p.AuthEnabled() || p.Stopped()
}

// envPWKey is PW_API_KEY in the Studio's environment, which a command run
// with Environ and no key of the person's inherits; pw takes it over its
// contexts.
func (p *Platform) envPWKey() string {
	v, _ := p.lookup("PW_API_KEY")
	return v
}
