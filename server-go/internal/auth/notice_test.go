package auth

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// A session key not read at the start is on the Notices page for
// administrators until the Studio restarts, since sign-ins are kept in
// memory until then.
func TestASessionKeyNotReadIsNoticed(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, ".oidc-session-key")
	os.WriteFile(key, []byte("short"), 0o600)
	if _, err := NewSessionStore(dir); err != nil {
		t.Fatal(err)
	}
	var h []unread.Held
	for _, x := range unread.HeldFiles() {
		if x.File == key {
			h = append(h, x)
		}
	}
	if len(h) != 1 || h[0].Others != "" || !strings.Contains(h[0].Admin, "sign-ins are kept only in memory") || !strings.Contains(h[0].Admin, "then restart the Studio") {
		t.Fatalf("%+v", h)
	}
	unread.Show(key, nil)
}
