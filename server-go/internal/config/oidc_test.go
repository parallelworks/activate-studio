package config

import "testing"

func TestASignInActsOnThePlatformOnlyWithPlatformScopes(t *testing.T) {
	for scopes, want := range map[string]bool{
		"openid profile email groups":                      false,
		"openid profile offline_access tandem:read":        false,
		"openid profile offline_access clusters:read":      true,
		"openid offline_access ai:inference workflows:run": true,
		"openid offline_access platform":                   true,
	} {
		if got := (OIDC{Scopes: scopes}).ActsOnPlatform(); got != want {
			t.Errorf("ActsOnPlatform(%q) = %v", scopes, got)
		}
	}
}
