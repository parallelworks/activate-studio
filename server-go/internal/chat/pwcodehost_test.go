package chat

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// hostModule is relayModule with one host reached twice: m2 is the
// resource my-cluster, whose daemon (through its pw agent) reports the
// short host name login-4, and m3 is a computer, the pw code daemon that
// connected itself from login-4.example.org with a machine id of its own.
// m4 is a resource whose daemon did not answer, so it names no host.
func hostModule(t *testing.T, resource, computer *fakePW) (*Module, string, *fakeCodePlatform) {
	m, base, plat, _ := relayModule(t, &fakePW{script: helloTurn}, resource)
	plat.mu.Lock()
	plat.others = []map[string]any{
		{"id": "m2", "name": "my-cluster", "kind": "existing", "owner": "me", "status": "connected", "daemonId": "d2", "hostname": "login-4", "remoteStart": true, "schedulerType": "slurm"},
		{"id": "m3", "name": "login-4.example.org", "kind": "local", "owner": "me", "status": "connected", "daemonId": "d3", "hostname": "login-4.example.org", "remoteStart": true},
		{"id": "m4", "name": "other-cluster", "kind": "existing", "owner": "me", "status": "no_daemon"},
	}
	plat.sessions = []map[string]any{{"machineId": "m2", "id": "s1", "autoName": "Tune the solver", "workspace": "/home/me/solver", "status": "live_elsewhere", "liveHost": "login-4.example.org"}}
	plat.relay = map[string]http.Handler{"m2": resource, "m3": computer}
	plat.mu.Unlock()
	return m, base, plat
}

// heldRows makes f's machine list s1 as open in another pw code on host.
func heldRows(f *fakePW, host string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.routes == nil {
		f.routes = map[string]http.HandlerFunc{}
	}
	f.routes["GET /v1/sessions"] = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// As the platform answers for one machine (AgentMachineSessionsResponse).
		_ = json.NewEncoder(w).Encode(map[string]any{"machine": map[string]any{}, "sessions": []any{map[string]any{"id": "s1", "status": "live_elsewhere", "liveHost": host}}})
	}
}

func TestAResourceWhoseHostRunsAPwCodeIsListedOnceAsThatDaemon(t *testing.T) {
	_, base, _ := hostModule(t, &fakePW{script: helloTurn}, &fakePW{script: helloTurn})
	out := get(t, base+"/api/chat/pwcode/start")
	byID := map[string]map[string]any{}
	for _, x := range out["machines"].([]any) {
		o := x.(map[string]any)
		byID[o["id"].(string)] = o
	}
	if byID["m2"] != nil {
		t.Errorf("the resource is listed beside the daemon on its host: %v", out["machines"])
	}
	one := byID["m3"]
	if one == nil || one["name"] != "my-cluster" || one["kind"] != "existing" || one["hostname"] != "login-4.example.org" || one["hostOf"] != "m2" || one["schedulerType"] != "slurm" {
		t.Errorf("the daemon's machine, under the resource's name: %v", one)
	}
	// A resource with no daemon that answered is listed as it was.
	if o := byID["m4"]; o == nil || o["name"] != "other-cluster" {
		t.Errorf("a resource with no daemon: %v", out["machines"])
	}
	// Its sessions are the daemon's machine's.
	for _, x := range out["sessions"].([]any) {
		if o := x.(map[string]any); o["machineId"] == "m2" {
			t.Errorf("a session under the resource: %v", o)
		}
	}
}

func TestAChatStartedOnTheResourceStartsOnTheDaemonOnItsHost(t *testing.T) {
	resource, computer := &fakePW{script: helloTurn}, &fakePW{script: helloTurn}
	m, base, _ := hostModule(t, resource, computer)
	c := m.Conv.Create(nil, "")
	startMessage(t, base, c.ID, "u1", map[string]any{"pwcodeMachine": "m2", "pwcodeFolder": "/home/me/solver"})
	if len(resource.created) != 0 || len(computer.created) != 1 || len(computer.messages) != 1 {
		t.Fatalf("made %d through the resource, %d on the daemon there; sent %q", len(resource.created), len(computer.created), computer.messages)
	}
	l := m.Conv.Get(c.ID).PWCode
	if l == nil || l.Machine != "m3" || l.Site != pwcode.RelaySite("m3") || l.MachineName != "my-cluster" {
		t.Errorf("link %+v", l)
	}
}

