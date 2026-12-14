package auth

import (
	"testing"
	"time"
)

func TestAccessTokenIsThePersonsTokenRefreshedOnceWhenDue(t *testing.T) {
	p := newProvider(t)
	s := newStudio(t, p, opts{})
	two := 2
	p.setMode(mode{offline: true, expiresIn: &two})
	_, sid := s.signIn(t, "/")
	ctx := t.Context()

	first, until := s.front.OIDC.AccessToken(ctx, "user-uuid-ada")
	if first == "" || !until.After(time.Now()) {
		t.Fatalf("token %q until %v", first, until)
	}
	if other, _ := s.front.OIDC.AccessToken(ctx, "user-uuid-grace"); other != "" {
		t.Fatalf("someone else's token %q", other)
	}

	before := p.refreshCalls
	time.Sleep(1100 * time.Millisecond) // past the refresh point (half of 2 s)
	second, _ := s.front.OIDC.AccessToken(ctx, "user-uuid-ada")
	if second == "" || second == first || p.refreshCalls-before != 1 {
		t.Fatalf("token %q after %q, %d refreshes", second, first, p.refreshCalls-before)
	}
	// The browser's next request reads the refreshed session, so the rotated refresh token is not spent twice.
	if s.me(t, sid, nil)["username"] != "ada" || p.refreshCalls-before != 1 {
		t.Fatalf("%d refreshes", p.refreshCalls-before)
	}
}

func TestAnExpiredTokenWithoutOfflineAccessIsNoCredential(t *testing.T) {
	p := newProvider(t)
	s := newStudio(t, p, opts{})
	one := 1
	p.setMode(mode{expiresIn: &one})
	_, sid := s.signIn(t, "/")
	time.Sleep(600 * time.Millisecond)

	if token, _ := s.front.OIDC.AccessToken(t.Context(), "user-uuid-ada"); token != "" {
		t.Fatalf("token %q past its refresh point", token)
	}
	if s.me(t, sid, nil)["username"] != "ada" {
		t.Fatal("the sign-in itself goes on")
	}
}
