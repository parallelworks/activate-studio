package auth

import (
	"os"
	"path/filepath"
	"runtime"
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

// Sessions that cannot be read, with a good key, are not written over
// either: sign-ins are kept in memory only, and it is said.
func TestSessionsNotReadAreNotWrittenOver(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("modes")
	}
	dir := t.TempDir()
	s, err := NewSessionStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.put("a", &session{User: &User{ID: "u"}, ExpiresAt: s.now().Add(1e12).UnixMilli()})
	file := filepath.Join(dir, "oidc-sessions.enc")
	held, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(file, 0)
	defer os.Chmod(file, 0o600)
	s, err = NewSessionStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Unread == "" {
		t.Error("not said")
	}
	s.put("b", &session{User: &User{ID: "v"}, ExpiresAt: s.now().Add(1e12).UnixMilli()})
	os.Chmod(file, 0o600)
	if b, _ := os.ReadFile(file); string(b) != string(held) {
		t.Error("written over")
	}
	if _, ok := s.get("b"); !ok {
		t.Error("the session is not kept in memory")
	}
}
