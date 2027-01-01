package platform

import (
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"
)

// madeUpKey is a made-up key that names host, as the platform's keys do.
func madeUpKey(host string) string {
	return "pwt_" + base64.RawURLEncoding.EncodeToString([]byte(host)) + ".made-up-secret-0001"
}

const studioGateway = "https://platform.test:8443/api/openai/v1"

// noKeyBed is a Studio whose gateway is set to platform.test:8443 by hand
// (so it does not follow pw's context), with pw's contexts ids, none
// where ids is nil, and env over that.
func noKeyBed(t *testing.T, ids map[string]any, current string, env map[string]string) *Platform {
	t.Helper()
	creds := t.TempDir()
	if ids != nil {
		writeStore(t, creds, map[string]any{"currentIdentity": current, "identities": ids})
	}
	e := map[string]string{"PW_GATEWAY_URL": studioGateway, "PW_CREDENTIALS_DIR": creds}
	for k, v := range env {
		e[k] = v
	}
	return newTest(t, e)
}

// A command with no key of its own names the context of pw's on the
// Studio's platform: one under the Studio's host and port, compared as
// hosts are, else one whose key that platform issued; with contexts and
// none on it, it is refused with both platforms named; with no context at
// all, nothing changes.
func TestACommandWithNoKeyNamesAContextOnTheStudiosPlatform(t *testing.T) {
	elsewhere := map[string]any{"server": "elsewhere.test", "apikey": madeUpKey("elsewhere.test")}
	for _, c := range []struct {
		what    string
		ids     map[string]any
		current string
		context string
		refused string
	}{
		{"no context at all", nil, "", "", ""},
		{"one under the Studio's host and port", map[string]any{
			"e": elsewhere,
			"s": map[string]any{"server": "Platform.Test:8443.", "token": "tok"},
		}, "e", "s", ""},
		{"one under another name whose key names the Studio's", map[string]any{
			"e":     elsewhere,
			"alias": map[string]any{"server": "alias.test", "apikey": madeUpKey("PLATFORM.test:8443")},
		}, "e", "alias", ""},
		{"only one elsewhere", map[string]any{"e": elsewhere}, "e", "", "elsewhere.test"},
		{"a key naming the Studio's host on another port", map[string]any{
			"e": map[string]any{"server": "alias.test", "apikey": madeUpKey("platform.test:9443")},
		}, "e", "", "alias.test"},
		{"a key naming the Studio's host with no port", map[string]any{
			"e": map[string]any{"server": "alias.test", "apikey": madeUpKey("platform.test")},
		}, "e", "", "alias.test"},
		{"a sign-in by code under another name", map[string]any{
			"e": map[string]any{"server": "alias.test", "token": "tok", "oauth": map[string]any{"expiresAt": "2099-01-01T00:00:00Z", "refreshToken": "r"}},
		}, "e", "", "alias.test"},
		{"elsewhere, no current context", map[string]any{"e": elsewhere}, "", "", "elsewhere.test"},
	} {
		p := noKeyBed(t, c.ids, c.current, nil)
		ctx, err := p.NoKeyContext()
		var se *SignedInElsewhere
		if c.refused != "" {
			if !errors.As(err, &se) || se.Signed != c.refused || se.Studio != "platform.test:8443" {
				t.Errorf("%s: %q %v, want refused, signed in to %s", c.what, ctx, err, c.refused)
				continue
			}
			for _, id := range c.ids {
				if k, _ := id.(map[string]any)["apikey"].(string); k != "" && strings.Contains(err.Error(), k) {
					t.Errorf("%s: the refusal shows the key", c.what)
				}
			}
			if _, err := p.PlatformFlags(""); !errors.As(err, &se) {
				t.Errorf("%s: PlatformFlags with no key: %v, want refused", c.what, err)
			}
			if _, err := p.DaemonTarget(); !errors.As(err, &se) {
				t.Errorf("%s: DaemonTarget: %v, want refused", c.what, err)
			}
		} else if err != nil || ctx != c.context {
			t.Errorf("%s: %q %v, want %q", c.what, ctx, err, c.context)
			continue
		}
		// With a key of the person's, the host alone, whatever pw has.
		if got, err := p.PlatformFlags(madeUpKey("platform.test:8443")); err != nil || !slices.Equal(got, []string{"--platform-host", "platform.test:8443"}) {
			t.Errorf("%s: with a key: %v %v", c.what, got, err)
		}
		if c.refused != "" {
			continue
		}
		want := []string{"--platform-host", "platform.test:8443"}
		if c.context != "" {
			want = append([]string{"--context", c.context}, want...)
		}
		if got, err := p.PlatformFlags(""); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: PlatformFlags: %v %v, want %v", c.what, got, err, want)
		}
		if got, err := p.DaemonTarget(); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: DaemonTarget: %v %v, want %v", c.what, got, err, want)
		}
	}
}

// The refusal names both platforms and both ways out.
func TestTheRefusalSaysHowToGoOn(t *testing.T) {
	err := &SignedInElsewhere{Signed: "elsewhere.test", Studio: "platform.test:8443"}
	want := "pw on this computer is signed in to elsewhere.test; this Studio uses platform.test:8443, so it does not send that sign-in there. Run pw auth platform.test:8443, or sign in with ACTIVATE under Settings, Accounts. Where elsewhere.test is the same platform under another name, setting the Studio's PW_GATEWAY_URL to elsewhere.test also works."
	if err.Error() != want {
		t.Errorf("%q", err.Error())
	}
}

