//go:build !windows

package chat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
)

// activateDownBed is a Studio of one signed in to ACTIVATE, with piko's
// install on and an entry of piko's list the Studio made (lab), whose
// endpoint daemon is e; its account's daemon is f, with env for how that
// one stands (a pw that does not start it, say).
func activateDownBed(t *testing.T, f, e *fakePW, env map[string]string) (*Module, string, *fakeGateway) {
	t.Helper()
	cfg := t.TempDir()
	os.MkdirAll(filepath.Join(cfg, "pw"), 0o700)
	os.WriteFile(filepath.Join(cfg, "pw", "inference-servers.json"), []byte(`{"lab": {"url": "https://lab.example.org/v1"}}`), 0o600)
	all := map[string]string{"STUDIO_PIKO_SETUP": "on", "XDG_CONFIG_HOME": cfg}
	for k, v := range env {
		all[k] = v
	}
	m, base, gw := pwModuleGW(t, f, all)
	madeByTheStudio(t, m, map[string]string{"lab": "https://lab.example.org/v1"})
	e.status = map[string]any{"pid": 4242}
	pwSites().Daemon.TestEndpointSocket(pwcodetest.Socket(t, e))
	return m, base, gw
}

const labModel = "inference-server/lab/coder"

// sendIn sends text in conversation id, with more in the body.
func sendIn(t *testing.T, base, id, msg, text string, more map[string]any) string {
	t.Helper()
	b := map[string]any{"conversationId": id, "userMessageId": msg, "messages": []any{map[string]any{"role": "user", "content": text}}}
	for k, v := range more {
		b[k] = v
	}
	return post(t, base, b)
}

// Signed in to ACTIVATE, with the account's daemon refused (a pw that does
// not start it) or silent (it takes each request and answers none): piko
// is still offered, with the Studio's own endpoint only and one line that
// says why ACTIVATE's models are missing. A chat on the endpoint, begun or
// new, is answered by the endpoint daemon, which is asked (started where
// it was not running); a message on an ACTIVATE model, in a new chat or in
// one begun on ACTIVATE, is sent nothing anywhere and says why; nothing
// moves to the endpoint by itself.
func TestTheStudiosEndpointGoesOnWhenTheAccountsDaemonDoesNot(t *testing.T) {
	for _, way := range []string{"refused", "silent"} {
		t.Run(way, func(t *testing.T) {
			f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: labModel}
			env := map[string]string{}
			if way == "refused" {
				cli, _ := brokenPW(t)
				env["PW_CODE_SOCKET"], env["PW_CLI"] = filepath.Join(filepath.Dir(cli), "no.sock"), cli
			} else {
				stallWaits(t)
			}
			m, base, gw := activateDownBed(t, f, e, env)
			// A chat begun on ACTIVATE, while it answered.
			began := m.Conv.Create(nil, "")
			m.Conv.SetPWCode(began.ID, &conversations.PWCodeLink{Session: "s1", Model: "me:openai/gpt-5"})
			m.Conv.SetEngine(began.ID, enginePWCode)
			if way == "silent" {
				thaw := freeze(t, f, "")
				t.Cleanup(thaw)
			}

			out := get(t, base+"/api/chat/engine")
			why, _ := out["activateWhy"].(string)
			if out["pwcode"] != true || out["onEndpoint"] != true || out["reason"] != nil || !strings.HasPrefix(why, "ACTIVATE's models are not available now: ") {
				t.Fatalf("engine with the account's daemon %s: %v", way, out)
			}
			if _, paths := e.took(); !strings.Contains(strings.Join(paths, " "), "/v1/status") {
				t.Errorf("the endpoint daemon was not asked: %v", paths)
			}

			// A new chat on the endpoint's model, and its next message.
			c := m.Conv.Create(nil, "")
			sse := sendIn(t, base, c.ID, "u1", "Hello", map[string]any{"pwcodeModel": labModel})
			if len(e.created) != 1 || len(f.created) != 0 || !strings.Contains(sse, `"content":"Hello"`) {
				t.Fatalf("a new endpoint chat: %d made on the endpoint's, %d on the account's\n%s", len(e.created), len(f.created), sse)
			}
			sendIn(t, base, c.ID, "u2", "And then?", nil)
			if len(e.messages) != 2 {
				t.Fatalf("the endpoint chat's next message: %d sent", len(e.messages))
			}

			// A new chat on an ACTIVATE model: sent nothing, and told how to
			// go on.
			c2 := m.Conv.Create(nil, "")
			sse = sendIn(t, base, c2.ID, "u3", "secret", map[string]any{"pwcodeModel": "me:openai/gpt-5"})
			if !strings.Contains(sse, why) || !strings.Contains(sse, "Choose one of your endpoint's models to go on now.") {
				t.Fatalf("a new chat on ACTIVATE's model:\n%s", sse)
			}
			// The chat begun on ACTIVATE: says why, sent nothing, moved
			// nowhere.
			if out := get(t, base+"/api/chat/engine?conversation="+began.ID); out["pwcode"] != false || out["reason"] != why {
				t.Fatalf("engine of the chat begun on ACTIVATE: %v", out)
			}
			sse = sendIn(t, base, began.ID, "u4", "secret", nil)
			if !strings.Contains(sse, why) || strings.Contains(sse, "Choose one of your endpoint's") {
				t.Fatalf("the chat begun on ACTIVATE:\n%s", sse)
			}
			if l := m.Conv.Get(began.ID).PWCode; l == nil || l.Endpoint != "" || l.Session != "s1" {
				t.Fatalf("the chat begun on ACTIVATE was changed: %+v", l)
			}
			if len(e.created) != 1 || len(e.messages) != 2 || len(f.messages) != 0 || studioAsked(gw) != 0 {
				t.Errorf("sent: endpoint %d made, %d messages; account %d messages; Studio %d", len(e.created), len(e.messages), len(f.messages), studioAsked(gw))
			}
			if strings.Contains(strings.Join(e.posts, "\n"), "secret") {
				t.Errorf("an ACTIVATE chat's words reached the endpoint daemon: %v", e.posts)
			}
		})
	}
}

