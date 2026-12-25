package platform

import (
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

// Where to sign in: under Settings, Accounts where the sign-in made there
// is the one the Studio then asks with, else in ACTIVATE itself.
func TestTheRefusalSaysWhereASignInHelps(t *testing.T) {
	env := map[string]string{}
	p := New(Options{IndexBase: t.TempDir(), Home: t.TempDir(), LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }})
	here := func(v *Viewer, asksAgain bool) bool {
		return strings.HasPrefix(p.OwnSignInMessage(v, asksAgain), "Sign in yourself for this, under Settings, Accounts:")
	}
	one := &Viewer{}
	if !here(one, true) || here(one, false) {
		t.Error("one person's Studio: Settings, Accounts only where the route asks again with the pw CLI's sign-in")
	}
	shared := &Viewer{AuthEnabled: true, User: &User{ID: "u1"}}
	if here(shared, true) {
		t.Error("a shared Studio that keeps no personal sign-ins")
	}
	p.SignInKey = func(string) string { return "" }
	if !here(shared, true) || !here(shared, false) {
		t.Error("a shared Studio that keeps the person's own sign-in, which they have not made")
	}
	shared.SignIn = "theirs"
	if here(shared, true) {
		t.Error("a person whose own sign-in was what the platform refused")
	}
	env["DISABLE_PERSONAL_KEYS"] = "1"
	shared.SignIn = ""
	if here(shared, true) {
		t.Error("personal credentials off")
	}
}

// Asked again with the pw CLI's sign-in on one person's Studio only, and
// never with the credential refused.
func TestOwnSignInKeyIsThePwCLIsOnAStudioOfOne(t *testing.T) {
	p := New(Options{IndexBase: t.TempDir(), Home: t.TempDir(), LookupEnv: func(string) (string, bool) { return "", false }})
	if k := p.OwnSignInKey(&Viewer{AuthEnabled: true, User: &User{ID: "u1"}}, "refused"); k != "" {
		t.Errorf("a shared Studio asked again with %q", k)
	}
	if k := p.OwnSignInKey(nil, "refused"); k != "" {
		t.Errorf("no viewer: %q", k)
	}
	if k := p.OwnSignInKey(&Viewer{}, "refused"); k != "" {
		t.Errorf("no pw CLI sign-in: %q", k)
	}
}
