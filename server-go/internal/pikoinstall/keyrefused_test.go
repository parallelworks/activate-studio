//go:build !windows

package pikoinstall

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// An install whose endpoint refuses the key it gave piko does not end as
// done: piko's list gives none of its models, so the dialog ends on the
// refusal, in one sentence, with Settings, Accounts as the way out and no
// Try again. Once the key is put right (Settings, Accounts or the API:
// the Studio follows it), piko's list gives the model with nothing
// restarted, the model kept for new chats is read again, and the count
// that pages follow moves.
func TestAnInstallWhoseEndpointRefusesTheKeyEndsThere(t *testing.T) {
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
	p := wait(t, m)
	if p.Phase != PhaseFailed || p.Step != PhaseEndpoint || !p.Accounts || p.Model != "" ||
		p.Error != "refuses.example.org refused the key. Put the right key in Settings, Accounts: piko is given it as you save it." {
		t.Fatalf("%+v", p)
	}
	// piko stays installed, and has the entry: the key is what is wrong.
	if list, _ := m.Endpoints(); len(list) != 1 || !list[0].Ours {
		t.Fatalf("piko's list %+v", list)
	}
	// piko here: giving the endpoint alone ends the same way.
	if w := call(mux, "POST", "/api/piko/install", `{"useEndpoint":true}`); w.Code != http.StatusAccepted {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if p := wait(t, m); p.Phase != PhaseFailed || !p.Accounts || !strings.Contains(p.Error, "refused the key") {
		t.Fatalf("%+v", p)
	}

	// The key put right: the Studio follows it (CredentialChanged), and
	// piko's list gives the model with nothing restarted.
	changes := func() int64 {
		w := call(mux, "GET", "/api/piko/changes", "")
		var v struct{ Changes int64 }
		json.Unmarshal(w.Body.Bytes(), &v)
		if w.Code != http.StatusOK {
			t.Fatalf("changes: %d %s", w.Code, w.Body)
		}
		return v.Changes
	}
	before := changes()
	e.Token = "tok-right"
	if err := m.Follow(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	if after := changes(); after <= before {
		t.Errorf("the count pages follow did not move: %d, then %d", before, after)
	}
	models, failed, err := m.Models(context.Background())
	if err != nil || len(models) != 1 || models[0].ID != "inference-server/refuses/coder" || len(failed) != 0 {
		t.Fatalf("models %+v, failed %+v, %v", models, failed, err)
	}
	if got := m.LearnHandedModel(context.Background()); got != "inference-server/refuses/coder" {
		t.Errorf("the model kept for new chats: %q", got)
	}
	// piko answers now, so the offer is ready: the dialog asked for
	// nothing more than the key, and nothing is left to press.
	if w := call(mux, "GET", "/api/piko/offer", ""); !strings.Contains(w.Body.String(), `"state":"ready"`) {
		t.Errorf("the offer once the key is right: %s", w.Body)
	}
	// And Use this endpoint now ends as done, on it.
	if w := call(mux, "POST", "/api/piko/install", `{"useEndpoint":true}`); w.Code != http.StatusAccepted {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if p := wait(t, m); p.Phase != PhaseDone || p.Model != "inference-server/refuses/coder" {
		t.Fatalf("%+v", p)
	}
}

// piko's list's words for a refused key are known; others are not taken
// for it.
func TestListRefused(t *testing.T) {
	for text, want := range map[string]bool{
		"127.0.0.1:7790 did not list its models: model discovery failed (HTTP 401)": true,
		"127.0.0.1:7790 did not list its models: model discovery failed (HTTP 403)": true,
		"127.0.0.1:7790 did not list its models: model discovery request failed":    false,
		"127.0.0.1:7790 did not list its models: model discovery failed (HTTP 500)": false,
	} {
		if ListRefused(EndpointError{Error: text}) != want {
			t.Errorf("%q: %v", text, !want)
		}
	}
	if got := noModel(&EndpointError{Host: "lab.example.org", Error: "lab.example.org did not list its models: model discovery request failed"}); got != "lab.example.org did not list its models: model discovery request failed. Check the endpoint in Settings, Accounts: piko is given what you save there." {
		t.Errorf("another failure: %q", got)
	}
	if noModel(nil) != "" {
		t.Error("a model found is no failure")
	}
}
