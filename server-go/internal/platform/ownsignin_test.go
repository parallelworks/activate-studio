package platform

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The refusal is known by its code only: another 403 is not it.
func TestNeedsOwnSignInIsTheCode(t *testing.T) {
	for _, c := range []struct {
		status int
		body   string
		want   bool
	}{
		{403, `{"code":"requires_own_sign_in","status":403}`, true},
		{403, `{"code":"forbidden","status":403}`, false},
		{401, `{"code":"requires_own_sign_in"}`, false},
		{403, `not json`, false},
	} {
		if got := NeedsOwnSignIn(c.status, []byte(c.body)); got != c.want {
			t.Errorf("%d %s: %v", c.status, c.body, got)
		}
	}
}

// accounts is an AccountOf over a fixed table; a key not in it is of no
// known account.
func accounts(people map[string][2]string) AccountOf {
	return func(_ context.Context, key string) (string, string, error) {
		if who, ok := people[key]; ok {
			return who[1], who[0], nil
		}
		return "", "", errors.New("no person's credential")
	}
}

// onePersonsStudio is a Studio of one whose pw CLI holds key for the
// gateway's platform ("" for no sign-in).
func onePersonsStudio(t *testing.T, cliKey string) (*Platform, map[string]string) {
	creds := t.TempDir()
	env := map[string]string{"PW_GATEWAY_URL": "https://platform.example/api/openai/v1", "PW_CREDENTIALS_DIR": creds}
	if cliKey != "" {
		os.WriteFile(filepath.Join(creds, "credentials"), []byte(`{"identities":{"mine":{"apikey":"`+cliKey+`","server":"platform.example"}},"currentIdentity":"mine"}`), 0o600)
	}
	return New(Options{IndexBase: t.TempDir(), Home: t.TempDir(), LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }}), env
}

const signInHere = "Sign in yourself for this, under Settings, Accounts:"

// On one person's Studio, asked again with the pw CLI's sign-in only where
// it is the same user and organization as the credential refused; never
// with somebody else's, nor with the refused credential itself.
func TestOwnSignInAsksAgainOnlyAsTheSamePerson(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name, cli string
		people    map[string][2]string
		alt       string
		here      bool
	}{
		{"the same person", "cli-key", map[string][2]string{"refused": {"alex", "org-a"}, "cli-key": {"alex", "org-a"}}, "cli-key", true},
		{"another user", "cli-key", map[string][2]string{"refused": {"alex", "org-a"}, "cli-key": {"sam", "org-a"}}, "", true},
		{"another organization", "cli-key", map[string][2]string{"refused": {"alex", "org-a"}, "cli-key": {"alex", "org-b"}}, "", true},
		{"the pw CLI's of no known account", "cli-key", map[string][2]string{"refused": {"alex", "org-a"}}, "", true},
		{"the refused of no known account", "cli-key", map[string][2]string{"cli-key": {"alex", "org-a"}}, "", false},
		{"no pw CLI sign-in", "", map[string][2]string{"refused": {"alex", "org-a"}}, "", true},
		{"the pw CLI's is the one refused", "refused", map[string][2]string{"refused": {"alex", "org-a"}}, "", true},
	} {
		p, _ := onePersonsStudio(t, c.cli)
		alt, msg := p.OwnSignIn(ctx, &Viewer{}, "refused", accounts(c.people))
		if alt != c.alt || strings.HasPrefix(msg, signInHere) != c.here {
			t.Errorf("%s: asked again with %q, said %q", c.name, alt, msg)
		}
	}
}

// On a Studio several people use, never asked again (the person's own
// sign-in already comes first); Settings, Accounts where a sign-in made
// there would be used, else ACTIVATE in the browser.
func TestTheRefusalOnASharedStudioSaysWhereASignInHelps(t *testing.T) {
	ctx := context.Background()
	p, env := onePersonsStudio(t, "cli-key")
	same := accounts(map[string][2]string{"refused": {"alex", "org-a"}, "cli-key": {"alex", "org-a"}})
	here := func(v *Viewer) bool {
		alt, msg := p.OwnSignIn(ctx, v, "refused", same)
		if alt != "" {
			t.Errorf("a shared Studio asked again with %q", alt)
		}
		return strings.HasPrefix(msg, signInHere)
	}
	shared := &Viewer{AuthEnabled: true, User: &User{ID: "u1"}}
	if here(shared) {
		t.Error("a shared Studio that keeps no personal sign-ins")
	}
	p.SignInKey = func(string) string { return "" }
	if !here(shared) {
		t.Error("a shared Studio that keeps the person's own sign-in, which they have not made")
	}
	shared.SignIn = "theirs"
	if here(shared) {
		t.Error("a person whose own sign-in was what the platform refused")
	}
	env["DISABLE_PERSONAL_KEYS"] = "1"
	shared.SignIn = ""
	if here(shared) {
		t.Error("personal credentials off")
	}
	if alt, msg := p.OwnSignIn(ctx, nil, "refused", same); alt != "" || strings.HasPrefix(msg, signInHere) {
		t.Errorf("no viewer: %q %q", alt, msg)
	}
}
