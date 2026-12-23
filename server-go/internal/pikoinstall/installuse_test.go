//go:build !windows

package pikoinstall

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Install and use: one press installs pw, gives piko the Studio's endpoint
// (its key on standard input) and starts what answers chats on it, as
// steps of the one install. A start that fails leaves piko installed and
// says the step; an endpoint piko cannot take is refused before anything
// is downloaded; with piko here, the endpoint alone is given.
func TestInstallAndUseTheStudiosEndpoint(t *testing.T) {
	skipWindows(t)
	pw := []byte(strings.Replace(standPW, "#!/bin/sh\n", "#!/bin/sh\n[ \"$1\" = --version ] && { echo 'pw version v8.4.0'; exit 0; }\n", 1))
	s := newStand(t, pw)
	s.release(pw, "v8.4.0")
	m, mux := installing(t, s)
	m.Base = t.TempDir()
	e := &StudioEndpoint{URL: "https://lab.example.org/v1", Token: "tok-studio", Models: []string{"coder"}}
	m.StudioEndpoint = func() *StudioEndpoint { return e }
	started := 0
	var startErr error
	m.StartEndpoint = func(context.Context) error { started++; return startErr }
	var phases []string
	seen := map[string]bool{}
	m.onProgress = func(p Progress) {
		if !seen[p.Phase] {
			seen[p.Phase] = true
			phases = append(phases, p.Phase)
		}
	}

	if w := call(mux, "POST", "/api/piko/install", `{"install":true,"useEndpoint":true}`); w.Code != http.StatusAccepted {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if p := wait(t, m); p.Phase != PhaseDone {
		t.Fatalf("%+v", p)
	}
	if got := strings.Join(phases, ","); got != "download,verify,install,endpoint,start,done" {
		t.Errorf("steps %s", got)
	}
	ran, _ := os.ReadFile(filepath.Join(m.Dir(), "ran"))
	// The key on standard input (the Keychain's way) or in its file, and
	// never in the command line.
	held := strings.Contains(string(ran), "|tok-studio|")
	if h := m.readHanded()["lab"]; h.File != "" {
		b, _ := os.ReadFile(h.File)
		held = held || strings.TrimSpace(string(b)) == "tok-studio"
	}
	if !strings.Contains(string(ran), "inference-servers add") || !held || strings.Contains(strings.SplitN(string(ran), "|", 2)[0], "tok-studio") {
		t.Errorf("piko was given %q", ran)
	}
	if list, _ := m.Endpoints(); len(list) != 1 || !list[0].Ours || list[0].URL != e.URL {
		t.Errorf("piko's list %+v", list)
	}
	if started != 1 {
		t.Errorf("started %d times", started)
	}

	// piko here: Use this endpoint gives it again, and starts it; a start
	// that fails says so in its step, and piko stays.
	startErr = errors.New("the socket did not answer")
	if w := call(mux, "POST", "/api/piko/install", `{"useEndpoint":true}`); w.Code != http.StatusAccepted {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if p := wait(t, m); p.Phase != PhaseFailed || p.Step != PhaseStart || !strings.Contains(p.Error, "piko has your endpoint, and did not start: the socket did not answer") {
		t.Fatalf("%+v", p)
	}
	if !fileExists(filepath.Join(m.Dir(), "pw")) {
		t.Error("piko was removed")
	}

	// An endpoint piko cannot take is refused at the press, nothing done.
	e = &StudioEndpoint{URL: "https://lab.example.org/v1", Why: "its address holds a user name and password."}
	if w := call(mux, "POST", "/api/piko/install", `{"useEndpoint":true}`); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "piko cannot take this endpoint: its address holds") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	m.StudioEndpoint = func() *StudioEndpoint { return nil }
	if w := call(mux, "POST", "/api/piko/install", `{"useEndpoint":true}`); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "no endpoint to give piko") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if w := call(mux, "POST", "/api/piko/install", `{}`); w.Code != http.StatusBadRequest {
		t.Errorf("nothing asked: %d %s", w.Code, w.Body)
	}
}

// Install and use with no piko yet and an endpoint it cannot take
// downloads nothing.
func TestInstallAndUseRefusesFirst(t *testing.T) {
	skipWindows(t)
	s := newStand(t, []byte("pw"))
	s.release([]byte("pw"), "v8.4.0")
	m, mux := installing(t, s)
	m.StudioEndpoint = func() *StudioEndpoint {
		return &StudioEndpoint{URL: "https://act.example/v1", Why: "it is ACTIVATE itself: sign piko in to ACTIVATE instead."}
	}
	if w := call(mux, "POST", "/api/piko/install", `{"install":true,"useEndpoint":true}`); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if s.binHits.Load() != 0 || fileExists(m.Dir()) {
		t.Errorf("downloaded %d; folder %v", s.binHits.Load(), fileExists(m.Dir()))
	}
}

// The offer names the person's own MCP servers, which piko connects when a
// session starts, for the dialog to list below its sentence; none where
// pw's settings file is not there or cannot be read.
func TestTheOfferNamesThePersonsOwnMCPServers(t *testing.T) {
	b := newEndpointBed(t, "")
	b.m.StudioEndpoint = func() *StudioEndpoint { return &StudioEndpoint{URL: "https://lab.example.org/v1", Token: "t"} }
	if o := b.m.studioOffered(); o == nil || o.MCP != nil {
		t.Fatalf("no file: %+v", o)
	}
	f := filepath.Join(b.home, ".config", "pw", "code.json")
	os.MkdirAll(filepath.Dir(f), 0o700)
	os.WriteFile(f, []byte(`{"model": "x", "mcpServers": {"tracker": {"command": "t"}, "docs": {"url": "https://docs.example/mcp"}}}`), 0o600)
	if o := b.m.studioOffered(); strings.Join(o.MCP, ",") != "docs,tracker" {
		t.Errorf("named %q", o.MCP)
	}
	os.WriteFile(f, []byte(`{"mcpServers": `), 0o600)
	if o := b.m.studioOffered(); o.MCP != nil {
		t.Errorf("unreadable: %q", o.MCP)
	}
}
