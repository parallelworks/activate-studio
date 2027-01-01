package agentsites

import (
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// This computer is a pw code site on a Studio of one only while the Studio
// has ACTIVATE: its pw code signs in with it.
func TestThisComputerIsASiteOnlyWithActivate(t *testing.T) {
	site := func(env map[string]string) (*Sites, *platform.Platform) {
		env["PW_CREDENTIALS_DIR"] = t.TempDir()
		p := platform.New(platform.Options{IndexBase: t.TempDir(), Home: t.TempDir(), LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }})
		return &Sites{P: p}, p
	}
	if s, _ := site(map[string]string{}); s.LocalSiteAllowed(false) {
		t.Fatal("no ACTIVATE at all")
	}
	s, p := site(map[string]string{"PW_API_KEY": "owner-key"})
	if !s.LocalSiteAllowed(false) || s.LocalSiteAllowed(true) {
		t.Fatal("with ACTIVATE: a site on a Studio of one only")
	}
	os.WriteFile(filepath.Join(p.IndexBase(), "access.json"), []byte(`{"stopped": true}`), 0o644)
	p.Stop(true)
	if s.LocalSiteAllowed(false) {
		t.Fatal("after Stop using the pw CLI")
	}
	if s, _ := site(map[string]string{"PW_API_KEY": "owner-key", "AGENT_LOCAL_SITE": "0"}); s.LocalSiteAllowed(false) {
		t.Fatal("AGENT_LOCAL_SITE=0")
	}
}

// The key saved under Settings, Accounts for the Studio's platform makes it
// one too, as it turns this computer's pw code on (pwcode/accountskey.go);
// one for another platform does not.
func TestThisComputerIsASiteWithTheKeySavedInAccounts(t *testing.T) {
	pwcode.TestPlatformCheck(true)
	t.Cleanup(func() { pwcode.TestPlatformCheck(false) })
	state, err := os.MkdirTemp("", "pwk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(state) })
	env := map[string]string{"PW_CREDENTIALS_DIR": t.TempDir(), "XDG_STATE_HOME": state, "PW_GATEWAY_URL": "https://studio.example/api/openai/v1"}
	p := platform.New(platform.Options{IndexBase: t.TempDir(), Home: t.TempDir(), LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }})
	key := ""
	p.OwnKeys = func(_ *http.Request, owner string) (*platform.Cred, *platform.Cred) {
		if owner != platform.SingleOwner || key == "" {
			return nil, nil
		}
		return &platform.Cred{Key: key}, nil
	}
	s := &Sites{P: p, Daemon: pwcode.New(p)}
	if s.LocalSiteAllowed(false) {
		t.Fatal("with no key")
	}
	key = "pwt_" + base64.RawURLEncoding.EncodeToString([]byte("other.example")) + ".made-up"
	if s.LocalSiteAllowed(false) {
		t.Fatal("with another platform's key")
	}
	key = "pwt_" + base64.RawURLEncoding.EncodeToString([]byte("studio.example")) + ".made-up"
	if !s.LocalSiteAllowed(false) || s.LocalSiteAllowed(true) {
		t.Fatal("with the key: a site on a Studio of one only")
	}
}
