package access

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// actsForPerson is a platform that refuses a credential acting for the
// person (a workspace's, an existing cluster agent's) on a codex device
// sign-in, as ACTIVATE does: 403 with requires_own_sign_in. Every other
// call, and every call with another credential, is the fake platform's.
func actsForPerson(f *fakePlatform, delegated string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer "+delegated && strings.Contains(r.URL.Path, "/codex-device-authorizations") {
			f.mu.Lock()
			f.calls = append(f.calls, r.Method+" "+r.URL.Path+" refused")
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusForbidden)
			w.Write([]byte(`{"type":"/problems/requires_own_sign_in","code":"requires_own_sign_in","title":"Needs your own sign-in","status":403,"detail":"A workload acting for you can't do this. Sign in yourself, in the web app or with pw auth login, and try again."}`))
			return
		}
		f.ServeHTTP(w, r)
	}
}

// signedIn reports whether the platform got the codex calls with key.
func (f *fakePlatform) codexWith(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if strings.Contains(c, "/codex-device-authorizations") && strings.HasSuffix(c, " Bearer "+key) {
			return true
		}
	}
	return false
}

// On a Studio one person uses, with a credential in its environment that
// acts for them: the codex sign-in is refused, and says to sign in under
// Settings, Accounts. Once they have (the pw CLI holds their own sign-in
// for the platform), the same sign-in goes out with it and works, and so
// does its poll, though the environment's credential still comes first.
func TestACredentialActingForThePersonAsksForTheirOwnSignIn(t *testing.T) {
	f := &fakePlatform{bodies: map[string]string{}, whoamiTxt: "user:alex"}
	srv := httptest.NewServer(actsForPerson(f, "delegated-key"))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	creds := t.TempDir()
	n := newNode(t, map[string]any{"authEnabled": false, "user": nil, "cred": nil, "keyStatus": map[string]any{"mode": "none"}, "sharedLast4": nil})
	s := newStudio(t, map[string]string{"PW_GATEWAY_URL": srv.URL + "/api/openai/v1", "PW_API_KEY": "delegated-key", "PW_CREDENTIALS_DIR": creds}, n)

	st, body, _ := s.do("POST", "/api/access/codex", map[string]any{"name": "chatgpt"})
	msg, _ := body["error"].(string)
	if st != 403 || !strings.HasPrefix(msg, "Sign in yourself for this, under Settings, Accounts:") {
		t.Fatalf("refused: %d %v", st, body)
	}
	if strings.Contains(msg, "expired") || strings.Contains(msg, "add a current key") {
		t.Errorf("said as an expired credential: %q", msg)
	}

	// Signed in under Settings, Accounts: the pw CLI keeps it for the
	// platform's host.
	os.WriteFile(filepath.Join(creds, "credentials"), []byte(`{"identities":{"mine":{"apikey":"own-key","server":"`+u.Host+`","organization":"org-a"}},"currentIdentity":"mine"}`), 0o600)
	st, body, _ = s.do("POST", "/api/access/codex", map[string]any{"name": "chatgpt"})
	if st != 200 || body["code"] != "WXYZ-1234" || !f.codexWith("own-key") {
		t.Fatalf("asked again: %d %v; calls %v", st, body, f.calls)
	}
	if st, body, _ := s.do("POST", "/api/access/codex/auth-1", nil); st != 200 || body["status"] != "pending" {
		t.Fatalf("poll: %d %v", st, body)
	}
}
