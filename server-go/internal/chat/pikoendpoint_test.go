//go:build !windows

package chat

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/pikoinstall"
)

// A key changed in the Studio changes it for piko too: the endpoint the
// Studio gave piko takes the new key the moment it is saved, and an
// endpoint piko cannot take is handed nothing.
func TestAKeyChangedInTheStudioChangesItForPiko(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("STUDIO_PIKO_SETUP", "on")
	t.Setenv("STUDIO_PIKO_TOKEN", "file")
	m, srv, _, _ := newTestModule(t, nil)
	pk := pikoinstall.Of(m.A)
	// A pw whose piko keeps its list as piko does, for add alone.
	pw := filepath.Join(t.TempDir(), "pw")
	os.WriteFile(pw, []byte(`#!/bin/sh
f="$XDG_CONFIG_HOME/pw/inference-servers.json"; mkdir -p "$(dirname "$f")"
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
	if e == nil || e.Token != "sk-first-1234" || e.Host() != "lab.example.org" {
		t.Fatalf("%+v", e)
	}
	name, err := pk.Hand(context.Background(), *e, "")
	if err != nil {
		t.Fatal(err)
	}
	tok := filepath.Join(m.A.Cfg.IndexBase, "piko", "tokens", name)
	if code, out, _ := send(t, "POST", srv.URL+"/api/me/model-key", `{"key":"sk-second-5678","baseUrl":"https://lab.example.org/v1"}`); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	if b, _ := os.ReadFile(tok); strings.TrimSpace(string(b)) != "sk-second-5678" {
		t.Fatalf("piko's token: %q", b)
	}
}
