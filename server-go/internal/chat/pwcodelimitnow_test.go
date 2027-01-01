//go:build !windows

package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/codesessions"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// limitAt sets the limit d's status gives, as piko's settings file says it
// once it is changed by hand, over what else the status says.
func limitAt(d *fakePW, mode string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	st := map[string]any{}
	for k, v := range v860Limits {
		st[k] = v
	}
	for k, v := range d.status {
		st[k] = v
	}
	st["remoteMaxPermissionMode"] = mode
	d.status = st
}

// made is how many sessions d made.
func made(d *fakePW) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.created)
}

// The limit was Bypass permissions as the Studio last read it, and was
// lowered to Accept edits in piko's settings by hand since: a new chat
// sent in Auto is refused in words, with the limit, and none starts; one
// sent in Accept edits starts in it. In the account's daemon, and in the
// endpoint daemon for a chat on an endpoint.
func TestANewChatStartsOnlyInAModePikoAllowsAtThatMoment(t *testing.T) {
	type bed struct {
		m    *Module
		base string
		d    *fakePW
		more map[string]any
	}
	for _, b := range []struct {
		name string
		make func(t *testing.T) bed
	}{
		{"the account's daemon", func(t *testing.T) bed {
			f := &fakePW{script: helloTurn}
			limitAt(f, "bypass-permissions")
			m, base := pwModule(t, f, nil)
			return bed{m, base, f, nil}
		}},
		{"the endpoint daemon", func(t *testing.T) bed {
			f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
			limitAt(e, "bypass-permissions")
			m, base, _, _ := endpointOnlyBed(t, f, e, "", true)
			return bed{m, base, e, map[string]any{"newChatEngine": "pwcode"}}
		}},
	} {
		t.Run(b.name, func(t *testing.T) {
			bed := b.make(t)
			// The Studio's record, warm.
			if st, _ := bed.m.ownStatus(httpReq(t), false); st == nil {
				t.Fatal("no record")
			}
			limitAt(bed.d, "accept-edits")
			with := func(mode string) map[string]any {
				x := map[string]any{"pwcodeMode": mode}
				for k, v := range bed.more {
					x[k] = v
				}
				return x
			}
			c := bed.m.Conv.Create(nil, "")
			sse := post(t, bed.base, hello(c.ID, with("auto")))
			if n := made(bed.d); n != 0 {
				t.Fatalf("Auto made %d sessions", n)
			}
			if !strings.Contains(sse, "allows at most Accept edits from the Studio, so Auto was not used") || !strings.Contains(sse, `"pikoLimit":"accept-edits"`) {
				t.Errorf("not said with the limit: %s", sse)
			}
			c2 := bed.m.Conv.Create(nil, "")
			post(t, bed.base, hello(c2.ID, with("accept-edits")))
			if got := createdMode(t, b.name, bed.d); got != "accept-edits" {
				t.Errorf("started in %q, want accept-edits", got)
			}
		})
	}
}

// openChat is a chat on this computer whose session started in mode: its
// id, and the address of its session's routes.
func openChat(t *testing.T, m *Module, base, mode string) (string, string) {
	t.Helper()
	c := m.Conv.Create(nil, "")
	post(t, base, hello(c.ID, map[string]any{"pwcodeMode": mode}))
	l := m.Conv.Get(c.ID).PWCode
	if l == nil || l.Session == "" {
		t.Fatalf("no session: %+v", l)
	}
	return c.ID, base + "/api/code/machines/" + directMachine + "/sessions/" + l.Session
}

