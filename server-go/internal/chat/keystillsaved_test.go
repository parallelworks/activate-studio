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
