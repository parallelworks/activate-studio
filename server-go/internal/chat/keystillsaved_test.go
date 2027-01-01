package chat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/modelkeys"
)

// A key removed while the vault cannot be read goes from memory, and the
// person is told it is still saved and must be removed again.
func TestAKeyRemovedFromAVaultNotReadSaysItIsStillSaved(t *testing.T) {
	m, srv, _, _ := newTestModule(t, nil)
	if code, out, _ := send(t, "POST", srv.URL+"/api/me/model-key", `{"key":"sk-first-1234","baseUrl":"https://lab.example.org/v1"}`); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	vault := filepath.Join(m.A.Cfg.IndexBase, "user-credentials.json")
	before, err := os.ReadFile(vault)
	if err != nil || !strings.Contains(string(before), `"last4": "1234"`) {
		t.Fatalf("%v %s", err, before)
	}
	os.Chmod(vault, 0)
	t.Cleanup(func() { os.Chmod(vault, 0o600) })
	if f, err := os.Open(vault); err == nil {
		f.Close()
		t.Skip("the file still reads at mode 000 (root)")
	}
	code, out, _ := send(t, "DELETE", srv.URL+"/api/me/model-key", "")
	if code != 409 || out["error"] != modelkeys.KeyStillSaved {
		t.Fatalf("%d %v", code, out)
	}
	if st := m.Keys.KeyStatus(modelkeys.SingleOwner); st.Last4 == "1234" {
		t.Errorf("still used: %+v", st)
	}
	os.Chmod(vault, 0o600)
	if after, _ := os.ReadFile(vault); string(after) != string(before) {
		t.Errorf("the vault changed:\n%s\n%s", before, after)
	}
}

// With sign-in, a person's own key is not kept in user-credentials.json:
// with that file unreadable, or not JSON, saving one's own key is saved,
// its cookies set and the key used, and the file is left as it is.
func TestOwnKeySavedWithAVaultNotRead(t *testing.T) {
	for _, c := range []struct {
		name, content string
		mode          os.FileMode
	}{{"mode 000", `{"bob":{"blob":"sealed","last4":"abcd","addedAt":"t","expiresAt":null,"baseUrl":null}}`, 0}, {"not JSON", `{"bob":`, 0o600}} {
		t.Run(c.name, func(t *testing.T) {
			s := newKeysStudio(t)
			vault := filepath.Join(s.m.A.Cfg.IndexBase, "user-credentials.json")
			os.WriteFile(vault, []byte(c.content), 0o600)
			os.Chmod(vault, c.mode)
			t.Cleanup(func() { os.Chmod(vault, 0o600) })
			if c.mode == 0 {
				if f, err := os.Open(vault); err == nil {
					f.Close()
					t.Skip("the file still reads at mode 000 (root)")
				}
			}
			code, out, set := s.do("bob", "PUT", "/api/me/model-key", `{"key":"`+bobKey+`"}`, "")
			if code != 200 || len(set) == 0 {
				t.Fatalf("%d %v %v", code, out, set)
			}
			if k, _, _ := s.uses("bob", jar("", set)); k != bobKey {
				t.Errorf("chat uses %q", k)
			}
			os.Chmod(vault, 0o600)
			if b, _ := os.ReadFile(vault); string(b) != c.content {
				t.Errorf("the vault changed: %q", b)
			}
		})
	}
}
