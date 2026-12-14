package personal

import (
	"testing"
	"time"
)

func TestATokenIsItsOwnersUntilItExpires(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	p := platformSignIns{now: func() time.Time { return now }}
	p.note("pwoa_ada", "user-ada", now.Add(15*time.Minute))

	if got := p.ownerOf("pwoa_ada"); got != "user-ada" {
		t.Fatalf("owner %q", got)
	}
	if got := p.ownerOf("pwoa_unknown"); got != "" {
		t.Fatalf("owner of a token not handed out %q", got)
	}
	now = now.Add(16 * time.Minute)
	if got := p.ownerOf("pwoa_ada"); got != "" {
		t.Fatalf("owner of an expired token %q", got)
	}
	p.note("pwoa_grace", "user-grace", now.Add(time.Minute))
	if _, kept := p.owners["pwoa_ada"]; kept {
		t.Fatal("an expired token is kept")
	}
}

func TestOnlyTheIssuersOwnPlatformTakesItsTokens(t *testing.T) {
	for _, c := range []struct {
		issuer, origin string
		want           bool
	}{
		{"https://activate.localhost/api/oidc", "https://activate.localhost", true},
		{"https://Activate.Localhost/api/oidc", "https://activate.localhost/", true},
		{"https://activate.localhost/api/oidc", "https://other.example.com", false},
		{"https://login.example.com/oidc", "https://activate.localhost", false},
		{"https://activate.localhost/api/oidc", "", false},
		{"", "https://activate.localhost", false},
	} {
		if got := sameOrigin(c.issuer, c.origin); got != c.want {
			t.Errorf("sameOrigin(%q, %q) = %v", c.issuer, c.origin, got)
		}
	}
}