// With no context at all, a person who has not signed in yet or uses an
// endpoint only gets the daemon and the commands as before: nothing is
// refused, and the daemon takes PWContext as it always has.
func TestNoContextAtAllIsAsBefore(t *testing.T) {
	for _, c := range []struct {
		what string
		env  map[string]string
		want []string
	}{
		{"not signed in yet, the default gateway", map[string]string{"PW_GATEWAY_URL": ""}, nil},
		{"an endpoint only", map[string]string{"PW_GATEWAY_URL": "", "OPENAI_BASE_URL": "http://127.0.0.1:8000/v1", "OPENAI_API_KEY": "made-up-endpoint-key"}, nil},
		{"the gateway set by hand", nil, []string{"--platform-host", "platform.test:8443"}},
		{"PW_CONTEXT naming one", map[string]string{"PW_CONTEXT": "first"}, []string{"--context", "first", "--platform-host", "platform.test:8443"}},
	} {
		p := noKeyBed(t, nil, "", c.env)
		if _, err := p.NoKeyContext(); err != nil {
			t.Errorf("%s: %v", c.what, err)
		}
		if _, err := p.PlatformFlags(""); err != nil {
			t.Errorf("%s: PlatformFlags: %v", c.what, err)
		}
		got, err := p.DaemonTarget()
		if err != nil {
			t.Errorf("%s: DaemonTarget: %v", c.what, err)
		} else if c.want != nil && !slices.Equal(got, c.want) {
			t.Errorf("%s: DaemonTarget %v, want %v", c.what, got, c.want)
		}
	}
}

// Where the command runs with no sign-in at all (a Studio several people
// use, or after Stop using the pw CLI), nothing is sent and nothing is
// refused; where PW_API_KEY in the Studio's environment reaches the
// daemon, pw takes it, and the daemon is started.
func TestNothingToSendIsNotRefused(t *testing.T) {
	ids := map[string]any{"e": map[string]any{"server": "elsewhere.test", "apikey": madeUpKey("elsewhere.test")}}
	creds := t.TempDir()
	writeStore(t, creds, map[string]any{"currentIdentity": "e", "identities": ids})
	env := map[string]string{"PW_GATEWAY_URL": studioGateway, "PW_CREDENTIALS_DIR": creds}
	p := New(Options{IndexBase: t.TempDir(), Home: t.TempDir(), AuthEnabled: func() bool { return true },
		LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }})
	if got, err := p.PlatformFlags(""); err != nil || !slices.Equal(got, []string{"--platform-host", "platform.test:8443"}) {
		t.Errorf("signed out: %v %v", got, err)
	}
	q := noKeyBed(t, ids, "e", map[string]string{"PW_API_KEY": madeUpKey("platform.test:8443")})
	if got, err := q.DaemonTarget(); err != nil || !slices.Equal(got, []string{"--platform-host", "platform.test:8443"}) {
		t.Errorf("PW_API_KEY in the environment: %v %v", got, err)
	}
}

// The context whose credential the gateway gets is found as StudioContext
// finds it: lower case, :443 the same as none, a trailing dot dropped; a
// context on another port is not it.
func TestCredentialContextNameComparesHostsAsTheyAre(t *testing.T) {
	for _, c := range []struct {
		gateway, server string
		found           bool
	}{
		{"https://platform.test/api/openai/v1", "PLATFORM.TEST", true},
		{"https://platform.test/api/openai/v1", "platform.test:443", true},
		{"https://platform.test:443/api/openai/v1", "platform.test", true},
		{"https://platform.test/api/openai/v1", "platform.test.", true},
		{"https://Platform.Test:8443/api/openai/v1", "platform.test:8443", true},
		{"https://platform.test/api/openai/v1", "platform.test:8443", false},
		{"https://platform.test:8443/api/openai/v1", "platform.test", false},
	} {
		creds := t.TempDir()
		writeStore(t, creds, map[string]any{"currentIdentity": "", "identities": map[string]any{"c": map[string]any{"server": c.server, "apikey": "made-up"}}})
		p := newTest(t, map[string]string{"PW_GATEWAY_URL": c.gateway, "PW_CREDENTIALS_DIR": creds})
		if got := p.CredentialContextName() == "c"; got != c.found {
			t.Errorf("gateway %s, context on %s: found %v, want %v", c.gateway, c.server, got, c.found)
		}
	}
}

// KeyHost reads only the part of a key before its first dot.
func TestKeyHost(t *testing.T) {
	for key, want := range map[string]string{
		madeUpKey("platform.test:8443"): "platform.test:8443",
		madeUpKey("Platform.Test."):     "platform.test",
		madeUpKey("platform.test:443"):  "platform.test",
		"pwt_" + base64.StdEncoding.EncodeToString([]byte("platform.test")) + ".x": "platform.test",
		"made-up-endpoint-key": "",
		"pwt_!!!.x":            "",
		"":                     "",
	} {
		if got := KeyHost(key); got != want {
			t.Errorf("%q: %q, want %q", key, got, want)
		}
	}
}
