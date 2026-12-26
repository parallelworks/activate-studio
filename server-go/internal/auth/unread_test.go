package auth

import (
	"os"
	"path/filepath"
	"testing"
)

// A session key that cannot be read, or is not one, is never replaced:
// sign-ins then last as long as the process, and nothing is written.
func TestASessionKeyNotReadIsNeverReplaced(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, ".oidc-session-key")
	os.WriteFile(key, []byte("short"), 0o600)
	s, err := NewSessionStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Unread == "" {
		t.Error("not said")
	}
	s.put("k", &session{User: &User{ID: "u"}, ExpiresAt: s.now().Add(1e12).UnixMilli()})
	if b, _ := os.ReadFile(key); string(b) != "short" {
		t.Errorf("replaced: %q", b)
	}
	if _, err := os.Stat(filepath.Join(dir, "oidc-sessions.enc")); !os.IsNotExist(err) {
		t.Errorf("sessions written: %v", err)
	}
	if _, ok := s.get("k"); !ok {
		t.Error("the session is not kept in memory")
	}
}
