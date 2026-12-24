package chat

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
)

// endpointModule is a Studio of one with piko's install on: its
// account's daemon is f, its endpoint daemon e.
func endpointModule(t *testing.T, f, e *fakePW, more ...string) (*Module, string) {
	m, base, _ := endpointModuleAt(t, f, e, more...)
	return m, base
}

// endpointModuleAt is endpointModule and its piko list's config folder.
func endpointModuleAt(t *testing.T, f, e *fakePW, more ...string) (*Module, string, string) {
	t.Helper()
	cfg := t.TempDir()
	os.MkdirAll(filepath.Join(cfg, "pw"), 0o700)
	os.WriteFile(filepath.Join(cfg, "pw", "inference-servers.json"), []byte(`{"lab": {"url": "https://lab.example.org/v1"}}`), 0o600)
	env := map[string]string{"STUDIO_PIKO_SETUP": "on", "XDG_CONFIG_HOME": cfg}
	for i := 0; i+1 < len(more); i += 2 {
		env[more[i]] = more[i+1]
	}
	m, base := pwModule(t, f, env)
	e.status = map[string]any{"pid": 4242}
	pwSites().Daemon.TestEndpointSocket(pwcodetest.Socket(t, e))
	return m, base, cfg
}

// A chat on an endpoint starts in the endpoint daemon and stays there:
// signed in to ACTIVATE or not, with the Studio's default model changed,
// nothing goes to the account's daemon; once its model is not the
// endpoint's, it is sent nothing more.
func TestAnEndpointChatStaysOnItsEndpoint(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base := endpointModule(t, f, e)
	c := m.Conv.Create(nil, "")
	say := func(id, text string, more map[string]any) string {
		b := map[string]any{"conversationId": c.ID, "userMessageId": id, "messages": []any{map[string]any{"role": "user", "content": text}}}
		for k, v := range more {
			b[k] = v
		}
		return post(t, base, b)
	}
	sse := say("u1", "Hello", map[string]any{"pwcodeModel": "inference-server/lab/coder"})
	if len(e.created) != 1 || len(f.created) != 0 || !strings.Contains(sse, `"content":"Hello"`) {
		t.Fatalf("made %d on the endpoint's, %d on the account's\n%s", len(e.created), len(f.created), sse)
	}
	if e.created[0]["model"] != "inference-server/lab/coder" || e.created[0]["remoteControl"] != false || !strings.Contains(e.created[0]["agentsJson"].(string), `"disallowedTools":["WebFetch"]`) {
		t.Errorf("made %v", e.created[0])
	}
	if l := m.Conv.Get(c.ID).PWCode; l == nil || l.Endpoint != "lab" || l.Model != "inference-server/lab/coder" {
		t.Fatalf("link %+v", l)
	}
	// Signed in to ACTIVATE (the module's platform is), the default model
	// now ACTIVATE's: the chat goes on where it is.
	m.A.Providers.PlatformAvailable = func(*http.Request, string) bool { return true }
	say("u2", "And then?", map[string]any{"pwcodeModel": "me:openai/gpt-5"})
	if len(e.created) != 1 || len(e.messages) != 2 || len(f.created) != 0 || len(f.messages) != 0 {
		t.Fatalf("endpoint: %d made, %d sent; account: %d made, %d sent", len(e.created), len(e.messages), len(f.created), len(f.messages))
	}
	// Without the platform: still answered there, not by the Studio.
	m.A.Providers.PlatformAvailable = func(*http.Request, string) bool { return false }
	sse = say("u3", "Once more", nil)
	if len(e.messages) != 3 || strings.Contains(sse, "the Studio answered") {
		t.Fatalf("without the platform: %d sent\n%s", len(e.messages), sse)
	}
	// Moved to an ACTIVATE model in a terminal: nothing more is sent, and
	// the chat says why.
	e.mu.Lock()
	e.model = "platform/gpt-5"
	e.mu.Unlock()
	sse = say("u4", "secret", nil)
	if len(e.messages) != 3 || len(f.messages) != 0 || !strings.Contains(sse, "platform/gpt-5") {
		t.Fatalf("after the move: %d sent\n%s", len(e.messages), sse)
	}
}

