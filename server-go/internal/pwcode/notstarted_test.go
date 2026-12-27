package pwcode

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// This computer's daemon not reached, where the Studio starts none as pw is
// signed in only to another platform: each page reading it gets the reason
// the chat gives, not what the socket said. With pw signed in nowhere a
// daemon would start, and the error is what it was.
func TestADaemonNotStartedHereSaysWhy(t *testing.T) {
	for name, creds := range map[string]string{
		"signed in elsewhere": `{"currentIdentity":"theirs","identities":{"theirs":{"server":"other.example","token":"pwt_x.y"}}}`,
		"signed in nowhere":   `{"identities":{}}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			os.WriteFile(filepath.Join(dir, "credentials"), []byte(creds), 0o600)
			pw := filepath.Join(dir, "pw")
			os.WriteFile(pw, []byte("#!/bin/sh\nexit 0\n"), 0o755)
			s := New(newPlatform(t, map[string]string{"PW_CODE_SOCKET": filepath.Join(dir, "none.sock"), "PW_CREDENTIALS_DIR": dir,
				"PW_GATEWAY_URL": "https://" + studioHost + "/api/openai/v1", "PW_CLI": pw}))
			_, err := ListSessions(context.Background(), s.Local())
			why := NotStartedWhy(err)
			if name == "signed in nowhere" {
				if why != "" || s.NotStarted() != nil {
					t.Fatalf("said %q", why)
				}
				return
			}
			if !strings.Contains(why, "signed in to other.example; this Studio uses "+studioHost) || strings.Contains(why, "unreachable") {
				t.Fatalf("said %q (%v)", why, err)
			}
			if s.NotStarted() == nil || s.NotStarted().Error() != why {
				t.Fatalf("NotStarted %v", s.NotStarted())
			}
		})
	}
}
