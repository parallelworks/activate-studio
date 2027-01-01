//go:build !windows

package pikoinstall

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// Give it the key again (a chat's notice where the endpoint refused the key
// of the entry the Studio made) hands piko the key and asks the endpoint
// for its models before it says it worked ({"check": true}): where the key
// saved in the Studio is the one refused, it says so, with Settings,
// Accounts as the way out, instead of closing as if all were well. A hand-
// over that does not ask for the check answers as before.
func TestGivingTheKeyAgainTestsItFirst(t *testing.T) {
	skipWindows(t)
	pw := []byte(strings.Replace(standPW, "#!/bin/sh\n", "#!/bin/sh\n[ \"$1\" = --version ] && { echo 'pw version v8.5.0'; exit 0; }\n", 1))
	s := newStand(t, pw)
	s.release(pw, "v8.5.0")
	m, mux := installing(t, s)
	m.Base = t.TempDir()
	e := &StudioEndpoint{URL: "https://refuses.example.org/v1", Token: "tok-wrong"}
	m.StudioEndpoint = func() *StudioEndpoint { c := *e; return &c }
	if w := call(mux, "POST", "/api/piko/install", `{"install":true}`); w.Code != http.StatusAccepted {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if p := wait(t, m); p.Phase != PhaseDone {
		t.Fatalf("%+v", p)
	}
	if w := call(mux, "POST", "/api/piko/endpoints", `{"use":"studio"}`); w.Code != http.StatusCreated {
		t.Fatalf("hand-over: %d %s", w.Code, w.Body)
	}

	again := `{"use":"studio","name":"refuses","check":true}`
	w := call(mux, "POST", "/api/piko/endpoints", again)
	var said struct {
		Error    string
		Refused  bool
		Accounts bool
	}
	json.Unmarshal(w.Body.Bytes(), &said)
	if w.Code != http.StatusUnprocessableEntity || !said.Refused || !said.Accounts ||
		said.Error != "refuses.example.org refuses the key saved in the Studio, so giving it to piko again does not help. Put the right key in Settings, Accounts." {
		t.Fatalf("the key refused: %d %s", w.Code, w.Body)
	}
	// Without the check, as before: the hand-over is done.
	if w := call(mux, "POST", "/api/piko/endpoints", `{"use":"studio","name":"refuses"}`); w.Code != http.StatusCreated {
		t.Fatalf("no check: %d %s", w.Code, w.Body)
	}

	// The right key saved: given again, it works, and the answer is piko's
	// list as before.
	e.Token = "tok-right"
	if w := call(mux, "POST", "/api/piko/endpoints", again); w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), `"refuses"`) {
		t.Fatalf("the key right: %d %s", w.Code, w.Body)
	}
}

// What the check says of an entry that did not list its models for
// another reason than its key, and of one with fixed models, which piko
// does not ask its endpoint for.
func TestKeyCheckWords(t *testing.T) {
	if got := keyCheckSaid(EndpointError{Host: "lab.example.org", Error: "lab.example.org did not list its models: model discovery request failed"}); got != "lab.example.org did not list its models: model discovery request failed. Check the endpoint in Settings, Accounts." {
		t.Errorf("another failure: %q", got)
	}
	if got := keyCheckSaid(EndpointError{Host: "lab.example.org", Error: "lab.example.org did not list its models: model discovery failed (HTTP 401)"}); got != KeyStillRefused("lab.example.org") {
		t.Errorf("refused: %q", got)
	}
}
