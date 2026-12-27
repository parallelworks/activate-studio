//go:build !windows

package chat

import (
	"testing"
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