// sentModes is the modes d was sent in settings changes.
func sentModes(d *fakePW) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for _, b := range d.settings {
		var x map[string]any
		json.Unmarshal([]byte(b), &x)
		if s, _ := x["permissionMode"].(string); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// A mode picked in an open chat is held to the limit piko gives as it is
// picked, not as the Studio last read it: from the list, by /permissions
// and by /plan. The refusal names the limit, for the page to narrow its
// list to.
func TestAModePickedInAnOpenChatIsHeldToTheLimitAtThatMoment(t *testing.T) {
	f := &fakePW{script: helloTurn}
	limitAt(f, "bypass-permissions")
	m, base := pwModule(t, f, nil)
	id, s := openChat(t, m, base, "read-only")
	limitAt(f, "accept-edits")
	code, out, _ := send(t, http.MethodPatch, s+"/settings", `{"permissionMode":"auto"}`)
	if code != http.StatusConflict || !strings.Contains(out["detail"].(string), "at most Accept edits") || out["pikoLimit"] != "accept-edits" {
		t.Fatalf("Auto from the list: %d %v", code, out)
	}
	if code, out, _ := send(t, http.MethodPost, s+"/commands", `{"name":"permissions","args":"auto"}`); code != http.StatusConflict || out["pikoLimit"] != "accept-edits" {
		t.Errorf("/permissions auto: %d %v", code, out)
	}
	// An approved plan leaves plan mode into Auto unless it names a mode.
	if code, out, _ := send(t, http.MethodPost, base+"/api/chat/pwcode/"+id+"/approvals/ap-1", `{"kind":"plan","allowed":true}`); code != http.StatusConflict || !strings.Contains(fmt.Sprint(out), "at most Accept edits") {
		t.Errorf("a plan approved into Auto: %d %v", code, out)
	}
	if code, out, _ := send(t, http.MethodPost, s+"/approvals/ap-2", `{"allowed":true,"mode":"auto"}`); code != http.StatusConflict || out["pikoLimit"] != "accept-edits" {
		t.Errorf("a plan's answer into Auto: %d %v", code, out)
	}
	f.mu.Lock()
	answered := len(f.answers)
	f.mu.Unlock()
	if got := sentModes(f); len(got) != 0 || answered != 0 {
		t.Fatalf("sent on: %v, %d answers", got, answered)
	}
	if code, out, _ := send(t, http.MethodPatch, s+"/settings", `{"permissionMode":"accept-edits"}`); code/100 != 2 {
		t.Fatalf("Accept edits: %d %v", code, out)
	}
	if got := sentModes(f); len(got) != 1 || got[0] != "accept-edits" {
		t.Errorf("sent %v, want accept-edits", got)
	}
	limitAt(f, "read-only")
	if code, out, _ := send(t, http.MethodPost, s+"/plan", `{}`); code != http.StatusConflict || !strings.Contains(out["detail"].(string), "at most Read only") {
		t.Errorf("/plan under Read only: %d %v", code, out)
	}
	// Read only is above no limit.
	if code, out, _ := send(t, http.MethodPatch, s+"/settings", `{"permissionMode":"read-only"}`); code/100 != 2 {
		t.Errorf("Read only: %d %v", code, out)
	}
}

// piko on this computer takes the connection and does not answer: Auto
// and Bypass permissions are refused in words, and so is a mode above the
// last limit piko gave; one within it goes on to piko, and Read only is
// not read for.
func TestAModeIsRefusedWherePikoDoesNotAnswerForItsLimit(t *testing.T) {
	stallWaits(t)
	f := &fakePW{script: helloTurn}
	limitAt(f, "bypass-permissions")
	m, base := pwModule(t, f, nil)
	tgt := &pwTarget{client: pwSites().Daemon.Local()}
	r := httpReq(t)
	if _, err := m.limitNow(context.Background(), r, tgt, "accept-edits"); err != nil {
		t.Fatal(err)
	}
	thaw := freeze(t, f, "")
	for _, mode := range []string{"auto", "bypass-permissions"} {
		_, err := m.limitNow(context.Background(), r, tgt, mode)
		if lr := limitRefusalOf(err); lr == nil || lr.Error() != limitUnanswered || lr.ceiling != "" {
			t.Errorf("%s: %v", mode, err)
		}
	}
	for _, mode := range []string{"accept-edits", pwcode.PlanMode, "read-only"} {
		if _, err := m.limitNow(context.Background(), r, tgt, mode); err != nil {
			t.Errorf("%s with the last limit Bypass permissions: %v", mode, err)
		}
	}
	thaw()
	// The reads that went unanswered kept piko as not answering
	// (pwcode silent.go); a page's read once the mark is old clears it.
	for until := time.Now().Add(5 * time.Second); pwSites().Daemon.Silent(tgt.client) && time.Now().Before(until); time.Sleep(100 * time.Millisecond) {
		get(t, base+"/api/chat/engine")
	}
	if pwSites().Daemon.Silent(tgt.client) {
		t.Fatal("still kept as not answering")
	}
	limitAt(f, "read-only")
	if _, err := m.limitNow(context.Background(), r, tgt, "accept-edits"); limitRefusalOf(err) == nil {
		t.Fatalf("Accept edits under Read only: %v", err)
	}
	freeze(t, f, "")
	for _, mode := range []string{"accept-edits", pwcode.PlanMode} {
		_, err := m.limitNow(context.Background(), r, tgt, mode)
		if lr := limitRefusalOf(err); lr == nil || lr.Error() != limitUnanswered {
			t.Errorf("%s with the last limit Read only: %v", mode, err)
		}
	}
	at := time.Now()
	if _, err := m.limitNow(context.Background(), r, tgt, "read-only"); err != nil || time.Since(at) > 100*time.Millisecond {
		t.Errorf("Read only waited %v: %v", time.Since(at), err)
	}
}

// The read waits as long as the start or change after it would: a daemon
// slower than its status's own time, which would take the start, is not
// refused.
func TestTheReadWaitsAsLongAsTheCallAfterIt(t *testing.T) {
	t.Cleanup(pwcode.TestWaits(200*time.Millisecond, 2*time.Second))
	slow := 600 * time.Millisecond
	f := &fakePW{script: helloTurn, routes: map[string]http.HandlerFunc{
		"GET /v1/status": func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(slow)
			st := map[string]any{"protocolVersion": pwcode.ProtocolVersion}
			for k, v := range v860Limits {
				st[k] = v
			}
			st["remoteMaxPermissionMode"] = "bypass-permissions"
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(st)
		},
	}}
	m, _ := pwModule(t, f, nil)
	tgt := &pwTarget{client: pwSites().Daemon.Local()}
	if _, err := m.limitNow(context.Background(), httpReq(t), tgt, "auto"); err != nil {
		t.Errorf("a daemon %v slow was refused: %v", slow, err)
	}
}

