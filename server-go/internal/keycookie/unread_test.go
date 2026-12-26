package keycookie

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// A secret that cannot be read, or is not one, empty too, is never
// replaced: every key sealed with it would be lost. One is made only where
// there is none.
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
	d := t.TempDir()
	f := filepath.Join(d, ".credentials-secret")
	if _, err := New(d).Encrypt([]byte("k")); err != nil {
		t.Errorf("none: %v", err)
	}
	if st, err := os.Stat(f); err != nil || st.Size() != 32 || st.Mode().Perm() != 0o600 {
		t.Errorf("none: made %v %v", st, err)
	}
}

// An empty secret is as a damaged one: kept, shown, and not replaced; the
// notice says that removing it makes a new one, and that the keys saved
// before then have to be entered again. Removed, one is made.
func TestAnEmptySecretIsKept(t *testing.T) {
	d := t.TempDir()
	f := filepath.Join(d, ".credentials-secret")
	os.WriteFile(f, nil, 0o600)
	s := New(d)
	if _, err := s.Encrypt([]byte("k")); err == nil || !strings.Contains(err.Error(), ".credentials-secret") || !strings.Contains(err.Error(), "it is empty") {
		t.Errorf("sealed with an empty secret: %v", err)
	}
	if st, err := os.Stat(f); err != nil || st.Size() != 0 {
		t.Errorf("replaced: %v %v", st, err)
	}
	var h []unread.Held
	for _, x := range unread.HeldFiles() {
		if x.File == f {
			h = append(h, x)
		}
	}
	if len(h) != 1 || !strings.Contains(h[0].Admin, "Removing the file makes a new secret, and the keys saved before then have to be entered again.") {
		t.Fatalf("%+v", h)
	}
	os.Remove(f)
	if _, err := s.Encrypt([]byte("k")); err != nil {
		t.Errorf("once removed: %v", err)
	}
	if st, err := os.Stat(f); err != nil || st.Size() != 32 {
		t.Errorf("removed: made %v %v", st, err)
	}
	for _, x := range unread.HeldFiles() {
		if x.File == f {
			t.Errorf("still held: %+v", x)
		}
	}
}

// A new secret is put in place whole: written beside it, synced and linked
// into place, so it is never there empty, after a kill or a power cut
// either. One another process put there meanwhile is the secret; where the
// folder takes no links it is made in place, as before.
func TestANewSecretIsNeverThereEmpty(t *testing.T) {
	old := Link
	t.Cleanup(func() { Link = old })
	d := t.TempDir()
	f := filepath.Join(d, ".credentials-secret")
	Link = func(from, to string) error {
		if _, err := os.Stat(to); err == nil {
			t.Errorf("the secret was there before it was linked")
		}
		if b, err := os.ReadFile(from); err != nil || len(b) != 32 {
			t.Errorf("linked before it was written whole: %d %v", len(b), err)
		}
		if st, err := os.Stat(from); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("the file beside it: %v %v", st, err)
		}
		return old(from, to)
	}
	s := New(d)
	if _, err := s.Encrypt([]byte("k")); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(f); err != nil || st.Size() != 32 || st.Mode().Perm() != 0o600 {
		t.Errorf("made %v %v", st, err)
	}
	if left, _ := filepath.Glob(filepath.Join(d, ".credentials-secret.*")); len(left) != 0 {
		t.Errorf("left beside it: %v", left)
	}

	// Another process put one there meanwhile: that one is used, and it
	// is not written over.
	d = t.TempDir()
	f = filepath.Join(d, ".credentials-secret")
	theirs := strings.Repeat("t", 32)
	Link = func(from, to string) error {
		os.WriteFile(to, []byte(theirs), 0o600)
		return old(from, to)
	}
	s = New(d)
	blob, err := s.Encrypt([]byte("k"))
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(f); string(b) != theirs {
		t.Errorf("written over: %q", b)
	}
	if plain, err := New(d).Decrypt(blob); err != nil || string(plain) != "k" {
		t.Errorf("not sealed with theirs: %q %v", plain, err)
	}
	if left, _ := filepath.Glob(filepath.Join(d, ".credentials-secret.*")); len(left) != 0 {
		t.Errorf("left beside it: %v", left)
	}

	// No links in this folder: made in place.
	d = t.TempDir()
	f = filepath.Join(d, ".credentials-secret")
	Link = func(from, to string) error {
		return &os.LinkError{Op: "link", Old: from, New: to, Err: errors.ErrUnsupported}
	}
	if _, err := New(d).Encrypt([]byte("k")); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(f); err != nil || st.Size() != 32 || st.Mode().Perm() != 0o600 {
		t.Errorf("made in place: %v %v", st, err)
	}
	if left, _ := filepath.Glob(filepath.Join(d, ".credentials-secret.*")); len(left) != 0 {
		t.Errorf("left beside it: %v", left)
	}
}
