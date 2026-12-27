//go:build !windows

package chat

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// pw v8.6.0's status, where nobody set a limit: the Studio may start and
// drive its sessions up to auto, and it knows auto.
var v860Limits = map[string]any{
	"pid": 4242, "hostname": "box",
	"remoteMaxPermissionMode": "auto",
	"permissionModes":         []any{"read-only", "accept-edits", "auto", "bypass-permissions", "plan"},
}

// limitsOf says the limits a machine record gives the mode list.
func limitsOf(t *testing.T, where string, rec any) {
	t.Helper()
	o, _ := rec.(map[string]any)
	if o["remoteMaxPermissionMode"] != "auto" {
		t.Errorf("%s: limit %v, want auto: %v", where, o["remoteMaxPermissionMode"], o)
	}
	modes, _ := o["permissionModes"].([]any)
	hasAuto := false
	for _, m := range modes {
		hasAuto = hasAuto || m == "auto"
	}
	if !hasAuto {
		t.Errorf("%s: modes %v, want auto among them", where, o["permissionModes"])
	}
}

// On a Studio of one with no ACTIVATE, piko runs in the endpoint daemon:
// the machine record of an open chat on an endpoint, of the Code page's
// list and of its start all carry that daemon's limits, so Auto is in the
// mode list.
func TestWithNoSignInThisComputersLimitsAreTheEndpointDaemons(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder", status: v860Limits}
	m, base, _, _ := endpointOnlyBed(t, f, e, "", true)
	c := m.Conv.Create(nil, "")
	post(t, base, hello(c.ID, map[string]any{"newChatEngine": "pwcode"}))
	if l := m.Conv.Get(c.ID).PWCode; l == nil || l.Endpoint != "lab" {
		t.Fatalf("link %+v", l)
	}
	limitsOf(t, "the open chat's machine", get(t, base+"/api/chat/pwcode/"+c.ID+"/machine"))
	list := get(t, base+"/api/code/sessions")
	ms, _ := list["machines"].([]any)
	if len(ms) != 1 {
		t.Fatalf("listed machines: %v", list["machines"])
	}
	limitsOf(t, "the listed machine", ms[0])
	start := get(t, base+"/api/chat/pwcode/start")
	ms, _ = start["machines"].([]any)
	if len(ms) == 0 {
		t.Fatalf("start: %v", start)
	}
	limitsOf(t, "the start's machine", ms[0])
}

// Signed in, but the account's daemon does not answer (no network to the
// platform, a start refused): the record takes the limits of the endpoint
// daemon, which runs this computer's pw with the same settings file, where
// it runs.
func TestSignedInWithTheAccountsDaemonSilentTheLimitsAreTheEndpointDaemons(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, status: v860Limits}
	m, _, _, _ := endpointOnlyBed(t, f, e, "", true)
	m.A.Providers.PlatformAvailable = func(*http.Request, string) bool { return true }
	f.routes = map[string]http.HandlerFunc{"GET /v1/status": func(w http.ResponseWriter, r *http.Request) { http.Error(w, "refused", http.StatusServiceUnavailable) }}
	if m.endpointOnlyHere(httpReq(t)) {
		t.Fatal("the bed is still endpoint-only")
	}
	st, host := m.ownStatus(httpReq(t), false)
	limitsOf(t, "this computer's status", map[string]any{"remoteMaxPermissionMode": jsonv.String(jsonv.Path(st, "remoteMaxPermissionMode")), "permissionModes": jsonv.Arr(jsonv.Path(st, "permissionModes"))})
	if host != "box" {
		t.Errorf("host %q", host)
	}
}

// The limits a new chat's session starts by are read from its daemon right
// before the start, not kept from an earlier read: a daemon that named none
// a moment ago (just started) and names auto now starts the chat in auto.
func TestANewChatsModeIsHeldToTheStatusReadRightBeforeTheStart(t *testing.T) {
	f := &fakePW{script: helloTurn, status: map[string]any{"pid": 4242}}
	m, base := pwModule(t, f, nil)
	if h, err := m.pwcodeHereCached(context.Background(), httpReq(t)); err != nil || h == nil {
		t.Fatalf("here: %v", err)
	}
	f.mu.Lock()
	f.status = v860Limits
	f.mu.Unlock()
	conv := m.Conv.Create(nil, "")
	startMessage(t, base, conv.ID, "u1", nil)
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.created) != 1 || f.created[0]["permissionMode"] != "auto" {
		t.Fatalf("made %v, want auto", f.created)
	}
}

// Where no daemon names limits right before the start, and Settings names
// no mode, the session starts in read-only (piko's own default is the mode
// last picked in any of its sessions), and the log says so.
func TestWithNoLimitsAtTheStartReadOnlyIsSentAndItIsLogged(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, _ := pwModule(t, f, nil)
	var logged bytes.Buffer
	m.A.Log = slog.New(slog.NewTextHandler(&logged, nil))
	if got := m.startModeNow(context.Background(), httpReq(t), &pwTarget{}, "c1", ""); got != "read-only" {
		t.Errorf("mode %q, want read-only", got)
	}
	if !strings.Contains(logged.String(), "no limits were read right before the start") || !strings.Contains(logged.String(), "conversation=c1") {
		t.Errorf("log: %s", logged.String())
	}
}
