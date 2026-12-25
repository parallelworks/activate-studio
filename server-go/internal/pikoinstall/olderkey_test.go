//go:build !windows

package pikoinstall

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// Whether piko holds the key saved in Settings, Accounts decides a refused
// key's way out: the same key is put right in Accounts; an older one (a
// change that did not reach piko) is mended by giving it again. The models
// of piko's list say it for the session view (olderKey). A save's change
// gives piko the saved key, and then it is the same.
func TestPikoHoldingAnOlderKeyIsKnown(t *testing.T) {
	skipWindows(t)
	pw := []byte(strings.Replace(standPW, "#!/bin/sh\n", "#!/bin/sh\n[ \"$1\" = --version ] && { echo 'pw version v8.5.0'; exit 0; }\n", 1))
	s := newStand(t, pw)
	s.release(pw, "v8.5.0")
	// Each way piko keeps a key: a file, and the Keychain (every Mac),
	// where the stand-in pw keeps what it was given on standard input.
	for _, way := range []string{"file", "keychain"} {
		t.Run(way, func(t *testing.T) {
			m, mux := installing(t, s)
			m.Base = t.TempDir()
			if way == "keychain" {
				m.keychainHere = true
			} else {
				m.Getenv = withEnv(m.Getenv, "STUDIO_PIKO_TOKEN", "file")
			}
			e := &StudioEndpoint{URL: "https://refuses.example.org/v1", Token: "tok-wrong"}
			m.StudioEndpoint = func() *StudioEndpoint { c := *e; return &c }
			m.StartEndpoint = func(context.Context) error { return nil }
			if w := call(mux, "POST", "/api/piko/install", `{"install":true,"useEndpoint":true}`); w.Code != http.StatusAccepted {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			wait(t, m)
			name := m.Handed()
			if name != "refuses" {
				t.Fatalf("handed %q", name)
			}
			if h := m.readHanded()[name]; h.Token != way {
				t.Fatalf("piko keeps the key as %q, not %s", h.Token, way)
			}
			// The key piko was given is the saved one.
			if m.OlderKey(name) {
				t.Error("the same key read as older")
			}
			if m.OlderKey("mine") || m.OlderKey("") {
				t.Error("an entry not the Studio's read as older")
			}

			// A key saved whose change did not reach piko.
			e.Token = "tok-right"
			if !m.OlderKey(name) {
				t.Error("an older key in piko not known")
			}
			// Its endpoint refuses the old key, so the entry is in failed.
			if w := call(mux, "GET", "/api/piko/models", ""); !strings.Contains(w.Body.String(), `"endpoint":"refuses","host":"refuses.example.org","error":"refuses.example.org did not list its models: model discovery failed (HTTP 401)","olderKey":true`) {
				t.Errorf("models: %s", w.Body)
			}

			// The save's change gives it (noted as pending until then), and then
			// it is the same key.
			m.FollowLater(func() *StudioEndpoint { c := *e; return &c })
			if !m.Settled(20 * time.Second) {
				t.Fatal("the save's change did not end")
			}
			if m.OlderKey(name) || m.readHanded()[name].Pending {
				t.Errorf("still older after the save's change: %s", m.FollowError())
			}
			if w := call(mux, "GET", "/api/piko/models", ""); strings.Contains(w.Body.String(), "olderKey") {
				t.Errorf("models once the same key: %s", w.Body)
			}
			if k := pikoKey(t, m, name); k != "tok-right" {
				t.Errorf("piko's key (%s): %q", way, k)
			}
		})
	}

	// With nothing handed, the start follows nothing.
	e := &StudioEndpoint{URL: "https://refuses.example.org/v1", Token: "tok-wrong"}
	m2, _ := installing(t, s)
	m2.Base = t.TempDir()
	asked := false
	m2.StudioEndpoint = func() *StudioEndpoint { asked = true; return e }
	m2.FollowAtStart(m2.StudioEndpoint)
	if !m2.Settled(10*time.Second) || m2.Handed() != "" || asked {
		t.Error("a start with nothing handed followed something")
	}
}

// pikoKey is the key piko holds for entry name: its file's, or on the
// Keychain's way what the stand-in pw was given on standard input.
func pikoKey(t *testing.T, m *Module, name string) string {
	t.Helper()
	h := m.readHanded()[name]
	if h.Token == "file" {
		b, _ := os.ReadFile(h.File)
		return strings.TrimSpace(string(b))
	}
	d, _ := os.ReadFile(m.ListFile())
	var l map[string]map[string]any
	json.Unmarshal(d, &l)
	k, _ := l[name]["_key"].(string)
	return strings.TrimSpace(k)
}
