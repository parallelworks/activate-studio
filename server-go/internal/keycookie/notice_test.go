package keycookie

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// A secret not read is on the Notices page for administrators, with what
// holds until it reads, and leaves it once it reads.
func TestASecretNotReadIsNoticed(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("modes")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, ".credentials-secret")
	os.WriteFile(file, make([]byte, 32), 0)
	s := New(dir)
	if _, err := s.Encrypt([]byte("k")); err == nil {
		t.Fatal("sealed with a secret not read")
	}
	var h []unread.Held
	for _, x := range unread.HeldFiles() {
		if x.File == file {
			h = append(h, x)
		}
	}
	if len(h) != 1 || h[0].Others != "" || !strings.Contains(h[0].Admin, "no saved key is opened and none is saved") || h[0].Again == nil {
		t.Fatalf("%+v", h)
	}
	os.Chmod(file, 0o600)
	h[0].Again()
	for _, x := range unread.HeldFiles() {
		if x.File == file {
			t.Fatalf("still held: %+v", x)
		}
	}
}
