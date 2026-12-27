package pikoinstall

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pw upgrade reads the platform's version with no sign-in: it runs in an
// empty home of its own, removed after, with only what it needs of the
// Studio's environment, so neither the person's stored sign-in nor one in
// the environment goes with it.
func TestUpgradeRunsWithNoSignIn(t *testing.T) {
	skipWindows(t)
	m := testModule(t, map[string]string{
		"STUDIO_PIKO_SETUP":  "on",
		"HTTPS_PROXY":        "http://proxy.example:3128",
		"NO_PROXY":           "localhost",
		"SSL_CERT_FILE":      "/etc/ssl/bed-ca.pem",
		"LANG":               "C.UTF-8",
		"PW_API_KEY":         "key-of-the-person",
		"PW_CREDENTIALS_DIR": "/somewhere/pw",
		"PW_CONTEXT":         "other",
		"PW_PLATFORM_HOST":   "other.example",
		"XDG_CONFIG_HOME":    "/home/person/.config",
	})
	// The person's own sign-in, which must stay where it is.
	cred := filepath.Join(m.Home, ".config", "pw", "credentials")
	os.MkdirAll(filepath.Dir(cred), 0o700)
	os.WriteFile(cred, []byte(`{"contexts":{"default":{"platform_host":"platform.example","token":"tok"}}}`), 0o600)

	rec := filepath.Join(t.TempDir(), "rec")
	pw := filepath.Join(t.TempDir(), "pw")
	script := "#!/bin/sh\n{ echo \"pwd=$(pwd -P)\"; echo \"homereal=$(cd \"$HOME\" && pwd -P)\"; echo \"args=$*\"; env; echo \"files=$(ls -A \"$HOME\" | tr '\\n' ' ')\"; } > " + rec + "\necho 'pw upgraded'\n"
	if err := os.WriteFile(pw, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := m.upgrade(t.Context(), pw, "platform.example")
	if err != nil || !strings.Contains(out, "pw upgraded") {
		t.Fatalf("%q %v", out, err)
	}
	raw, err := os.ReadFile(rec)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, l := range strings.Split(string(raw), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok {
			got[k] = v
		}
	}
	// Compared as the folders really are (macOS's temporary folder is
	// reached through a link), read while pw upgrade's home was there.
	home := got["HOME"]
	personal, _ := filepath.EvalSymlinks(m.Home)
	if home == "" || got["homereal"] == "" || got["homereal"] == personal || got["pwd"] != got["homereal"] || strings.TrimSpace(got["files"]) != "" {
		t.Errorf("home %q (%q), folder %q, in it %q; the person's home is %q", home, got["homereal"], got["pwd"], got["files"], personal)
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Errorf("the home pw upgrade had is still there: %v", err)
	}
	if got["args"] != "upgrade --platform-host platform.example" {
		t.Errorf("args %q", got["args"])
	}
	for k, want := range map[string]string{
		"PATH": "/usr/bin:/bin", "HTTPS_PROXY": "http://proxy.example:3128", "NO_PROXY": "localhost",
		"SSL_CERT_FILE": "/etc/ssl/bed-ca.pem", "LANG": "C.UTF-8",
	} {
		if got[k] != want {
			t.Errorf("%s is %q, want %q", k, got[k], want)
		}
	}
	for _, k := range []string{"PW_API_KEY", "PW_CREDENTIALS_DIR", "PW_CONTEXT", "PW_PLATFORM_HOST", "XDG_CONFIG_HOME", "STUDIO_PIKO_SETUP"} {
		if v, ok := got[k]; ok {
			t.Errorf("%s=%s went to pw upgrade", k, v)
		}
	}
	if b, err := os.ReadFile(cred); err != nil || !strings.Contains(string(b), `"tok"`) {
		t.Errorf("the person's sign-in: %q %v", b, err)
	}
}
