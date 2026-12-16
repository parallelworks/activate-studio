package pwstand

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A machine's pw CLI sign-in, as the CLI keeps it, and the sign-in tokens
// the platform stand-in hands out and takes.
//
// The CLI keeps its sign-in in $PW_CREDENTIALS_DIR/.credentials, or
// ~/.config/pw/credentials where PW_CREDENTIALS_DIR is not set: one
// identity per context, each with the platform's address (server) and a
// token or an API key. pw code's daemon reads it when it starts a session,
// so a session started with none keeps none until the daemon starts again.

// Identity is one context of the CLI's credentials file.
type Identity struct {
	Server string `json:"server"`
	Token  string `json:"token,omitempty"`
	APIKey string `json:"apikey,omitempty"`
}

// Secret is what the CLI sends as its bearer.
func (i *Identity) Secret() string {
	if i == nil {
		return ""
	}
	if i.Token != "" {
		return i.Token
	}
	return i.APIKey
}

type credStore struct {
	CurrentIdentity string              `json:"currentIdentity"`
	Identities      map[string]Identity `json:"identities"`
}

// CredentialsFile is where the CLI keeps its sign-in for an environment.
func CredentialsFile(getenv func(string) string) string {
	if d := getenv("PW_CREDENTIALS_DIR"); d != "" {
		return filepath.Join(d, ".credentials")
	}
	return filepath.Join(getenv("HOME"), ".config", "pw", "credentials")
}

// ReadIdentity is the CLI's current sign-in, or nil when it has none.
func ReadIdentity(getenv func(string) string) *Identity {
	b, err := os.ReadFile(CredentialsFile(getenv))
	if err != nil {
		return nil
	}
	var s credStore
	if json.Unmarshal(b, &s) != nil {
		return nil
	}
	name := getenv("PW_CONTEXT")
	if name == "" {
		name = s.CurrentIdentity
	}
	id, ok := s.Identities[name]
	if !ok || id.Secret() == "" {
		return nil
	}
	return &id
}

// WriteIdentity saves a sign-in as the CLI's current one, as pw auth does.
func WriteIdentity(getenv func(string) string, name string, id Identity) error {
	f := CredentialsFile(getenv)
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		return err
	}
	b, _ := json.Marshal(credStore{CurrentIdentity: name, Identities: map[string]Identity{name: id}})
	return os.WriteFile(f, b, 0o600)
}

// SignInToken is a sign-in token for account that the platform stand-in
// takes until exp: shaped as a JWT, so whatever reads its exp finds it,
// but not signed, since nothing here is about forging one.
func SignInToken(account string, exp time.Time) string {
	enc := func(v any) string { b, _ := json.Marshal(v); return base64.RawURLEncoding.EncodeToString(b) }
	return enc(map[string]any{"alg": "none", "typ": "JWT"}) + "." +
		enc(map[string]any{"sub": "user:" + account, "preferred_username": account, "exp": exp.Unix(), "iat": time.Now().Unix()}) + ".stand"
}

var errNotToken = errors.New("not a sign-in token")

// readSignInToken is the account and expiry a sign-in token names.
func readSignInToken(t string) (string, time.Time, error) {
	parts := strings.Split(t, ".")
	if len(parts) != 3 || parts[2] != "stand" {
		return "", time.Time{}, errNotToken
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", time.Time{}, errNotToken
	}
	var c struct {
		Sub string `json:"sub"`
		Exp int64  `json:"exp"`
	}
	if json.Unmarshal(b, &c) != nil || !strings.HasPrefix(c.Sub, "user:") {
		return "", time.Time{}, errNotToken
	}
	return strings.TrimPrefix(c.Sub, "user:"), time.Unix(c.Exp, 0), nil
}