// The endpoint's address is kept with the chat: where it changed in piko's
// list, the next message stops and names the new host, and the chat goes on
// there only once the person continues.
func TestAnEndpointChatStopsAtANewAddress(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base, cfg := endpointModuleAt(t, f, e)
	c := m.Conv.Create(nil, "")
	say := func(id, text string) string {
		return post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": id, "pwcodeModel": "inference-server/lab/coder",
			"messages": []any{map[string]any{"role": "user", "content": text}}})
	}
	say("u1", "Hello")
	if l := m.Conv.Get(c.ID).PWCode; l == nil || l.EndpointURL != "https://lab.example.org/v1" {
		t.Fatalf("link %+v", l)
	}
	os.WriteFile(filepath.Join(cfg, "pw", "inference-servers.json"), []byte(`{"lab": {"url": "https://lab.elsewhere.example/v1"}}`), 0o600)
	sse := say("u2", "secret")
	if len(e.messages) != 1 || !strings.Contains(sse, `"endpoint":{`) || !strings.Contains(sse, `"now":"lab.elsewhere.example"`) || !strings.Contains(sse, `"was":"lab.example.org"`) {
		t.Fatalf("at the new address: %d sent\n%s", len(e.messages), sse)
	}
	if !strings.Contains(sse, `"to":"https://lab.elsewhere.example/v1"`) {
		t.Fatalf("no address to go on at:\n%s", sse)
	}
	// The list changed again after the page showed it: refused, with the
	// address now, and the chat stays where it was.
	os.WriteFile(filepath.Join(cfg, "pw", "inference-servers.json"), []byte(`{"lab": {"url": "https://lab.third.example/v1"}}`), 0o600)
	code, out, _ := send(t, "POST", base+"/api/chat/pwcode/"+c.ID+"/endpoint/continue", `{"to":"https://lab.elsewhere.example/v1"}`)
	if code != http.StatusConflict || !strings.Contains(fmt.Sprint(out), "lab.third.example") || m.Conv.Get(c.ID).PWCode.EndpointURL != "https://lab.example.org/v1" {
		t.Fatalf("continued at another address than shown: %d %v", code, out)
	}
	os.WriteFile(filepath.Join(cfg, "pw", "inference-servers.json"), []byte(`{"lab": {"url": "https://lab.elsewhere.example/v1"}}`), 0o600)
	code, out, _ = send(t, "POST", base+"/api/chat/pwcode/"+c.ID+"/endpoint/continue", `{"to":"https://lab.elsewhere.example/v1"}`)
	if code != 200 || out["host"] != "lab.elsewhere.example" {
		t.Fatalf("continue: %d %v", code, out)
	}
	if l := m.Conv.Get(c.ID).PWCode; l.EndpointURL != "https://lab.elsewhere.example/v1" {
		t.Fatalf("link after continue %+v", l)
	}
	say("u3", "Go on")
	if len(e.messages) != 2 || len(f.messages) != 0 {
		t.Fatalf("after continue: %d sent", len(e.messages))
	}
}

