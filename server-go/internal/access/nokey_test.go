package access

import (
	"strings"
	"testing"
)

// An endpoint saved with no key (modelkeys.NoKey, as the page saves a
// server on this computer) is said so, so the key box does not read
// "Stored" where no key of the person's is.
func TestAnEndpointSavedWithNoKeyIsSaidSo(t *testing.T) {
	cli := fakeCLI(t, `[ "$1" = "--version" ] && echo "pw version v7.1.0"`)
	n := newNode(t, map[string]any{"authEnabled": false, "user": nil,
		"cred":      map[string]any{"key": "none", "baseUrl": "http://127.0.0.1:7791/v1", "endpoint": nil},
		"keyStatus": map[string]any{"mode": "stored", "last4": "none", "kind": "api-key"}, "sharedLast4": nil})
	s := newStudio(t, map[string]string{"PW_CREDENTIALS_DIR": credsDir(t), "PW_CLI": cli, "PATH": "/usr/bin:/bin"}, n)
	_, _, raw := s.do("GET", "/api/access", nil)
	if !strings.Contains(raw, `"models":{"source":"endpoint","host":"127.0.0.1:7791","context":null,"baseUrl":"http://127.0.0.1:7791/v1","last4":"none","kind":"api-key","noKey":true}`) {
		t.Fatal(raw)
	}
}
