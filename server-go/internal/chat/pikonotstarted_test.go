package chat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// No key in the Studio, and pw signed in only to another platform: the
// engine says where pw is signed in and which platform the Studio uses,
// not to sign pw in; an earlier chat says the same; and Settings, piko gives the same reason for no limit
// shown, not that piko is not running yet.
func TestPikoSaysWherePwIsSignedInWhenItStartsNothingHere(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "credentials"), []byte(`{"currentIdentity":"theirs","identities":{"theirs":{"server":"other.example","token":"pwt_x.y"}}}`), 0o600)
	m, base := pwModule(t, &fakePW{script: helloTurn}, map[string]string{"PW_API_KEY": "", "PW_CODE_SOCKET": filepath.Join(dir, "none.sock"),
		"PW_CREDENTIALS_DIR": dir, "PW_GATEWAY_URL": "https://studio.example/api/openai/v1"})
	said := "signed in to other.example; this Studio uses studio.example"
	menu := get(t, base+"/api/chat/engine")
	if b, _ := json.Marshal(menu); menu["pwcode"] != false || !strings.Contains(string(b), said) || strings.Contains(string(b), "sign the pw CLI in") {
		t.Errorf("engine: %s", b)
	}
	// An earlier chat whose piko is not reached says the same.
	if got := m.notStarted(); !strings.Contains(got, said) {
		t.Errorf("an earlier chat: %s", got)
	}
	policy := get(t, base+"/api/chat/pwcode/policy")
	if b, _ := json.Marshal(policy); !strings.Contains(string(b), said) || policy["stopped"] != nil {
		t.Errorf("policy: %s", b)
	}
}
