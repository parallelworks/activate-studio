package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
)

// A chat sends nothing to pw code on another platform, says so, and goes
// to it once it is on the Studio's.
func TestChatRefusesPWCodeOnAnotherPlatform(t *testing.T) {
	pwcode.TestPlatformCheck(true)
	t.Cleanup(func() { pwcode.TestPlatformCheck(false) })
	f := &fakePW{script: helloTurn, status: map[string]any{"platformHost": "other.example", "sessions": 2, "pid": 7}}
	m, base := pwModule(t, f, nil)
	studio := m.pf.StudioHost()
	if studio == "" {
		t.Fatal("the test Studio is on no platform")
	}
	want := "pw code on this computer runs on other.example; this Studio uses " + studio + "."
	c := m.Conv.Create(nil, "")
	say := func() string {
		return post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "engine": "pwcode",
			"messages": []any{map[string]any{"role": "user", "content": "a secret"}}})
	}
	sse := say()
	if !strings.Contains(sse, `"message":"`+want+`"`) {
		t.Fatalf("%s", sse)
	}
	if len(f.created) != 0 || len(f.messages) != 0 || f.attached != 0 {
		t.Fatalf("pw code was sent %v %v", f.created, f.messages)
	}
	// The menu greys it, with why and where.
	out := get(t, base+"/api/chat/engine")
	pl, _ := out["platform"].(map[string]any)
	if out["pwcode"] != false || out["reason"] != want || out["default"] != "studio" || pl["daemon"] != "other.example" || pl["studio"] != studio {
		t.Fatalf("engine: %v", out)
	}
	// So does a session's own view, for its restart.
	code, prob, _ := send(t, http.MethodGet, base+"/api/code/machines/studio/sessions/s1", "")
	if pl, _ = prob["platform"].(map[string]any); code != 409 || prob["detail"] != want || pl["daemon"] != "other.example" {
		t.Fatalf("session: %d %v", code, prob)
	}
	// A restart with live sessions stops nothing before the person agrees.
	f.mu.Lock()
	f.routes = map[string]http.HandlerFunc{"POST /v1/shutdown": func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }}
	f.mu.Unlock()
	res, err := http.Post(base+"/api/chat/pwcode/restart", "application/json", bytes.NewReader([]byte(`{"sessions":1}`)))
	if err != nil {
		t.Fatal(err)
	}
	var said map[string]any
	json.NewDecoder(res.Body).Decode(&said)
	res.Body.Close()
	if said["restarted"] != false || said["sessions"] != 2.0 || len(f.asked) != 0 {
		t.Fatalf("restart: %v, asked %v", said, f.asked)
	}
	// On the Studio's platform it answers as before.
	f.mu.Lock()
	f.status["platformHost"] = studio
	f.mu.Unlock()
	// The next message finds that out, whatever the menu last heard.
	if sse := say(); !strings.Contains(sse, `"content":"Hello"`) || len(f.created) != 1 {
		t.Fatalf("%s", sse)
	}
	m.forgetPWCodeAvailability("")
	if out := get(t, base+"/api/chat/engine"); out["pwcode"] != true || out["platform"] != nil {
		t.Fatalf("engine: %v", out)
	}
}

// A first message to a machine picked for it, whose pw code is on another
// platform, says which machine that is: the chat has no session yet, and
// the restart is for that machine's.
func TestChatRefusesAPickedMachine(t *testing.T) {
	pwcode.TestPlatformCheck(true)
	t.Cleanup(func() { pwcode.TestPlatformCheck(false) })
	local, remote := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, status: map[string]any{"platformHost": "other.example", "sessions": 3, "pid": 7}}
	m, base, plat, _ := relayModule(t, local, remote)
	canStart(plat, nil)
	// The Studio's own is on its platform.
	local.mu.Lock()
	local.status["platformHost"] = m.pf.StudioHost()
	local.mu.Unlock()
	sock := pwcodetest.Socket(t, remote)
	var reached []string
	pwSites().Daemon.SetBridgeSpawn(func(resource, key string) *exec.Cmd {
		reached = append(reached, resource)
		cmd := exec.Command(os.Args[0], "-test.run=TestStartBridgeHelper")
		cmd.Env = append(os.Environ(), "START_BRIDGE_SOCK="+sock)
		return cmd
	})
	c := m.Conv.Create(nil, "")
	sse := startMessage(t, base, c.ID, "u1", map[string]any{"pwcodeMachine": "m2", "pwcodeFolder": "/home/me/solver"})
	if !strings.Contains(sse, `"machine":"m2"`) || !strings.Contains(sse, `"daemon":"other.example"`) || len(remote.created)+len(remote.messages) != 0 {
		t.Fatalf("%s", sse)
	}
	if l := m.Conv.Get(c.ID).PWCode; l != nil && l.Machine != "" {
		t.Fatalf("link %+v", l)
	}
	code, said, _ := send(t, http.MethodPost, base+"/api/chat/pwcode/restart", `{"sessions":0,"conversation":"`+c.ID+`","machine":"m2"}`)
	if code != 200 || said["restarted"] != false || said["sessions"] != 3.0 || len(reached) == 0 {
		t.Fatalf("restart: %d %v, reached %v", code, said, reached)
	}
}

// Which of the machines the relay reaches are asked for their platform.
func TestRelayCluster(t *testing.T) {
	for _, c := range []struct {
		mach *jsonv.Object
		want string
	}{
		{jsonv.NewObject("kind", "existing", "name", "a", "owner", "me"), "pw://me/a"},
		{jsonv.NewObject("kind", "cloud", "name", "b"), "b"},
		{jsonv.NewObject("kind", "existing", "name", "a", "owner", "me", "hostOf", "r1"), ""},
		{jsonv.NewObject("kind", "local", "name", "laptop"), ""},
		{jsonv.NewObject("kind", "workspace", "name", "workspace"), "workspace"},
		{jsonv.NewObject("kind", "pod", "name", "p"), ""},
	} {
		if got := relayCluster(c.mach); got != c.want {
			t.Errorf("%v: %q", c.mach, got)
		}
	}
}

// Where the platform does not say which machine it is, nothing is relayed
// to it.
func TestRelayPlatformUnknownMachine(t *testing.T) {
	m, _ := pwModule(t, &fakePW{}, nil)
	r, _ := http.NewRequest("GET", "/", nil)
	err := m.relayPlatform(context.Background(), r, "nope", "k")
	if err == nil {
		t.Fatal("allowed")
	}
}
