//go:build !windows

package pikoinstall

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Whether piko holds the key saved in Settings, Accounts decides a refused
// key's way out: the same key is put right in Accounts; an older one (a
// change that did not reach piko) is mended by giving it again. The models
// of piko's list say it for the session view (olderKey). A Studio that
// starts gives piko's entry the saved key once (FollowAtStart), so a key
// saved while its change could not reach piko is piko's after a restart.
func TestPikoHoldingAnOlderKeyIsKnown(t *testing.T) {
	skipWindows(t)
	pw := []byte(strings.Replace(standPW, "#!/bin/sh\n", "#!/bin/sh\n[ \"$1\" = --version ] && { echo 'pw version v8.5.0'; exit 0; }\n", 1))
	s := newStand(t, pw)
	s.release(pw, "v8.5.0")
	m, mux := installing(t, s)
	m.Base = t.TempDir()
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

	// The follow at start gives it, and then it is the same key.
	m.FollowAtStart(func() *StudioEndpoint { c := *e; return &c })
	if !m.Settled(20 * time.Second) {
		t.Fatal("the follow at start did not end")
	}
	if m.OlderKey(name) {
		t.Errorf("still older after the follow at start: %s", m.FollowError())
	}
	if w := call(mux, "GET", "/api/piko/models", ""); strings.Contains(w.Body.String(), "olderKey") {
		t.Errorf("models once the same key: %s", w.Body)
	}
	if b, err := os.ReadFile(filepath.Join(m.tokenDir(), name)); err != nil || strings.TrimSpace(string(b)) != "tok-right" {
		t.Errorf("piko's key file: %q %v", b, err)
	}
	// With nothing handed, the start follows nothing.
	m2, _ := installing(t, s)
	m2.Base = t.TempDir()
	asked := false
	m2.StudioEndpoint = func() *StudioEndpoint { asked = true; return e }
	m2.FollowAtStart(m2.StudioEndpoint)
	if !m2.Settled(time.Second) || m2.Handed() != "" || asked {
		t.Error("a start with nothing handed followed something")
	}
}
