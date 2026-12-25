package platform

import (
	"net/http"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// OwnSignInCode is ACTIVATE's answer (403) where a credential that acts
// for the person, such as a workspace's or an existing cluster's agent's,
// asks for what needs the person's own sign-in: credentials that would
// outlive it, sign-in settings, approvals, and a person's workspace from a
// cluster.
const OwnSignInCode = "requires_own_sign_in"

// NeedsOwnSignIn is whether a platform answer is that refusal.
func NeedsOwnSignIn(status int, raw []byte) bool {
	if status != http.StatusForbidden {
		return false
	}
	v, err := jsonv.Decode(raw)
	if err != nil {
		return false
	}
	return jsonv.String(jsonv.Path(v, "code")) == OwnSignInCode
}

// OwnSignInKey is the credential to ask again with after the platform
// answered key so: on a Studio one person uses, the pw CLI's sign-in where
// it holds one other than key (PW_API_KEY in the environment comes before
// it otherwise); "" for none. On a Studio several people use, the person's
// own sign-in already comes first.
func (p *Platform) OwnSignInKey(v *Viewer, key string) string {
	if v == nil || v.AuthEnabled || v.User != nil || p.Stopped() {
		return ""
	}
	if k := p.CLICredential(); k != "" && k != key {
		return k
	}
	return ""
}

// OwnSignInMessage says the refusal, and where to sign in: under Settings,
// Accounts where the sign-in made there is what the Studio then asks with
// (asksAgain: the route asks again with the pw CLI's sign-in), which the
// pages offer a button for; else in ACTIVATE itself.
func (p *Platform) OwnSignInMessage(v *Viewer, asksAgain bool) string {
	const why = "the credential the Studio used acts for you, and ACTIVATE does not let it do this."
	if p.signInWouldBeUsed(v, asksAgain) {
		return "Sign in yourself for this, under Settings, Accounts: " + why
	}
	return "Do this in ACTIVATE in your browser, signed in yourself: " + why
}

func (p *Platform) signInWouldBeUsed(v *Viewer, asksAgain bool) bool {
	if v == nil {
		return false
	}
	if v.AuthEnabled || v.User != nil {
		// The person's own sign-in comes before a pasted key; one they
		// have already was not the credential refused.
		return v.SignIn == "" && p.SignInKey != nil && p.Getenv("DISABLE_PERSONAL_KEYS") != "1"
	}
	return asksAgain && !p.Stopped()
}