// relayedOn is a chat of the viewer's that drives s1 on machine through
// the relay, as one started before the Studio listed the resource once.
func relayedOn(m *Module, machine string) *conversations.Conversation {
	return m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: pwcode.RelaySite(machine), Relay: true, Session: "s1",
		Workspace: "/home/me/solver", Continued: true, Picked: true, Machine: machine, MachineName: "my-cluster"})
}

func TestARelayedChatMovesToThePwCodeThatHasItsSessionOpen(t *testing.T) {
	resource := &fakePW{script: helloTurn, detail: map[string]any{"status": "live_elsewhere", "liveHost": "login-4.example.org"}}
	computer := &fakePW{script: helloTurn, detail: map[string]any{"status": "idle", "workspace": "/home/me/solver"}}
	heldRows(resource, "login-4.example.org")
	m, base, _ := hostModule(t, resource, computer)
	c := relayedOn(m, "m2")

	// The view's first read of the session finds it open in the daemon on
	// the resource's host, moves the chat there, and tells the page.
	req, _ := http.NewRequest(http.MethodGet, base+"/api/code/machines/m2/sessions/s1", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.NewDecoder(res.Body).Decode(&got)
	res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("X-Studio-Chat-Moved") != c.ID || got["status"] != "idle" {
		t.Fatalf("read: %d moved=%q %v", res.StatusCode, res.Header.Get("X-Studio-Chat-Moved"), got)
	}
	l := m.Conv.Get(c.ID).PWCode
	if l.Machine != "m3" || l.Site != pwcode.RelaySite("m3") || l.HostOf != "m2" || l.HeldOn != "" || l.MachineName != "my-cluster" {
		t.Fatalf("link %+v", l)
	}
	// The view open under the old machine still reaches it.
	if code, _, _ := send(t, http.MethodGet, base+"/api/code/machines/m2/sessions/s1", ""); code != 200 {
		t.Errorf("the old machine path: %d", code)
	}
	// Messages now go to the daemon that has it, and nothing was stopped
	// or taken over anywhere.
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "go on"}}})
	if len(computer.messages) != 1 || len(resource.messages) != 0 || resource.attached != 0 || computer.attached != 0 || resource.archived+computer.archived != 0 {
		t.Errorf("sent %q there, %q through the resource; attached %d/%d", computer.messages, resource.messages, resource.attached, computer.attached)
	}
}

func TestARelayedChatWhoseSessionAnotherPwCodeHoldsSaysWhatToRun(t *testing.T) {
	resource := &fakePW{script: helloTurn, detail: map[string]any{"status": "live_elsewhere", "liveHost": "login-9.example.org"}}
	heldRows(resource, "login-9.example.org")
	m, base, plat := hostModule(t, resource, &fakePW{script: helloTurn})
	c := relayedOn(m, "m4")
	// m4 relays to a stand-in whose session is held on a host none of the
	// person's machines is.
	plat.mu.Lock()
	plat.relay["m4"] = resource
	plat.mu.Unlock()

	res, err := http.Get(base + "/api/code/machines/m4/sessions/s1")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.Header.Get("X-Studio-Chat-Moved") != "" {
		t.Errorf("moved to a machine that does not hold it")
	}
	l := m.Conv.Get(c.ID).PWCode
	if l.Machine != "m4" || l.HeldOn != "login-9.example.org" {
		t.Fatalf("link %+v", l)
	}
	sse := post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "go on"}}})
	for _, want := range []string{"open in another pw code on login-9.example.org", "pw code daemon status", "pw code daemon stop", "does not stop it for you"} {
		if !strings.Contains(sse, want) {
			t.Errorf("the message lacks %q:\n%s", want, sse)
		}
	}
	if len(resource.messages) != 0 || resource.attached != 0 || resource.interrupts != 0 {
		t.Errorf("sent %q, attached %d, stopped %d", resource.messages, resource.attached, resource.interrupts)
	}
}
