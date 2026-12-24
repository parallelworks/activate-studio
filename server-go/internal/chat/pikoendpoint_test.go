//go:build !windows

package chat

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/modelkeys"
	"github.com/parallelworks/activate-studio/server-go/internal/pikoinstall"
)

// pikoBed is a chat module on a Studio of one with piko's install on, a pw
// whose piko keeps its list as piko does (add and remove, each call
// written to ran), and the Studio's endpoint saved and handed to piko.
func pikoBed(t *testing.T) (m *Module, base string, pk *pikoinstall.Module, ran, token string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("STUDIO_PIKO_SETUP", "on")
	t.Setenv("STUDIO_PIKO_TOKEN", "file")
	m, srv, _, _ := newTestModule(t, nil)
	pk = pikoinstall.Of(m.A)
	bin := t.TempDir()
	pw, ran := filepath.Join(bin, "pw"), filepath.Join(bin, "ran")
	os.WriteFile(pw, []byte(`#!/bin/sh
echo "$*" >> "$(dirname "$0")/ran"
f="$XDG_CONFIG_HOME/pw/inference-servers.json"; mkdir -p "$(dirname "$f")"
case "$3" in
remove) echo '{}' > "$f"; exit 0;;
add) ;;
*) exit 0;;
esac
for a; do last=$a; done
while [ $# -gt 0 ]; do case $1 in --url) url=$2; shift;; --api-key-file) file=$2; shift;; esac; shift; done
printf '{"%s": {"url": "%s", "apiKeyFile": "%s"}}' "$last" "$url" "$file" > "$f"
`), 0o755)
	pk.FindPW = func() string { return pw }
	pk.Home = home
	if code, out, _ := send(t, "POST", srv.URL+"/api/me/model-key", `{"key":"sk-first-1234","baseUrl":"https://lab.example.org/v1"}`); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	e := m.studioEndpointForPiko()
	if e == nil || e.Token != "sk-first-1234" || e.Host() != "lab.example.org" || !e.Kept {
		t.Fatalf("%+v", e)
	}
	name, err := pk.Hand(context.Background(), *e, "")
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(ran)
	return m, srv.URL, pk, ran, filepath.Join(m.A.Cfg.IndexBase, "piko", "tokens", name)
}

// A key changed in the Studio changes it for piko too, after the save.
func TestAKeyChangedInTheStudioChangesItForPiko(t *testing.T) {
	_, base, pk, _, tok := pikoBed(t)
	if code, out, _ := send(t, "POST", base+"/api/me/model-key", `{"key":"sk-second-5678","baseUrl":"https://lab.example.org/v1"}`); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	if !pk.Settled(10 * time.Second) {
		t.Fatal("not settled")
	}
	if b, _ := os.ReadFile(tok); strings.TrimSpace(string(b)) != "sk-second-5678" {
		t.Fatalf("piko's token: %q", b)
	}
}

// Only the person's removal of the endpoint takes piko's entry away: not
// the ACTIVATE key saved or cleared, nor an endpoint the Studio cannot read
// now. And none of those runs piko.
func TestPikoKeepsItsEndpointUntilThePersonRemovesIt(t *testing.T) {
	m, base, pk, ran, tok := pikoBed(t)
	kept := func(what string) {
		t.Helper()
		if !pk.Settled(10 * time.Second) {
			t.Fatalf("%s: not settled", what)
		}
		if pk.Handed() == "" {
			t.Fatalf("%s: piko's entry is gone", what)
		}
		if b, _ := os.ReadFile(tok); strings.TrimSpace(string(b)) != "sk-first-1234" {
			t.Fatalf("%s: piko's token %q", what, b)
		}
		if b, _ := os.ReadFile(ran); len(b) != 0 {
			t.Fatalf("%s: piko ran %q", what, b)
		}
	}
	if code, out, _ := send(t, "POST", base+"/api/me/model-key", `{"key":"pwt_activate.key"}`); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	kept("the ACTIVATE key saved")
	if code, out, _ := send(t, "POST", base+"/api/me/model-key/clear", `{"which":"activate"}`); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	kept("the ACTIVATE key cleared")
	vault := filepath.Join(m.A.Cfg.IndexBase, "user-credentials.json")
	good, _ := os.ReadFile(vault)
	os.WriteFile(vault, []byte("{not a vault"), 0o600)
	if m.studioEndpointForPiko() != nil {
		t.Fatal("read a vault that does not open")
	}
	m.A.Providers.ForgetCredential(modelkeys.SingleOwner)
	kept("the endpoint unreadable")
	os.WriteFile(vault, good, 0o600)
	if code, out, _ := send(t, "POST", base+"/api/me/model-key/clear", `{"which":"endpoint"}`); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	if !pk.Settled(10*time.Second) || pk.Handed() != "" {
		t.Fatal("the person removed the endpoint, and piko's entry stays")
	}
	if _, err := os.Stat(tok); !os.IsNotExist(err) {
		t.Fatalf("its token file stays: %v", err)
	}
}

// A chat on the person's own endpoint runs no Studio tool that sends its
// text to another model, and says why; other chats run them.
func TestAnEndpointChatSendsNoTextOn(t *testing.T) {
	m, _, _, _ := newTestModule(t, nil)
	on := &conversations.PWCodeLink{Session: "s1", Endpoint: "lab"}
	for _, name := range []string{"suggest_labels", "delegate"} {
		if why := m.chatToolOff(name, on); !strings.Contains(why, "own endpoint lab") || !strings.Contains(why, "did not run") {
			t.Errorf("%s: %q", name, why)
		}
		if why := m.chatToolOff(name, &conversations.PWCodeLink{Session: "s1"}); why != "" {
			t.Errorf("%s off the endpoint: %q", name, why)
		}
	}
	for _, name := range []string{"search_kb", "read_kb_file", "task_status"} {
		if why := m.chatToolOff(name, on); why != "" {
			t.Errorf("%s: %q", name, why)
		}
	}
}
