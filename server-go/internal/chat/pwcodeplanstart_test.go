//go:build !windows

package chat

import (
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// limitsWithoutPlan is a piko on this computer that takes auto but not plan.
var limitsWithoutPlan = map[string]any{
	"pid": 4242, "hostname": "box",
	"remoteMaxPermissionMode": "auto",
	"permissionModes":         []any{"read-only", "accept-edits", "auto"},
}

// createdMode is the permission mode the one session made was asked for.
func createdMode(t *testing.T, where string, f *fakePW) string {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.created) != 1 {
		t.Fatalf("%s: %d sessions made: %v", where, len(f.created), f.created)
	}
	m, _ := f.created[0]["permissionMode"].(string)
	return m
}

// Plan picked in a new chat's composer goes with the first message, and the
// session on this computer starts in plan mode: in the account's daemon,
// and in the endpoint daemon for a chat on an endpoint (pw v8.6.0's
// status). It was dropped, and the session started in auto.
func TestPlanPickedForANewChatStartsTheSessionInPlan(t *testing.T) {
	f := &fakePW{script: helloTurn, status: v860Limits}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	post(t, base, hello(c.ID, map[string]any{"pwcodeMode": "plan"}))
	if got := createdMode(t, "the account's daemon", f); got != "plan" {
		t.Errorf("the account's daemon: the session started in %q, want plan", got)
	}

	f2, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder", status: v860Limits}
	m2, base2, _, _ := endpointOnlyBed(t, f2, e, "", true)
	c2 := m2.Conv.Create(nil, "")
	post(t, base2, hello(c2.ID, map[string]any{"newChatEngine": "pwcode", "pwcodeMode": "plan"}))
	if l := m2.Conv.Get(c2.ID).PWCode; l == nil || l.Endpoint != "lab" {
		t.Fatalf("link %+v", l)
	}
	if got := createdMode(t, "the endpoint daemon", e); got != "plan" {
		t.Errorf("the endpoint daemon: the session started in %q, want plan", got)
	}
}

// Where piko on this computer does not take plan, a chat whose composer
// says Plan is refused in words, and no session starts in a wider mode.
func TestPlanIsRefusedInWordsWherePikoDoesNotTakeIt(t *testing.T) {
	f := &fakePW{script: helloTurn, status: limitsWithoutPlan}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	sse := post(t, base, hello(c.ID, map[string]any{"pwcodeMode": "plan"}))
	f.mu.Lock()
	made := len(f.created)
	f.mu.Unlock()
	if made != 0 || !strings.Contains(sse, "does not take plan mode") {
		t.Errorf("made %d sessions; said %s", made, sse)
	}
}

// A Code page session on this computer started in plan starts in plan.
func TestACodePageStartHereInPlanStartsInPlan(t *testing.T) {
	f := &fakePW{script: helloTurn, status: v860Limits}
	m, _, _ := continueModule(t, f, "d1")
	if _, ok, err := codeStart(t, m, directMachine, jsonv.NewObject("workspace", m.A.Cfg.KBRoot, "permissionMode", "plan")); err != nil || !ok {
		t.Fatalf("start: %v %v", ok, err)
	}
	if got := createdMode(t, "the Code page", f); got != "plan" {
		t.Errorf("the session started in %q, want plan", got)
	}
}
