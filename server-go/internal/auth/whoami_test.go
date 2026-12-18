package auth

import "testing"

// GET /api/whoami says how the request was verified: by the session
// proxy's token, by a signed-in session, or not at all.
func TestWhoami(t *testing.T) {
	p := newProvider(t)
	s := newStudio(t, p, opts{})

	anon := s.do("GET", "/api/whoami", nil).json(t)
	in, _ := anon["signIn"].(map[string]any)
	if anon["authEnabled"] != true || anon["verified"] != false || anon["user"] != nil || anon["header"] != "x-pw-user-token" ||
		in["proxy"] != true || in["oidc"] != true || in["required"] != false || in["loginUrl"] != LoginPath || in["source"] != nil {
		t.Fatalf("nobody: %v", anon)
	}

	tok := p.proxyToken(t, "grace", p.platform.priv)
	proxied := s.do("GET", "/api/whoami", map[string]string{"x-pw-user-token": tok}).json(t)
	u, _ := proxied["user"].(map[string]any)
	in, _ = proxied["signIn"].(map[string]any)
	tk, _ := proxied["token"].(map[string]any)
	claims, _ := proxied["claims"].(map[string]any)
	if proxied["verified"] != true || u["id"] != "user:grace" || u["username"] != "grace" || in["source"] != "proxy" || in["logoutUrl"] != nil ||
		tk["issuedAt"] == nil || tk["expiresAt"] == nil || claims["preferred_username"] != "grace" {
		t.Fatalf("proxy: %v", proxied)
	}

	_, sid := s.signIn(t, "/")
	session := s.do("GET", "/api/whoami", map[string]string{"Cookie": SessionCookie + "=" + sid}).json(t)
	u, _ = session["user"].(map[string]any)
	in, _ = session["signIn"].(map[string]any)
	if session["verified"] != true || u["username"] != "ada" || in["source"] != "oidc" || in["logoutUrl"] != LogoutPath {
		t.Fatalf("session: %v", session)
	}
}
