package keycookie

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A secret that cannot be read, or is not one, is never replaced: every
// key sealed with it would be lost. One is made only where there is none,
// or where a make was cut short before its bytes.
func TestASecretNotReadIsNeverReplaced(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, ".credentials-secret")
	os.WriteFile(file, []byte("sixteen bytes!!!"), 0o600)
	if _, err := New(dir).Encrypt([]byte("k")); err == nil || !strings.Contains(err.Error(), ".credentials-secret") {
		t.Errorf("sealed with a secret of 16 bytes: %v", err)
	}
	if b, _ := os.ReadFile(file); string(b) != "sixteen bytes!!!" {
		t.Errorf("replaced: %q", b)
	}
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		good := strings.Repeat("s", 32)
		os.WriteFile(file, []byte(good), 0o600)
		os.Chmod(file, 0)
		s := New(dir)
		if _, err := s.Encrypt([]byte("k")); err == nil {
			t.Error("sealed with a secret of mode 000")
		}
		os.Chmod(file, 0o600)
		if b, _ := os.ReadFile(file); string(b) != good {
			t.Errorf("replaced: %q", b)
		}
		// Read again at the next try.
		if _, err := s.Encrypt([]byte("k")); err != nil {
			t.Errorf("once its mode is put right: %v", err)
		}
	}
	for _, at := range []string{"none", "empty"} {
		d := t.TempDir()
		f := filepath.Join(d, ".credentials-secret")
		if at == "empty" {
			os.WriteFile(f, nil, 0o600)
		}
		if _, err := New(d).Encrypt([]byte("k")); err != nil {
			t.Errorf("%s: %v", at, err)
		}
		if st, err := os.Stat(f); err != nil || st.Size() != 32 || st.Mode().Perm() != 0o600 {
			t.Errorf("%s: made %v %v", at, st, err)
		}
	}
}
