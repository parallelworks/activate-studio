package agentsites

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// TestSitesNameThePlatformWithItsPort: pw ssh to a site names the Studio's
// platform with its port where it is https and not on 443.
func TestSitesNameThePlatformWithItsPort(t *testing.T) {
	for _, c := range []struct{ base, want string }{
		{"https://platform.test:8443/api/openai/v1", "platform.test:8443"},
		{"https://platform.test/api/openai/v1", "platform.test"},
		{"http://platform.test:8080/api/openai/v1", "platform.test"},
	} {
		env := map[string]string{"PW_GATEWAY_URL": c.base}
		p := platform.New(platform.Options{IndexBase: t.TempDir(), Home: t.TempDir(), LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }})
		if got, _ := p.PlatformFlags("pwt_made-up.key"); !slices.Equal(got, []string{"--platform-host", c.want}) {
			t.Errorf("%s: %q, want %q", c.base, got, c.want)
		}
	}
}

// A command on a site with no key of the person's is not run where pw has
// contexts and none is on the Studio's platform; with none at all it runs
// as before.
func TestASiteCommandWithNoKeyIsNotSentElsewhere(t *testing.T) {
	for _, c := range []struct {
		what, ids string
		refused   bool
	}{
		{"no context at all", "", false},
		{"only elsewhere", `{"identities":{"e":{"server":"elsewhere.test","apikey":"made-up"}},"currentIdentity":"e"}`, true},
	} {
		dir, creds := t.TempDir(), t.TempDir()
		log := filepath.Join(dir, "pw.log")
		cli := filepath.Join(dir, "pw")
		os.WriteFile(cli, []byte("#!/bin/sh\necho \"$*\" >> "+log+"\n"), 0o755)
		if c.ids != "" {
			os.WriteFile(filepath.Join(creds, "credentials"), []byte(c.ids), 0o600)
		}
		env := map[string]string{"PW_GATEWAY_URL": "https://platform.test:8443/api/openai/v1", "PW_CREDENTIALS_DIR": creds, "PW_CLI": cli}
		p := platform.New(platform.Options{IndexBase: t.TempDir(), Home: t.TempDir(), LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }})
		_, err := (&Sites{P: p}).onSite(context.Background(), "pw://me/cluster-a", "", "true")
		b, _ := os.ReadFile(log)
		var se *platform.SignedInElsewhere
		if c.refused {
			if !errors.As(err, &se) || len(b) != 0 {
				t.Errorf("%s: %v, pw ran %q", c.what, err, b)
			}
			continue
		}
		if got := strings.TrimSpace(string(b)); err != nil || got != "ssh --platform-host platform.test:8443 pw://me/cluster-a true" {
			t.Errorf("%s: %v, pw ran %q", c.what, err, got)
		}
	}
}
