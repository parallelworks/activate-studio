//go:build !windows

package pikoinstall

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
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

	if w := call(mux, "POST", "/api/piko/install", `{"install":true,"useEndpoint":true,"chatModel":"coder"}`); w.Code != http.StatusAccepted {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	// Done names the model the open chat answers on: the entry handed.
	if p := wait(t, m); p.Phase != PhaseDone || p.Model != "inference-server/lab/coder" {
		t.Fatalf("%+v", p)
	}
	// The entry made keeps the model the Studio's assistant uses.
	if h := m.readHanded()["lab"]; h.Chat != "coder" {
		t.Errorf("the Studio's model kept: %+v", h)
	}
	if e, ok := m.HandedEntry(); !ok || e.Name != "lab" || m.HandedModel() != "inference-server/lab/coder" {
		t.Errorf("handed %+v %v", e, ok)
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

// installUseBed is a module on a stand-in release whose pw is the stand
// pw, with the Studio's endpoint e.
func installUseBed(t *testing.T) (*Module, *http.ServeMux, **StudioEndpoint) {
	t.Helper()
	pw := []byte(strings.Replace(standPW, "#!/bin/sh\n", "#!/bin/sh\n[ \"$1\" = --version ] && { echo 'pw version v8.4.0'; exit 0; }\n", 1))
	s := newStand(t, pw)
	s.release(pw, "v8.4.0")
	m, mux := installing(t, s)
	m.Base = t.TempDir()
	e := &StudioEndpoint{URL: "https://lab.example.org/v1", Token: "tok-studio", Models: []string{"coder"}}
	m.StudioEndpoint = func() *StudioEndpoint { return e }
	return m, mux, &e
}

// A second press while the endpoint is given or piko started (another
// window) is told the install runs, and hands nothing over beside it.
func TestInstallAndUseIsOnePressToItsEnd(t *testing.T) {
	skipWindows(t)
	m, mux, _ := installUseBed(t)
	held, release := make(chan struct{}), make(chan struct{})
	m.StartEndpoint = func(context.Context) error { close(held); <-release; return nil }
	call(mux, "POST", "/api/piko/install", `{"install":true,"useEndpoint":true}`)
	<-held
	for _, body := range []string{`{"useEndpoint":true}`, `{"install":true,"useEndpoint":true}`} {
		if w := call(mux, "POST", "/api/piko/install", body); w.Code != http.StatusConflict {
			t.Errorf("%s during the start: %d %s", body, w.Code, w.Body)
		}
	}
	close(release)
	if p := wait(t, m); p.Phase != PhaseDone {
		t.Fatalf("%+v", p)
	}
	if ran, _ := os.ReadFile(filepath.Join(m.Dir(), "ran")); strings.Count(string(ran), "inference-servers add") != 1 {
		t.Errorf("handed over: %q", ran)
	}
}

// The endpoint is read when its step comes: a key changed in Settings
// during the download is the one piko gets.
func TestInstallAndUseGivesTheKeyOfItsStep(t *testing.T) {
	skipWindows(t)
	m, mux, e := installUseBed(t)
	m.StartEndpoint = func(context.Context) error { return nil }
	m.onProgress = func(p Progress) {
		if p.Phase == PhaseInstall {
			*e = &StudioEndpoint{URL: "https://lab.example.org/v1", Token: "tok-changed", Models: []string{"coder"}}
		}
	}
	call(mux, "POST", "/api/piko/install", `{"install":true,"useEndpoint":true}`)
	if p := wait(t, m); p.Phase != PhaseDone {
		t.Fatalf("%+v", p)
	}
	ran, _ := os.ReadFile(filepath.Join(m.Dir(), "ran"))
	held := strings.Contains(string(ran), "|tok-changed|")
	if h := m.readHanded()["lab"]; h.File != "" {
		b, _ := os.ReadFile(h.File)
		held = held || strings.TrimSpace(string(b)) == "tok-changed"
	}
	if !held {
		t.Errorf("piko was given %q", ran)
	}
}

// After a start that failed, piko is installed: the second press gives
// what is left, and finishes.
func TestInstallAndUseTriedAgain(t *testing.T) {
	skipWindows(t)
	m, mux, _ := installUseBed(t)
	startErr, started := errors.New("the socket did not answer"), 0
	m.StartEndpoint = func(context.Context) error { started++; return startErr }
	call(mux, "POST", "/api/piko/install", `{"install":true,"useEndpoint":true}`)
	if p := wait(t, m); p.Phase != PhaseFailed || p.Step != PhaseStart {
		t.Fatalf("%+v", p)
	}
	startErr = nil
	if w := call(mux, "POST", "/api/piko/install", `{"install":true,"useEndpoint":true}`); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("installed again: %d %s", w.Code, w.Body)
	}
	if w := call(mux, "POST", "/api/piko/install", `{"useEndpoint":true}`); w.Code != http.StatusAccepted {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if p := wait(t, m); p.Phase != PhaseDone || started != 2 {
		t.Fatalf("%+v, started %d times", p, started)
	}
}

// Where piko is missing, the offer has the Studio's endpoint by host for
// Install and use; without one, none.
func TestTheMissingOfferHasTheStudiosEndpoint(t *testing.T) {
	m := testModule(t, map[string]string{"STUDIO_PIKO_SETUP": "on"})
	r := httptest.NewRequest("GET", "/api/piko/offer", nil)
	if o := m.State(r); o.State != StateMissing || o.Endpoint != nil {
		t.Fatalf("no endpoint: %+v", o)
	}
	m.StudioEndpoint = func() *StudioEndpoint { return &StudioEndpoint{URL: "https://llm.northwind.example/v1", Token: "t"} }
	if o := m.State(r); o.State != StateMissing || o.Endpoint == nil || o.Endpoint.Host != "llm.northwind.example" || !o.Endpoint.Carries {
		t.Fatalf("with one: %+v", o)
	}
}

// A start with no folder short enough for its socket says that, as it is.
func TestInstallAndUseSaysAFolderTooLong(t *testing.T) {
	skipWindows(t)
	m, mux, _ := installUseBed(t)
	m.StartEndpoint = func(context.Context) error { return &pwcode.EndpointPathError{N: 121, Max: 70} }
	call(mux, "POST", "/api/piko/install", `{"install":true,"useEndpoint":true}`)
	if p := wait(t, m); p.Phase != PhaseFailed || p.Step != PhaseStart || p.Error != "piko could not start: this Studio's folder has too long a path (121 characters, 70 at most)." {
		t.Fatalf("%+v", p)
	}
	// Nothing a try again changes: the dialog offers none.
	if !m.Progress().Same {
		t.Errorf("same: %+v", m.Progress())
	}
	// Another failure of the start may go otherwise next time.
	m.StartEndpoint = func(context.Context) error { return errors.New("it did not answer") }
	call(mux, "POST", "/api/piko/install", `{"useEndpoint":true}`)
	if p := wait(t, m); p.Phase != PhaseFailed || p.Same {
		t.Fatalf("%+v", p)
	}
}

// Where pw is installed and piko for endpoints cannot start, the offer
// says why, for Settings, piko; with nothing stopping it, nothing.
func TestTheOfferSaysPikoCannotStart(t *testing.T) {
	skipWindows(t)
	m, mux, _ := installUseBed(t)
	call(mux, "POST", "/api/piko/install", `{"install":true}`)
	if p := wait(t, m); p.Phase != PhaseDone {
		t.Fatalf("%+v", p)
	}
	r := httptest.NewRequest("GET", "/api/piko/offer", nil)
	said := ""
	m.EndpointNotStarted = func() string { return said }
	if o := m.State(r); o.NotStarted != "" {
		t.Fatalf("nothing stops it: %+v", o)
	}
	said = "piko could not start: this Studio's folder has too long a path (121 characters, 70 at most)."
	if o := m.State(r); o.NotStarted != said {
		t.Fatalf("%+v", o)
	}
}
