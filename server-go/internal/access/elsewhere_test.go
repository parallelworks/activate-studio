package access

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pw signed in only to another platform: Settings, Accounts is given
// where, and what this Studio uses, in the words every page has for it.
// Signed in to the Studio's platform, it is null.
func TestAccountsSaysWherePwIsSignedIn(t *testing.T) {
	viewer := map[string]any{"authEnabled": false, "user": nil, "cred": nil, "keyStatus": map[string]any{"mode": "none"}, "sharedLast4": nil}
	for name, c := range map[string]struct{ server, want string }{
		"elsewhere": {"other.example", "pw on this computer is signed in to other.example; this Studio uses platform-a.example.com"},
		"here":      {"platform-a.example.com", ""},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			os.WriteFile(filepath.Join(dir, "credentials"), []byte(`{"currentIdentity":"theirs","identities":{"theirs":{"server":"`+c.server+`","token":"pwt_x.y"}}}`), 0o600)
			s := newStudio(t, map[string]string{"PATH": "/usr/bin:/bin", "PW_CLI": "/nonexistent", "PW_CREDENTIALS_DIR": dir,
				"PW_GATEWAY_URL": "https://platform-a.example.com/api/openai/v1"}, newNode(t, viewer))
			_, body, _ := s.do("GET", "/api/access", nil)
			got, _ := body["signedInElsewhere"].(string)
			if c.want == "" && body["signedInElsewhere"] != nil || !strings.Contains(got, c.want) {
				t.Fatalf("%v", body["signedInElsewhere"])
			}
		})
	}
}