// The account's daemon on another platform, with the Studio's endpoint
// handed: the endpoint goes on and the line says why, and the way out the
// page has for that today stays: the engine names the platform (the
// restart card), and a message on an ACTIVATE model goes as before to the
// refusal that carries it, new chat or begun.
func TestTheAccountsOtherPlatformKeepsItsRestartBesideTheEndpoint(t *testing.T) {
	pwcode.TestPlatformCheck(true)
	t.Cleanup(func() { pwcode.TestPlatformCheck(false) })
	f := &fakePW{script: helloTurn, status: map[string]any{"platformHost": "other.example", "sessions": 2, "pid": 7}}
	e := &fakePW{script: helloTurn, model: labModel}
	m, base, _ := activateDownBed(t, f, e, nil)
	began := m.Conv.Create(nil, "")
	m.Conv.SetPWCode(began.ID, &conversations.PWCodeLink{Session: "s1", Model: "me:openai/gpt-5"})
	m.Conv.SetEngine(began.ID, enginePWCode)
	studio := m.pf.StudioHost()
	want := "piko on this computer runs on other.example; this Studio uses " + studio + "."

	out := get(t, base+"/api/chat/engine")
	pl, _ := out["platform"].(map[string]any)
	why, _ := out["activateWhy"].(string)
	if out["pwcode"] != true || out["onEndpoint"] != true || !strings.Contains(why, want) || pl["daemon"] != "other.example" || pl["studio"] != studio {
		t.Fatalf("engine: %v", out)
	}
	out = get(t, base+"/api/chat/engine?conversation="+began.ID)
	if pl, _ = out["platform"].(map[string]any); out["pwcode"] != false || pl["daemon"] != "other.example" {
		t.Fatalf("engine of the chat begun on ACTIVATE: %v", out)
	}
	// The endpoint goes on.
	c := m.Conv.Create(nil, "")
	if sse := sendIn(t, base, c.ID, "u1", "Hello", map[string]any{"pwcodeModel": labModel}); len(e.created) != 1 || !strings.Contains(sse, `"content":"Hello"`) {
		t.Fatalf("a new endpoint chat:\n%s", sse)
	}
	// ACTIVATE's: the refusal with the platform, sent nothing.
	c2 := m.Conv.Create(nil, "")
	for _, id := range []string{c2.ID, began.ID} {
		sse := sendIn(t, base, id, "u2", "secret", map[string]any{"pwcodeModel": "me:openai/gpt-5"})
		if !strings.Contains(sse, `"message":"`+want+`"`) || !strings.Contains(sse, `"daemon":"other.example"`) {
			t.Fatalf("a message on ACTIVATE's model (%s):\n%s", id, sse)
		}
	}
	if len(f.created) != 0 || len(f.messages) != 0 || strings.Contains(strings.Join(e.posts, "\n"), "secret") {
		t.Errorf("sent: account %v %v; endpoint %v", f.created, f.messages, e.posts)
	}
}

