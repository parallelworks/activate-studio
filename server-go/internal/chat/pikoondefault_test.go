//go:build !windows

package chat

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// standInPW is a pw that says its version and lists no endpoint, named by
// PW_CLI, so piko is installed here whatever this computer has.
func standInPW(t *testing.T) map[string]string {
	t.Helper()
	pw := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(pw, []byte("#!/bin/sh\n[ \"$1\" = --version ] && echo 'pw version v8.5.0'\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return map[string]string{"PW_CLI": pw}
}

// On a Studio of one with piko's install on, as by default, piko installed
// and neither an endpoint in piko's list nor ACTIVATE: the chat is the
// Studio assistant's, the reason says where to give piko either, and
// piko's daemon is never asked.
func TestAStudioOnByDefaultWithNoEndpointNorSignIn(t *testing.T) {
	f := &fakePW{script: helloTurn, mcp: "ok"}
	m, base := pwModule(t, f, standInPW(t))
	m.A.Providers.PlatformAvailable = func(*http.Request, string) bool { return false }
	m.forgetPWCodeAvailability("")
	out := get(t, base+"/api/chat/engine")
	if out["default"] != "studio" || out["pwcode"] != false || !strings.Contains(fmt.Sprint(out["reason"]), "give piko an endpoint in Settings, piko, or sign in with ACTIVATE") {
		t.Errorf("engine: %v", out)
	}
	c := m.Conv.Create(nil, "")
	sse := post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "model": "m",
		"messages": []any{map[string]any{"role": "user", "content": "What is the budget?"}}})
	if calls, paths := f.took(); strings.Contains(sse, "event: pwcode") || calls != 0 || m.Conv.Get(c.ID).PWCode != nil {
		t.Errorf("piko was asked: %d daemon requests %q\n%s", calls, paths, sse)
	}
}

// There, a piko chat is answered by the Studio assistant, whose note says
// why, and piko is asked nothing.
func TestAPikoChatWithNoEndpointNorSignInFallsBack(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, _ := pwModule(t, f, standInPW(t))
	m.A.Providers.PlatformAvailable = func(*http.Request, string) bool { return false }
	m.forgetPWCodeAvailability("")
	c := pwChat(m, "")
	if out := sendAs(t, m, "", c.ID, "u2", "pwc-1", ""); !strings.Contains(out, "engine_fallback") || strings.Contains(out, "event: error") {
		t.Fatalf("no endpoint, no ACTIVATE: %.300s", out)
	}
	if notes := notesOf(m.Conv.Get(c.ID)); len(notes) != 1 || !strings.Contains(notes[0].Text(), "piko has no endpoint of its own on this computer now") {
		t.Errorf("note: %+v", notes)
	}
	if calls, paths := f.took(); calls != 0 {
		t.Errorf("piko was asked: %d %q", calls, paths)
	}
}
