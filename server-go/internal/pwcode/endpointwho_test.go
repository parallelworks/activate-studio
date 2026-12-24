package pwcode

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
)

// madeHere records entries of piko's list as the Studio made them, by name
// and address, as pikoinstall does (INDEX_BASE/piko/endpoints.json).
func madeHere(t *testing.T, s *Service, made map[string]string) {
	t.Helper()
	rec := map[string]any{}
	for name, u := range made {
		rec[name] = map[string]any{"url": u, "token": "file", "studio": true}
	}
	b, _ := json.Marshal(rec)
	os.MkdirAll(s.endpointBase(), 0o700)
	if err := os.WriteFile(filepath.Join(s.endpointBase(), "endpoints.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// An entry counts as the Studio's while the list has it at the address the
// Studio gave it; changed in a terminal, or not made by the Studio, it is
// the person's own.
func TestAnEntryIsTheStudiosWhileItsAddressIsTheOneItGave(t *testing.T) {
	b := newEndpointBed(t, nil)
	if b.s.EndpointOurs("lab") {
		t.Error("lab is the Studio's with no record")
	}
	madeHere(t, b.s, map[string]string{"lab": "https://lab.example.org/v1", "other": "https://moved.example.org/v1"})
	for name, want := range map[string]bool{"lab": true, "other": false, "gone": false, "": false} {
		if got := b.s.EndpointOurs(name); got != want {
			t.Errorf("%q: %v, want %v", name, got, want)
		}
	}
	os.WriteFile(filepath.Join(b.s.endpointBase(), "endpoints.json"), []byte("{not json"), 0o600)
	if b.s.EndpointOurs("lab") {
		t.Error("a record that cannot be read made lab the Studio's")
	}
}

// A session on an entry the person made goes to the account's daemon, as
// before the Studio had a daemon for endpoints: the endpoint daemon is not
// asked, and nothing of its is made.
func TestAPersonsOwnEntryGoesToTheAccountsDaemon(t *testing.T) {
	b := newEndpointBed(t, nil)
	madeHere(t, b.s, map[string]string{"lab": "https://lab.example.org/v1"})
	ctx := context.Background()
	account := &standDaemon{host: b.s.p.StudioHost(), pid: 4242, sessions: []string{"theirs"}}
	os.MkdirAll(filepath.Join(b.s.stateHome(), "pw"), 0o700)
	pwcodetest.Listen(t, filepath.Join(b.s.stateHome(), "pw", "code-"+HostKey()+".sock"), account)
	if _, err := b.s.Local().Call(ctx, "POST", "/v1/sessions", endpointSession("inference-server/other/coder"), 0); err != nil {
		t.Errorf("a session on the person's own entry: %v", err)
	}
	// The stand-in has no settings route: what counts is who was asked.
	b.s.Local().Call(ctx, "PATCH", "/v1/sessions/theirs/settings", jsonv.NewObject("model", "inference-server/other/coder"), 0)
	if got := account.took(); !slices.Equal(got, []string{"POST /v1/sessions", "PATCH /v1/sessions/theirs/settings"}) {
		t.Errorf("the account's daemon was sent %v", got)
	}
	if got := b.stand.took(); len(got) != 0 {
		t.Errorf("the endpoint daemon was asked %v", got)
	}
	if _, err := os.Stat(filepath.Join(b.s.endpointBase(), "endpoint")); err == nil {
		t.Error("the endpoint daemon's folder was made")
	}
}
