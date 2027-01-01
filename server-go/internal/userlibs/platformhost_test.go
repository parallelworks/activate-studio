package userlibs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestThePwCLINamesThePlatformWithItsPort: the index workflow's pw runs
// name the Studio's platform with its port where it is https and not on
// 443, and by its host name alone where it is not https, as before.
func TestThePwCLINamesThePlatformWithItsPort(t *testing.T) {
	for _, c := range []struct{ base, want string }{
		{"https://platform.test:8443/api/openai/v1", "--platform-host platform.test:8443"},
		{"https://platform.test/api/openai/v1", "--platform-host platform.test"},
		{"http://platform.test:8080/api/openai/v1", "--platform-host platform.test"},
	} {
		bin := t.TempDir()
		log := filepath.Join(bin, "pw.log")
		pwBin := filepath.Join(bin, "pw")
		exe(t, pwBin, "#!/bin/sh\necho \"$*\" >> "+log+"\necho '[]'\n")
		// The stand-in is named before the Studio finds its CLI.
		h := newHarness(t, map[string]string{"PW_GATEWAY_URL": c.base, "PW_CLI": pwBin})
		if _, err := h.m.pw(context.Background(), []string{"clusters", "ls"}, "cli-key", 10*time.Second); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(log)
		if got := strings.TrimSpace(string(b)); got != "clusters ls "+c.want {
			t.Errorf("%s: pw ran with %q, want %q", c.base, got, "clusters ls "+c.want)
		}
	}
}

// With no key of the person's, the index workflow's pw names the context
// of pw's on the Studio's platform; where pw has contexts and none is on
// it, pw is not run and the answer says why; where pw has none at all, it
// runs as before.
func TestThePwCLIWithNoKeyNamesTheStudiosContext(t *testing.T) {
	for _, c := range []struct {
		what  string
		ids   string
		want  string
		error string
	}{
		{"no context at all", "", "clusters ls --platform-host platform.test", ""},
		{"one on the Studio's platform", `{"identities":{"e":{"server":"elsewhere.test","apikey":"made-up"},"s":{"server":"platform.test","token":"tok"}},"currentIdentity":"e"}`, "clusters ls --context s --platform-host platform.test", ""},
		{"only elsewhere", `{"identities":{"e":{"server":"elsewhere.test","apikey":"made-up"}},"currentIdentity":"e"}`, "", "pw on this computer is signed in to elsewhere.test; this Studio uses platform.test,"},
	} {
		bin := t.TempDir()
		log := filepath.Join(bin, "pw.log")
		pwBin := filepath.Join(bin, "pw")
		exe(t, pwBin, "#!/bin/sh\necho \"$*\" >> "+log+"\necho '[]'\n")
		h := newHarness(t, map[string]string{"PW_CLI": pwBin})
		if c.ids != "" {
			os.MkdirAll(h.env["PW_CREDENTIALS_DIR"], 0o700)
			os.WriteFile(filepath.Join(h.env["PW_CREDENTIALS_DIR"], "credentials"), []byte(c.ids), 0o600)
		}
		_, err := h.m.pw(context.Background(), []string{"clusters", "ls"}, "", 10*time.Second)
		b, _ := os.ReadFile(log)
		if c.error != "" {
			if err == nil || !strings.HasPrefix(err.Error(), c.error) || len(b) != 0 {
				t.Errorf("%s: %v, pw ran %q", c.what, err, b)
			}
			continue
		}
		if got := strings.TrimSpace(string(b)); err != nil || got != c.want {
			t.Errorf("%s: %v, pw ran with %q, want %q", c.what, err, got, c.want)
		}
	}
}
