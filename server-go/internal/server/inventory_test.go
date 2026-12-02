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
	cfg, _ := config.Load(func(k string) string {
		return map[string]string{"INDEX_BASE": t.TempDir(), "KB_ROOT": t.TempDir(), "STUDIO_WEB_DIST": t.TempDir()}[k]
	})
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