// When the account's daemon answers again, the page goes back by itself:
// the line goes and ACTIVATE's models answer, the endpoint's chats go on
// where they are, and nothing of theirs is touched.
func TestWhenTheAccountsDaemonAnswersAgainActivateIsBack(t *testing.T) {
	stallWaits(t)
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: labModel}
	m, base, _ := activateDownBed(t, f, e, nil)
	step := stepClock(m)
	thaw := freeze(t, f, "")
	if out := get(t, base+"/api/chat/engine"); out["activateWhy"] == nil {
		t.Fatalf("down: %v", out)
	}
	c := m.Conv.Create(nil, "")
	sendIn(t, base, c.ID, "u1", "Hello", map[string]any{"pwcodeModel": labModel})
	thaw()
	// The account's daemon was kept as not answering (pwcode silent.go).
	// The page's first read once that mark is older than its check's time
	// (twice the daemon's time to answer: 600 ms here, 10 s outside tests)
	// is answered at once and starts one check behind it; a read after
	// that check has ACTIVATE back.
	time.Sleep(700 * time.Millisecond)
	step(failKeep + time.Second)
	var out map[string]any
	for until := time.Now().Add(3 * time.Second); time.Now().Before(until); time.Sleep(100 * time.Millisecond) {
		if out = get(t, base+"/api/chat/engine"); out["activateWhy"] == nil {
			break
		}
	}
	if out["activateWhy"] != nil || out["pwcode"] != true || out["reason"] != nil {
		t.Fatalf("back: %v", out)
	}
	sendIn(t, base, c.ID, "u2", "And then?", nil)
	if len(e.messages) != 2 || len(f.messages) != 0 {
		t.Fatalf("the endpoint chat after: endpoint %d, account %d", len(e.messages), len(f.messages))
	}
	if l := m.Conv.Get(c.ID).PWCode; l == nil || l.Endpoint != "lab" {
		t.Fatalf("the endpoint chat's link: %+v", l)
	}
	c2 := m.Conv.Create(nil, "")
	sendIn(t, base, c2.ID, "u3", "Hi", map[string]any{"pwcodeModel": "me:openai/gpt-5"})
	if len(f.created) != 1 || len(e.created) != 1 {
		t.Fatalf("a new ACTIVATE chat after: account %d made, endpoint %d", len(f.created), len(e.created))
	}
}

// A chat on the Studio's entry does not wait for the account's daemon: with
// that one silent, its message goes to the endpoint daemon without asking
// the account's at all.
func TestAnEndpointChatDoesNotWaitForTheAccountsDaemon(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: labModel}
	m, base, _ := activateDownBed(t, f, e, nil)
	thaw := freeze(t, f, "")
	defer thaw()
	c := m.Conv.Create(nil, "")
	start := time.Now()
	sendIn(t, base, c.ID, "u1", "Hello", map[string]any{"pwcodeModel": labModel})
	took := time.Since(start)
	if len(e.created) != 1 {
		t.Fatalf("not made on the endpoint daemon: %d", len(e.created))
	}
	if n, paths := f.took(); n != 0 || took > 5*time.Second {
		t.Fatalf("the account's daemon was asked %d times (%v); the send took %v", n, paths, took)
	}
	t.Logf("a first message on the endpoint with the account's daemon silent took %v", took.Round(time.Millisecond))
}

// A Studio with sign-in for several people is unchanged: no endpoint
// daemon answers there in the account's place, and nothing is said of
// ACTIVATE's models missing.
func TestAStudioForSeveralPeopleIsUnchanged(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: labModel}
	cli, _ := brokenPW(t)
	m, base, _ := activateDownBed(t, f, e, map[string]string{"AUTH_JWKS_URL": "https://platform.example/keys", "STUDIO_FRONT_AUTH": "1",
		"PW_CODE_SOCKET": filepath.Join(filepath.Dir(cli), "no.sock"), "PW_CLI": cli})
	r := as("cy", "GET", "/api/chat/engine", "")
	v := m.engineState(r, nil, "")
	if v.activateWhy != "" || v.endpoint {
		t.Fatalf("a Studio for several people: %+v", v)
	}
	if n, _ := e.took(); n != 0 {
		t.Errorf("the endpoint daemon was asked %d times", n)
	}
	_ = base
}