// A pw older than piko's limit names none in its status: nothing is held
// to the Studio's guess of one, as before.
func TestAPwThatNamesNoLimitIsNotHeldToOne(t *testing.T) {
	f := &fakePW{script: helloTurn, status: map[string]any{"pid": 4242}}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	post(t, base, hello(c.ID, map[string]any{"pwcodeMode": "auto"}))
	if got := createdMode(t, "no limit named", f); got != "auto" {
		t.Errorf("started in %q, want auto", got)
	}
}

// piko on this computer kept as not answering (pwcode silent.go): its mark
// is the answer, with no wait for the read.
func TestADaemonKeptAsNotAnsweringIsNotWaitedOnForItsLimit(t *testing.T) {
	stallWaits(t)
	f := &fakePW{script: helloTurn}
	limitAt(f, "bypass-permissions")
	m, base := pwModule(t, f, nil)
	tgt := &pwTarget{client: pwSites().Daemon.Local()}
	r := httpReq(t)
	if _, err := m.limitNow(context.Background(), r, tgt, "accept-edits"); err != nil {
		t.Fatal(err)
	}
	freeze(t, f, "")
	get(t, base+"/api/chat/engine")
	if !pwSites().Daemon.Silent(tgt.client) {
		t.Fatal("not kept as not answering")
	}
	at := time.Now()
	_, err := m.limitNow(context.Background(), r, tgt, "auto")
	if lr := limitRefusalOf(err); lr == nil || lr.Error() != limitUnanswered {
		t.Errorf("Auto: %v", err)
	}
	if took := time.Since(at); took > 300*time.Millisecond {
		t.Errorf("waited %v for a daemon kept as not answering", took)
	}
	if _, err := m.limitNow(context.Background(), r, tgt, "accept-edits"); err != nil {
		t.Errorf("Accept edits under the last limit, Bypass permissions: %v", err)
	}
}

// A new chat whose start reads no status from any daemon, with no mode
// in Settings, names Read only: piko's own default is the mode last
// picked in any of its sessions. A mode Settings names is kept.
func TestANewChatWithNoLimitReadAndNoModeInSettingsStartsInReadOnly(t *testing.T) {
	stallWaits(t)
	f := &fakePW{script: helloTurn}
	m, _ := pwModule(t, f, nil)
	freeze(t, f, "")
	tgt := &pwTarget{client: pwSites().Daemon.Local()}
	if got := m.startModeNow(context.Background(), httpReq(t), tgt, "c1", ""); got != "read-only" {
		t.Errorf("no mode in Settings: %q, want read-only", got)
	}
	if got := m.startModeNow(context.Background(), httpReq(t), tgt, "c1", "accept-edits"); got != "accept-edits" {
		t.Errorf("Settings' mode: %q, want accept-edits", got)
	}
}

// The Code page's own start is held by the chat's rules: the chat hands
// the page its limitNow, which reads the limit from the daemon it is given.
func TestTheCodePageIsHandedTheChatsLimitCheck(t *testing.T) {
	f := &fakePW{script: helloTurn}
	limitAt(f, "accept-edits")
	pwModule(t, f, nil)
	held := codesessions.HeldToLimit
	if held == nil {
		t.Fatal("the chat set no check for the Code page")
	}
	c := pwSites().Daemon.Local()
	err := held(httpReq(t), c, "auto")
	if r := limitRefusalOf(err); r == nil || r.ceiling != "accept-edits" || !strings.Contains(err.Error(), "at most Accept edits") {
		t.Errorf("Auto under a limit of Accept edits: %v", err)
	}
	if err := held(httpReq(t), c, "accept-edits"); err != nil {
		t.Errorf("Accept edits: %v", err)
	}
}
