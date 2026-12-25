package platform

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// OwnSignInCode is ACTIVATE's answer (403) where a credential that acts
// for the person asks for what needs the person's own sign-in, such as
// connecting a ChatGPT plan, or, with a credential a cluster's agent holds
// for them, a desktop on the person's workspace.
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

// AccountOf is the ACTIVATE user and organization a credential is of.
type AccountOf func(ctx context.Context, key string) (org, user string, err error)

// OwnSignIn is what to do after the platform refused key with
// requires_own_sign_in: alt is the credential to ask once more with, ""
// for none, and message what to say if there is none or it is refused too.
//
// On a Studio one person uses, alt is the pw CLI's sign-in to the
// platform (PW_API_KEY in the environment comes before it otherwise), and
// only where it is of the same user and organization as key, as account
// says: a pw CLI signed in as somebody else is never asked with for this
// person. The message names Settings, Accounts where the refused
// credential's account could be read, since a sign-in made there becomes
// the pw CLI context the Studio reads, and is then asked with if it is
// that person's; else ACTIVATE in the browser. On a Studio several people
// use, the person's own sign-in already comes before the started-with
// credential, so alt is "".
func (p *Platform) OwnSignIn(ctx context.Context, v *Viewer, key string, account AccountOf) (alt, message string) {
	const why = "the credential the Studio used acts for you, and ACTIVATE does not let it do this."
	const here = "Sign in yourself for this, under Settings, Accounts: " + why
	const browser = "Do this in ACTIVATE in your browser, signed in yourself: " + why
	if v == nil || p.Stopped() {
		return "", browser
	}
	if v.AuthEnabled || v.User != nil {
		// A person's own sign-in comes before a pasted key; one they have
		// already was not the credential refused.
		if v.SignIn == "" && p.SignInKey != nil && p.Getenv("DISABLE_PERSONAL_KEYS") != "1" {
			return "", here
		}
		return "", browser
	}
	org, user, err := account(ctx, key)
	if err != nil || org == "" || user == "" {
		return "", browser
	}
	if cli := p.CLICredential(); cli != "" && cli != key {
		if o, u, err := account(ctx, cli); err == nil && o == org && u == user {
			return cli, here
		}
	}
	return "", here
}

// Account is the AccountOf of the platform at origin: GET
// /api/auth/whoami and /api/auth/whoami/organization, which ACTIVATE
// answers for a credential that acts for the person too.
func Account(origin string) AccountOf {
	return func(ctx context.Context, key string) (string, string, error) {
		user, ok, err := Whoami(ctx, origin, key)
		if err != nil {
			return "", "", err
		}
		if !ok {
			return "", "", errors.New("no person's credential")
		}
		res, cancel, err := Request(ctx, http.MethodGet, origin+"/api/auth/whoami/organization", map[string]string{"Authorization": "Bearer " + key}, nil, 15*time.Second)
		if err != nil {
			return "", "", err
		}
		defer cancel()
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return "", "", errors.New("the platform answered " + http.StatusText(res.StatusCode))
		}
		b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		org := strings.TrimSpace(string(b))
		var s string
		if json.Unmarshal(b, &s) == nil {
			org = strings.TrimSpace(s)
		}
		return org, user, nil
	}
}
