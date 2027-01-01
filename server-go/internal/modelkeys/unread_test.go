package modelkeys

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The saved keys are never written over a file the Studio could not read:
// a key saved or removed is refused, or not written, and the file is read
// again at the next try. One that is not JSON is set aside.
func TestAVaultNotReadIsNotWrittenOver(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("modes")
	}
	dir := t.TempDir()
	s := New(dir, func() bool { return false })
	file := filepath.Join(dir, "user-credentials.json")
	held := `{"someone":{"blob":"sealed","last4":"abcd","addedAt":"t","expiresAt":null,"baseUrl":null}}`
	os.WriteFile(file, []byte(held), 0)
	err := s.Set(SingleOwner, key, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "user-credentials.json") {
		t.Errorf("not refused: %v", err)
	}
	// A key removed is not used now, but it is still in the file: said, so
	// it is removed again once the file reads, not used again.
	for _, err := range []error{s.Clear(SingleOwner), s.ClearOne(SingleOwner, true), s.ClearShared()} {
		if err == nil || !strings.Contains(err.Error(), KeyStillSaved) {
			t.Errorf("removal: %v", err)
		}
	}
	if s.ResolveKey("") != nil {
		t.Error("a removed key in use")
	}
	// Someone whose keys are not kept in the file is not told so.
	if err := s.Clear("someone"); err != nil {
		t.Errorf("a key not kept in the file: %v", err)
	}
	s.ScrubPersonal()
	os.Chmod(file, 0o600)
	if b, _ := os.ReadFile(file); string(b) != held {
		t.Errorf("written over: %s", b)
	}
	if err := s.Set(SingleOwner, key, nil, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(file); !strings.Contains(string(b), "someone") {
		t.Errorf("after the save: %s", b)
	}
	os.WriteFile(file, []byte(`{"someone":`), 0o600)
	s.ResolveKey("")
	if b, _ := os.ReadFile(file); string(b) != `{"someone":` {
		t.Errorf("moved by a read: %q", b)
	}
	if err := s.Set(SingleOwner, key, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := filepath.Glob(filepath.Join(dir, "unread", "user-credentials.json.*")); len(got) != 1 {
		t.Errorf("not set aside: %v", got)
	}
}

// With sign-in, a person's own key is not kept in the vault: one that
// cannot be read, or is not JSON, does not decide. The key is saved and
// used, and the file, read only to take an old entry of theirs out, is
// left as it is; so is it by the start's scrub and a sign out.
func TestOwnKeysDoNotHangOnAVaultNotRead(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("modes")
	}
	held := `{"alice":{"blob":"sealed","last4":"abcd","addedAt":"t","expiresAt":null,"baseUrl":null}}`
	for _, c := range []struct {
		name, content string
		mode          os.FileMode
	}{{"mode 000", held, 0}, {"not JSON", `{"alice":`, 0o600}} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			s := New(dir, func() bool { return true })
			file := filepath.Join(dir, "user-credentials.json")
			os.WriteFile(file, []byte(c.content), 0o600)
			os.Chmod(file, c.mode)
			if err := s.SetPersist("alice", key, nil, nil, true); err != nil {
				t.Errorf("own key: %v", err)
			}
			if k := s.ResolveKey("alice"); k == nil || k.Key != key {
				t.Errorf("own key not used: %+v", k)
			}
			if n := s.ScrubPersonal(); n != 0 {
				t.Errorf("scrubbed %d", n)
			}
			if err := s.Clear("alice"); err != nil {
				t.Errorf("sign out: %v", err)
			}
			os.Chmod(file, 0o600)
			if b, _ := os.ReadFile(file); string(b) != c.content {
				t.Errorf("file changed: %q", b)
			}
			if got, _ := filepath.Glob(filepath.Join(dir, "unread", "*")); len(got) != 0 {
				t.Errorf("set aside: %v", got)
			}
		})
	}
}

// A key removed from a vault that is not JSON is still in it, and would be
// back once the file is repaired: said as for one not readable, and the
// file is left where it is.
func TestAKeyRemovedFromAVaultNotJSONIsStillSaved(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, func() bool { return false })
	file := filepath.Join(dir, "user-credentials.json")
	held := `{"single":`
	os.WriteFile(file, []byte(held), 0o600)
	for _, err := range []error{s.Clear(SingleOwner), s.ClearOne(SingleOwner, false), s.ClearShared()} {
		if err == nil || !strings.Contains(err.Error(), KeyStillSaved) {
			t.Errorf("removal: %v", err)
		}
	}
	if b, _ := os.ReadFile(file); string(b) != held {
		t.Errorf("file changed: %q", b)
	}
	if got, _ := filepath.Glob(filepath.Join(dir, "unread", "*")); len(got) != 0 {
		t.Errorf("set aside: %v", got)
	}
}
