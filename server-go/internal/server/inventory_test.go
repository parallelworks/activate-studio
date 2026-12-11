package server

import (
	"log/slog"
	"net/http/httptest"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
)

// Every route of the inventory has a handler, so the web app never calls
// one that is gone.
func TestInventoryIsServed(t *testing.T) {
	cfg := testConfig(t, nil)
	s := New(cfg, slog.New(slog.DiscardHandler), auth.NewFront(cfg, nil, nil))
	if missing := s.Missing(); len(missing) > 0 {
		t.Fatalf("no handler for %v", missing)
	}
	for _, c := range []struct {
		method, path string
		status       int
	}{
		{"GET", "/api/no-such-route", 404},
		{"POST", "/no-such-page", 404},
		{"GET", "/healthz", 200},
	} {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(c.method, c.path, nil))
		if w.Code != c.status {
			t.Errorf("%s %s: %d, want %d (%s)", c.method, c.path, w.Code, c.status, w.Body)
		}
	}
}

// The mux registers exactly the inventory's patterns, and with OIDC the
// front's /api/auth/* routes on top. A route removed, added or renamed
// fails here even where a wildcard would answer the removed route's path.
func TestInventoryMatchesRegistered(t *testing.T) {
	cfg := testConfig(t, nil)
	s := New(cfg, slog.New(slog.DiscardHandler), auth.NewFront(cfg, nil, nil))
	checkRegistered(t, "without OIDC", s.routes.patterns, inventoryPatterns())

	cfg = testConfig(t, map[string]string{
		"OIDC_ISSUER":    "https://idp.example.org",
		"OIDC_CLIENT_ID": "studio",
	})
	s = New(cfg, slog.New(slog.DiscardHandler), auth.NewFront(cfg, nil, nil))
	want := append(inventoryPatterns(),
		"GET "+auth.LoginPath,
		"GET "+auth.CallbackPath,
		"GET "+auth.LogoutPath,
		"POST "+auth.LogoutPath,
	)
	checkRegistered(t, "with OIDC", s.routes.patterns, want)
}

func testConfig(t *testing.T, extra map[string]string) config.Config {
	t.Helper()
	env := map[string]string{"INDEX_BASE": t.TempDir(), "KB_ROOT": t.TempDir(), "STUDIO_WEB_DIST": t.TempDir()}
	for k, v := range extra {
		env[k] = v
	}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func inventoryPatterns() []string {
	out := make([]string, 0, len(apiRoutes))
	for _, r := range apiRoutes {
		out = append(out, r.method+" "+r.pattern)
	}
	return out
}

func checkRegistered(t *testing.T, what string, got, want []string) {
	t.Helper()
	inGot := make(map[string]bool, len(got))
	for _, p := range got {
		inGot[p] = true
	}
	inWant := make(map[string]bool, len(want))
	for _, p := range want {
		inWant[p] = true
	}
	for _, p := range want {
		if !inGot[p] {
			t.Errorf("%s: %q is in the inventory but no handler registers it", what, p)
		}
	}
	for _, p := range got {
		if !inWant[p] {
			t.Errorf("%s: %q is registered but not in the inventory", what, p)
		}
	}
}