// A chat moves to another model's owner only after the sentence: a settings
// change does not take it, a move without the person's go-ahead answers the
// sentence and moves nothing, and once confirmed the next message makes a
// session there with the chat so far. Both ways: from the endpoint to
// ACTIVATE, and from ACTIVATE to the endpoint.
func TestAChatMovesOnlyAfterTheSentence(t *testing.T) {
	for _, toActivate := range []bool{true, false} {
		f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
		m, base := endpointModule(t, f, e)
		m.A.Providers.PlatformAvailable = func(*http.Request, string) bool { return true }
		c := m.Conv.Create(nil, "")
		first, next, there, here := "inference-server/lab/coder", "me:openai/gpt-5", f, e
		host, where := "ACTIVATE", "ACTIVATE"
		if !toActivate {
			first, next, there, here = "me:openai/gpt-5", "inference-server/lab/coder", e, f
			host, where = "lab.example.org", "https://lab.example.org/v1"
		}
		say := func(id, text string, model string) string {
			b := map[string]any{"conversationId": c.ID, "userMessageId": id, "messages": []any{map[string]any{"role": "user", "content": text}}}
			if model != "" {
				b["pwcodeModel"] = model
			}
			return post(t, base, b)
		}
		say("u1", "The first words of this chat", first)
		if len(here.created) != 1 || len(there.created) != 0 {
			t.Fatalf("start: %d here, %d there", len(here.created), len(there.created))
		}
		session := m.Conv.Get(c.ID).PWCode.Session
		// The settings change of the chat's session: refused, nothing moves.
		code, _, _ := send(t, "PATCH", base+"/api/code/machines/local/sessions/"+session+"/settings", `{"model":"`+next+`"}`)
		if code/100 == 2 || len(there.created) != 0 || m.Conv.Get(c.ID).PWCode.Session != session {
			t.Fatalf("a settings change moved it: %d", code)
		}
		code, out, _ := send(t, "POST", base+"/api/chat/pwcode/"+c.ID+"/move", `{"model":"`+next+`"}`)
		if code != http.StatusConflict || out["error"] != "This sends the chat so far to "+host+"." || fmt.Sprint(out["move"].(map[string]any)["to"]) != where {
			t.Fatalf("unconfirmed: %d %v", code, out)
		}
		// Confirmed for another place than the sentence named: the
		// sentence again, and nothing moves.
		if code, out, _ := send(t, "POST", base+"/api/chat/pwcode/"+c.ID+"/move", `{"model":"`+next+`","confirmed":true,"to":"https://elsewhere.example/v1"}`); code != http.StatusConflict || out["error"] != "This sends the chat so far to "+host+"." {
			t.Fatalf("confirmed for another place: %d %v", code, out)
		}
		if l := m.Conv.Get(c.ID).PWCode; l.Session != session {
			t.Fatalf("moved unconfirmed: %+v", l)
		}
		say("u2", "Still here", "")
		if len(there.created) != 0 || len(there.messages) != 0 {
			t.Fatalf("sent there unconfirmed")
		}
		if code, out, _ := send(t, "POST", base+"/api/chat/pwcode/"+c.ID+"/move", `{"model":"`+next+`","confirmed":true,"to":"`+where+`"}`); code != 200 || out["to"] != host {
			t.Fatalf("confirmed: %d %v", code, out)
		}
		before := len(here.messages)
		say("u3", "Now there", "")
		if len(there.created) != 1 || len(here.messages) != before {
			t.Fatalf("after the move: %d made there, %d sent here", len(there.created), len(here.messages)-before)
		}
		got := fmt.Sprint(there.created[0]["prompt"]) + strings.Join(there.messages, "\n")
		// Every turn goes with it, the one sent before the move included:
		// nothing the person typed is dropped.
		if !strings.Contains(got, "The first words of this chat") || !strings.Contains(got, "Still here") || !strings.Contains(got, "Now there") || there.created[0]["model"] != next {
			t.Fatalf("the new session was not given the chat so far: %v %q", there.created[0], there.messages)
		}
		l := m.Conv.Get(c.ID).PWCode
		if toActivate && l.Endpoint != "" || !toActivate && (l.Endpoint != "lab" || l.EndpointURL != "https://lab.example.org/v1") {
			t.Fatalf("link after the move %+v", l)
		}
	}
}

// A first message with nothing picked starts where the page shows it
// would: the person's last model, else Settings' default; on an endpoint,
// in the endpoint daemon.
func TestANewChatStartsOnTheModelItShows(t *testing.T) {
	for _, from := range []string{"last", "settings"} {
		f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
		var more []string
		if from == "settings" {
			more = []string{"PWCODE_MODEL", "inference-server/lab/coder"}
		}
		m, base := endpointModule(t, f, e, more...)
		if from == "last" {
			if code, out, _ := send(t, "PUT", base+"/api/chat/pwcode/model", `{"model":"inference-server/lab/coder"}`); code != 200 {
				t.Fatalf("keep the last: %d %v", code, out)
			}
		}
		c := m.Conv.Create(nil, "")
		post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "Hello"}}})
		if len(e.created) != 1 || len(f.created) != 0 || e.created[0]["model"] != "inference-server/lab/coder" {
			t.Fatalf("%s: %d on the endpoint's, %d on the account's", from, len(e.created), len(f.created))
		}
	}
}

// A turn piko could not run because it has no key for the chat's endpoint
// (its Keychain item removed by hand) says so in words, with the way out:
// for an entry the person added in a terminal, piko's own command; the raw
// error goes behind the details, and the page is told for its button.
func TestAnEndpointChatWithoutItsKeySaysSo(t *testing.T) {
	noKey := []map[string]any{{"type": "error", "content": "stream error: could not read the inference server token from the OS credential store on this host"}}
	f, e := &fakePW{script: helloTurn}, &fakePW{script: noKey, model: "inference-server/lab/coder"}
	m, base := endpointModule(t, f, e)
	c := m.Conv.Create(nil, "")
	sse := post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "pwcodeModel": "inference-server/lab/coder",
		"messages": []any{map[string]any{"role": "user", "content": "Hello"}}})
	got := replyOf(m, c.ID)
	want := "piko has no key for lab on this computer now. Run pw piko inference-servers auth lab"
	if body := deref(got.Content); body != want {
		t.Fatalf("reply %q", body)
	}
	if !strings.Contains(got.Reasoning, "What piko said: stream error: could not read the inference server token") {
		t.Errorf("details %q", got.Reasoning)
	}
	if !strings.Contains(sse, "event: pwcode_endpoint_key") || !strings.Contains(sse, `"ours":false`) {
		t.Errorf("no event for the page:\n%s", sse)
	}
}
