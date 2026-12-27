package chat

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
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
	// The chat's banner, from the model listing: the same reason, not
	// that there is no credential at all.
	if out := get(t, base+"/api/chat/models"); !strings.Contains(jsonText(out), said) || out["kind"] != "credential" {
		t.Errorf("the banner: %v", out)
	}
	// After Stop using the pw CLI the Studio reads none of pw's sign-ins:
	// the banner says there is no credential, and nothing of pw.
	if err := m.pf.Stop(true); err != nil {
		t.Fatal(err)
	}
	if out := get(t, base+"/api/chat/models"); strings.Contains(jsonText(out), "other.example") || !strings.HasPrefix(jsonText(out["error"]), `"No model credential.`) {
		t.Errorf("the banner after Stop using the pw CLI: %v", out)
	}
	if err := m.pf.Stop(false); err != nil {
		t.Fatal(err)
	}
	// An earlier chat's session, read for its menu and for its transcript:
	// the ordinary refusal, with its status and the same reason.
	conv := m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s-1", Workspace: dir, Model: "stand/model-a"}).ID
	if code, out, _ := send(t, http.MethodGet, base+"/api/chat/pwcode/"+conv, ""); code != http.StatusConflict || !strings.Contains(jsonText(out), said) {
		t.Errorf("the menu's read: %d %v", code, out)
	}
	if code, out, _ := send(t, http.MethodGet, base+"/api/code/machines/"+directMachine+"/sessions/s-1/transcript", ""); code != http.StatusConflict || !strings.Contains(jsonText(out), said) {
		t.Errorf("the transcript: %d %v", code, out)
	}
}

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
