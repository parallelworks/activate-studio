//go:build !windows

package chat

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/pikoinstall"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
)

// handedList is piko's list on an endpoint-only bed: lab, which the Studio
// handed piko (its own endpoint), and mine, which the person added in a
// terminal.
const handedList = `{"mine": {"url": "https://mine.example.net/v1", "models": [{"id": "tiny"}]},
 "lab": {"url": "https://lab.example.org/v1", "apiKeyFile": "/k/lab", "models": [{"id": "coder"}, {"id": "big"}]}}`

// endpointOnlyBed is a Studio of one with no ACTIVATE sign-in, pw in
// place and piko's install on, piko's list as given (handedList where ""),
// lab recorded as the entry the Studio handed piko where handed is true.
// f is the account's daemon, e the endpoint daemon, gw the Studio
// assistant's endpoint.
func endpointOnlyBed(t *testing.T, f, e *fakePW, list string, handed bool) (*Module, string, *fakeGateway, string) {
	t.Helper()
	cfg := t.TempDir()
	os.MkdirAll(filepath.Join(cfg, "pw"), 0o700)
	if list == "" {
		list = handedList
	}
	os.WriteFile(filepath.Join(cfg, "pw", "inference-servers.json"), []byte(list), 0o600)
	m, base, gw := pwModuleGW(t, f, map[string]string{"STUDIO_PIKO_SETUP": "on", "STUDIO_PIKO_TOKEN": "file", "XDG_CONFIG_HOME": cfg})
	// No sign-in: neither the platform nor the pw CLI.
	m.A.Providers.PlatformAvailable = func(*http.Request, string) bool { return false }
	// A home with a short path, where the endpoint daemon's folder goes
	// when the test's own is too long for its socket.
	home, err := os.MkdirTemp("", "eo")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home)
	if e.status == nil {
		e.status = map[string]any{"pid": 4242}
	}
	pwSites().Daemon.TestEndpointSocket(pwcodetest.Socket(t, e))
	pk := pikoinstall.Of(m.A)
	pw := filepath.Join(t.TempDir(), "pw")
	os.WriteFile(pw, []byte("#!/bin/sh\necho 'pw version v8.5.0'\n"), 0o755)
	pk.FindPW = func() string { return pw }
	if handed {
		os.MkdirAll(filepath.Join(m.A.Cfg.IndexBase, "piko"), 0o700)
		os.WriteFile(filepath.Join(m.A.Cfg.IndexBase, "piko", "endpoints.json"),
			[]byte(`{"lab": {"url": "https://lab.example.org/v1", "token": "file", "file": "/k/lab", "studio": true, "at": "2026-12-01T00:00:00Z"}}`), 0o600)
	}
	if !m.endpointOnlyHere(httpReq(t)) && list != "{}" {
		t.Fatal("the bed is not endpoint-only")
	}
	return m, base, gw, cfg
}

// httpReq is a request of the Studio's one viewer.
func httpReq(t *testing.T) *http.Request {
	r, _ := http.NewRequest("GET", "http://studio.test/", nil)
	return r
}

func hello(c string, more map[string]any) map[string]any {
	b := map[string]any{"conversationId": c, "userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "Hello"}}}
	for k, v := range more {
		b[k] = v
	}
	return b
}

// studioAsked is how many requests the Studio assistant made of its
// endpoint, and whether any carried piko's.
func studioAsked(gw *fakeGateway) int {
	gw.mu.Lock()
	defer gw.mu.Unlock()
	return len(gw.requests)
}

// An upgrade alone leaves a Studio as it was: with no sign-in, pw and an
// entry in piko's list, and no choice ever made, the Studio assistant
// answers, piko is offered in the menu, and no daemon is asked anything.
func TestEndpointOnlyWithNoChoiceTheStudioAnswers(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base, gw, _ := endpointOnlyBed(t, f, e, "", true)
	if out := get(t, base+"/api/chat/engine"); out["default"] != "studio" || out["current"] != "studio" || out["pwcode"] != true {
		t.Fatalf("engine: %v", out)
	}
	c := m.Conv.Create(nil, "")
	sse := post(t, base, hello(c.ID, map[string]any{"model": "m"}))
	if studioAsked(gw) != 1 || len(e.created) != 0 || len(f.created) != 0 || f.calls != 0 {
		t.Fatalf("Studio asked %d; endpoint's made %d; account's made %d, asked %d\n%s", studioAsked(gw), len(e.created), len(f.created), f.calls, sse)
	}
	if strings.Contains(sse, "The Studio answered") || strings.Contains(sse, "engine_fallback") {
		t.Errorf("a fallback note where nothing fell back:\n%s", sse)
	}
	if got := conversationEngine(m.Conv.Get(c.ID)); got != engineStudio {
		t.Errorf("chat kept as %q", got)
	}
}

// Chosen (last, in this browser), piko answers a new chat through the
// endpoint daemon only, on the entry the Studio handed it, with piko's
// tools and without WebFetch; the account's daemon and the Studio
// assistant's endpoint are sent nothing, and no fallback note shows.
func TestEndpointOnlyPikoAnswersWithTheEndpointOnly(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base, gw, _ := endpointOnlyBed(t, f, e, "", true)
	if out := get(t, base+"/api/chat/engine?last=pwcode"); out["current"] != "pwcode" || out["lastModel"] != "inference-server/lab/coder" {
		t.Fatalf("engine: %v", out)
	}
	if out := get(t, base+"/api/chat/pwcode/model"); out["needed"] != false {
		t.Fatalf("model needed: %v", out)
	}
	c := m.Conv.Create(nil, "")
	sse := post(t, base, hello(c.ID, map[string]any{"newChatEngine": "pwcode"}))
	if len(e.created) != 1 || len(f.created) != 0 || f.calls != 0 || studioAsked(gw) != 0 {
		t.Fatalf("endpoint's made %d; account's made %d, asked %d; Studio asked %d\n%s", len(e.created), len(f.created), f.calls, studioAsked(gw), sse)
	}
	req := e.created[0]
	if req["model"] != "inference-server/lab/coder" || !strings.Contains(req["agentsJson"].(string), `"disallowedTools":["WebFetch"]`) || !strings.Contains(req["agentsJson"].(string), "/api/mcp") {
		t.Errorf("session asked for: %v", req)
	}
	if !strings.Contains(sse, `"name":"search_kb"`) || !strings.Contains(sse, `"content":"Hello"`) {
		t.Errorf("piko's turn not shown:\n%s", sse)
	}
	if strings.Contains(sse, "The Studio answered") || strings.Contains(sse, "engine_fallback") {
		t.Errorf("a fallback note where piko answered:\n%s", sse)
	}
	if l := m.Conv.Get(c.ID).PWCode; l == nil || l.Endpoint != "lab" {
		t.Fatalf("link %+v", l)
	}
	// The next message goes on there.
	sse = post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u2", "messages": []any{map[string]any{"role": "user", "content": "And?"}}})
	if len(e.messages) != 2 || f.calls != 0 || studioAsked(gw) != 0 {
		t.Fatalf("second: endpoint's sent %d; account's asked %d; Studio asked %d\n%s", len(e.messages), f.calls, studioAsked(gw), sse)
	}
}

// An entry the person made in a terminal is offered, never picked for
// them: with no entry the Studio handed piko, a new piko chat asks for a
// model first, a message without one starts nothing, and one that picks
// it starts there.
func TestEndpointOnlyPicksOnlyTheHandedEntry(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/mine/tiny"}
	m, base, gw, _ := endpointOnlyBed(t, f, e, "", false)
	if out := get(t, base+"/api/chat/pwcode/model"); out["needed"] != true {
		t.Fatalf("model needed: %v", out)
	}
	if out := get(t, base+"/api/chat/engine?last=pwcode"); out["lastModel"] != "" {
		t.Fatalf("picked for them: %v", out)
	}
	c := m.Conv.Create(nil, "")
	sse := post(t, base, hello(c.ID, map[string]any{"engine": "pwcode"}))
	if len(e.created) != 0 || len(f.created) != 0 || f.calls != 0 || studioAsked(gw) != 0 || !strings.Contains(sse, "Choose one of your endpoint") {
		t.Fatalf("without a model: endpoint's %d, account's %d/%d, Studio %d\n%s", len(e.created), len(f.created), f.calls, studioAsked(gw), sse)
	}
	post(t, base, hello(c.ID, map[string]any{"engine": "pwcode", "pwcodeModel": "inference-server/mine/tiny", "userMessageId": "u2"}))
	if len(e.created) != 1 || e.created[0]["model"] != "inference-server/mine/tiny" || f.calls != 0 {
		t.Fatalf("picked: %d made %v", len(e.created), e.created)
	}
}

// Install and use's Done moves the open chat to piko, and a chat that has
// messages says so in a line; one with none says nothing. Choosing the
// Studio assistant again sticks: the chat's next message is its, whatever
// this browser chose last.
func TestEndpointOnlyDoneMovesTheChatAndTheStudioStaysChoosable(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base, gw, _ := endpointOnlyBed(t, f, e, "", true)
	c := m.Conv.Create(nil, "")
	post(t, base, hello(c.ID, map[string]any{"model": "m"}))
	if studioAsked(gw) != 1 {
		t.Fatalf("Studio asked %d", studioAsked(gw))
	}
	code, out, _ := send(t, "PUT", base+"/api/chat/conversations/"+c.ID+"/engine", `{"engine":"pwcode","say":true}`)
	if code != 200 || out["noted"] != true {
		t.Fatalf("switch: %d %v", code, out)
	}
	last := replyOf(m, c.ID)
	if !strings.HasPrefix(last.ID, "note-engine-switch-") || deref(last.Content) != "piko answers this chat from here on, with your endpoint lab.example.org. [About switching](#view=help:chat?note=engine)" {
		t.Fatalf("note %s %q", last.ID, deref(last.Content))
	}
	// Said once: a second press says nothing more.
	if _, out, _ := send(t, "PUT", base+"/api/chat/conversations/"+c.ID+"/engine", `{"engine":"pwcode","say":true}`); out["noted"] != false {
		t.Errorf("said again: %v", out)
	}
	empty := m.Conv.Create(nil, "")
	if _, out, _ := send(t, "PUT", base+"/api/chat/conversations/"+empty.ID+"/engine", `{"engine":"pwcode","say":true}`); out["noted"] != false || len(m.Conv.Get(empty.ID).Messages) != 0 {
		t.Errorf("an empty chat: %v", out)
	}
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u2", "messages": []any{map[string]any{"role": "user", "content": "Now you"}}})
	if len(e.created) != 1 || studioAsked(gw) != 1 || f.calls != 0 {
		t.Fatalf("after Done: endpoint's made %d; Studio asked %d; account's asked %d", len(e.created), studioAsked(gw), f.calls)
	}
	// The menu offers both; the Studio assistant chosen again sticks.
	if out := get(t, base+"/api/chat/engine?conversation="+c.ID+"&last=pwcode"); out["pwcode"] != true || out["current"] != "pwcode" {
		t.Fatalf("menu: %v", out)
	}
	if code, out, _ := send(t, "PUT", base+"/api/chat/conversations/"+c.ID+"/engine", `{"engine":"studio"}`); code != 200 || out["noted"] != false {
		t.Fatalf("back: %d %v", code, out)
	}
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u3", "newChatEngine": "pwcode", "model": "m", "messages": []any{map[string]any{"role": "user", "content": "And you"}}})
	if studioAsked(gw) != 2 || len(e.messages) != 1 {
		t.Fatalf("back with the Studio: Studio asked %d; endpoint's sent %d", studioAsked(gw), len(e.messages))
	}
	if out := get(t, base+"/api/chat/engine?conversation="+c.ID+"&last=pwcode"); out["current"] != "studio" {
		t.Fatalf("did not stick: %v", out)
	}
}

// Where piko cannot answer a chat the person gave it, the Studio assistant
// does, with a note that says why: the endpoint daemon refused, or piko's
// list empty. A key piko cannot read is said in piko's reply.
func TestEndpointOnlySaysWhyPikoDoesNotAnswer(t *testing.T) {
	t.Run("refused", func(t *testing.T) {
		f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder", status: map[string]any{"pid": 1}}
		m, base, gw, _ := endpointOnlyBed(t, f, e, "", true)
		c := m.Conv.Create(nil, "")
		sse := post(t, base, hello(c.ID, map[string]any{"newChatEngine": "pwcode", "model": "m"}))
		if len(e.created) != 0 || f.calls != 0 || studioAsked(gw) != 1 {
			t.Fatalf("endpoint's made %d; account's asked %d; Studio asked %d\n%s", len(e.created), f.calls, studioAsked(gw), sse)
		}
		// Said once: piko for your endpoint, and why it is not used.
		if note := lastNote(m, c.ID); strings.Count(note, "piko for your endpoint") != 1 || !strings.Contains(note, "piko for your endpoint is not used: it does not say which process it is") {
			t.Fatalf("note %q", note)
		}
	})
	t.Run("list empty", func(t *testing.T) {
		f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn}
		m, base, gw, _ := endpointOnlyBed(t, f, e, "{}", true)
		c := m.Conv.Create(nil, "")
		post(t, base, hello(c.ID, map[string]any{"newChatEngine": "pwcode", "model": "m"}))
		if len(e.created) != 0 || f.calls != 0 || studioAsked(gw) != 1 {
			t.Fatalf("endpoint's made %d; account's asked %d; Studio asked %d", len(e.created), f.calls, studioAsked(gw))
		}
		if note := lastNote(m, c.ID); !strings.Contains(note, "piko has no endpoint of its own on this computer now") {
			t.Fatalf("note %q", note)
		}
	})
	t.Run("key unread", func(t *testing.T) {
		noKey := []map[string]any{{"type": "error", "content": "stream error: could not read the inference server credential file"}}
		f, e := &fakePW{script: helloTurn}, &fakePW{script: noKey, model: "inference-server/lab/coder"}
		m, base, gw, _ := endpointOnlyBed(t, f, e, "", true)
		c := m.Conv.Create(nil, "")
		post(t, base, hello(c.ID, map[string]any{"newChatEngine": "pwcode"}))
		if got := deref(replyOf(m, c.ID).Content); got != "piko has no key for lab on this computer now. Press Give it the key again in the notice on this chat." || f.calls != 0 || studioAsked(gw) != 0 {
			t.Fatalf("reply %q; account's asked %d; Studio asked %d", got, f.calls, studioAsked(gw))
		}
	})
}

// A chat piko answered with ACTIVATE needs that sign-in to go on: on a
// Studio that answers with an endpoint only, the Studio assistant answers
// it, with a note that says so, and the account's daemon is asked nothing.
func TestEndpointOnlyAnActivateChatIsNotGoneOnWith(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base, gw, _ := endpointOnlyBed(t, f, e, "", true)
	c := m.Conv.Create(nil, "")
	m.Conv.SetEngine(c.ID, enginePWCode)
	m.Conv.SetPWCode(c.ID, &conversations.PWCodeLink{Session: "s9", Model: "platform/gpt-5"})
	post(t, base, hello(c.ID, map[string]any{"model": "m"}))
	if f.calls != 0 || len(e.created) != 0 || studioAsked(gw) != 1 {
		t.Fatalf("account's asked %d; endpoint's made %d; Studio asked %d", f.calls, len(e.created), studioAsked(gw))
	}
	if note := lastNote(m, c.ID); !strings.Contains(note, "made with ACTIVATE") {
		t.Fatalf("note %q", note)
	}
}

// Signed in to ACTIVATE, nothing here applies: piko answers by default, in
// the account's daemon, as before.
func TestEndpointOnlyNothingChangesWithASignIn(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base, gw, _ := endpointOnlyBed(t, f, e, "", true)
	m.A.Providers.PlatformAvailable = func(*http.Request, string) bool { return true }
	if m.endpointOnlyHere(httpReq(t)) {
		t.Fatal("endpoint-only with a sign-in")
	}
	if out := get(t, base+"/api/chat/engine"); out["default"] != "pwcode" {
		t.Fatalf("engine: %v", out)
	}
	c := m.Conv.Create(nil, "")
	post(t, base, hello(c.ID, nil))
	if len(f.created) != 1 || len(e.created) != 0 || studioAsked(gw) != 0 {
		t.Fatalf("account's made %d; endpoint's made %d; Studio asked %d", len(f.created), len(e.created), studioAsked(gw))
	}
}

// The switch line names the model piko starts on, where it is one of the
// entry the Studio handed piko, so a wrong pick is seen; another's is not
// named, and a name is drawn as it is.
func TestEndpointOnlySwitchLineNamesTheModel(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base, _, _ := endpointOnlyBed(t, f, e, "", true)
	about := " [About switching](#view=help:chat?note=engine)"
	for _, c := range []struct{ model, want string }{
		{"inference-server/lab/big", "piko answers this chat from here on, with big on your endpoint lab.example.org." + about},
		{"inference-server/lab/stand/coder", "piko answers this chat from here on, with stand/coder on your endpoint lab.example.org." + about},
		{"inference-server/lab/[x](https://x.example)", `piko answers this chat from here on, with \[x\](https://x.example) on your endpoint lab.example.org.` + about},
		{"inference-server/mine/tiny", "piko answers this chat from here on, with your endpoint lab.example.org." + about},
		{"", "piko answers this chat from here on, with your endpoint lab.example.org." + about},
	} {
		chat := m.Conv.Create(nil, "")
		m.Conv.AppendNoteKind(chat.ID, "earlier", "an earlier line")
		body, _ := json.Marshal(map[string]any{"engine": "pwcode", "say": true, "model": c.model})
		if code, out, _ := send(t, "PUT", base+"/api/chat/conversations/"+chat.ID+"/engine", string(body)); code != 200 || out["noted"] != true {
			t.Fatalf("%q: %d %v", c.model, code, out)
		}
		if got := deref(replyOf(m, chat.ID).Content); got != c.want {
			t.Errorf("%q:\n got %q\nwant %q", c.model, got, c.want)
		}
	}
}

// A key the endpoint refused, on the entry the Studio handed piko, is said
// in the Studio's words with the way out that works here, and the page is
// told for its button; on an entry the person made, piko's own advice
// stays. The raw words go behind the details either way.
func TestEndpointRefusedKeySaysTheWayOutHere(t *testing.T) {
	rejected := "Inference server lab rejected its credential. Update its locally saved configuration on the session host with `pw piko inference-servers auth lab`, or update its configured environment variable or token file."
	refused := []map[string]any{{"type": "notice", "content": rejected}, {"type": "error", "content": rejected}}
	f, e := &fakePW{script: helloTurn}, &fakePW{script: refused, model: "inference-server/lab/coder"}
	m, base, _, _ := endpointOnlyBed(t, f, e, "", true)
	c := m.Conv.Create(nil, "")
	sse := post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "pwcodeModel": "inference-server/lab/coder", "newChatEngine": "pwcode",
		"messages": []any{map[string]any{"role": "user", "content": "Hello"}}})
	got := replyOf(m, c.ID)
	if body := deref(got.Content); body != "The endpoint refused the key. Put the right key in Settings, Accounts." {
		t.Fatalf("reply %q", body)
	}
	if !strings.Contains(got.Reasoning, "What piko said: "+rejected) {
		t.Errorf("details %q", got.Reasoning)
	}
	if !strings.Contains(sse, "event: pwcode_endpoint_key") || !strings.Contains(sse, `"refused":true`) || !strings.Contains(sse, `"ours":true`) {
		t.Errorf("no event for the page:\n%s", sse)
	}

	if strings.Contains(sse, `"older":true`) {
		t.Errorf("piko said to hold an older key:\n%s", sse)
	}

	// Right after a start with no change noted as pending, what piko holds
	// is not known in memory: an unknown key is not an older one, so the
	// way out is Settings, Accounts.
	es := &fakePW{script: refused, model: "inference-server/lab/coder"}
	ms, bases, _, _ := endpointOnlyBed(t, &fakePW{script: helloTurn}, es, "", true)
	pikoinstall.Of(ms.A).StudioEndpoint = func() *pikoinstall.StudioEndpoint {
		return &pikoinstall.StudioEndpoint{URL: "https://lab.example.org/v1", Token: "tok-saved"}
	}
	cs := ms.Conv.Create(nil, "")
	sses := post(t, bases, map[string]any{"conversationId": cs.ID, "userMessageId": "u1", "pwcodeModel": "inference-server/lab/coder", "newChatEngine": "pwcode",
		"messages": []any{map[string]any{"role": "user", "content": "Hello"}}})
	if body := deref(replyOf(ms, cs.ID).Content); body != "The endpoint refused the key. Put the right key in Settings, Accounts." {
		t.Fatalf("after a start with nothing pending: %q", body)
	}
	if strings.Contains(sses, `"older":true`) {
		t.Errorf("after a start with nothing pending, the event says older:\n%s", sses)
	}

	// piko holds an older key than the one saved in Settings, Accounts (a
	// change noted as pending that did not reach it): the line names the
	// notice's button, which gives it again, and the event says older for
	// the notice.
	eo := &fakePW{script: refused, model: "inference-server/lab/coder"}
	mo, baseo, _, _ := endpointOnlyBed(t, &fakePW{script: helloTurn}, eo, "", true)
	os.WriteFile(filepath.Join(mo.A.Cfg.IndexBase, "piko", "endpoints.json"),
		[]byte(`{"lab": {"url": "https://lab.example.org/v1", "token": "file", "file": "/k/lab", "studio": true, "pending": true, "at": "2026-12-01T00:00:00Z"}}`), 0o600)
	pikoinstall.Of(mo.A).StudioEndpoint = func() *pikoinstall.StudioEndpoint {
		return &pikoinstall.StudioEndpoint{URL: "https://lab.example.org/v1", Token: "tok-saved"}
	}
	co := mo.Conv.Create(nil, "")
	sseo := post(t, baseo, map[string]any{"conversationId": co.ID, "userMessageId": "u1", "pwcodeModel": "inference-server/lab/coder", "newChatEngine": "pwcode",
		"messages": []any{map[string]any{"role": "user", "content": "Hello"}}})
	if body := deref(replyOf(mo, co.ID).Content); body != "The endpoint refused the key piko has, an older one than the key saved in Settings, Accounts. Press Give it the key again in the notice on this chat." {
		t.Fatalf("older key: %q", body)
	}
	if !strings.Contains(sseo, `"older":true`) || !strings.Contains(sseo, `"refused":true`) {
		t.Errorf("older key, the event:\n%s", sseo)
	}

	// The person's own entry: piko's advice is theirs to follow.
	rejectedMine := strings.ReplaceAll(rejected, "lab", "mine")
	e2 := &fakePW{script: []map[string]any{{"type": "error", "content": rejectedMine}}, model: "inference-server/mine/tiny"}
	m2, base2, _, _ := endpointOnlyBed(t, &fakePW{script: helloTurn}, e2, "", true)
	c2 := m2.Conv.Create(nil, "")
	sse2 := post(t, base2, map[string]any{"conversationId": c2.ID, "userMessageId": "u1", "pwcodeModel": "inference-server/mine/tiny", "newChatEngine": "pwcode",
		"messages": []any{map[string]any{"role": "user", "content": "Hello"}}})
	if body := deref(replyOf(m2, c2.ID).Content); body != "piko did not finish this reply: "+rejectedMine {
		t.Fatalf("the person's entry: %q", body)
	}
	if strings.Contains(sse2, "event: pwcode_endpoint_key") {
		t.Errorf("a button for the person's own entry:\n%s", sse2)
	}
}

// lastNote is the content of the chat's last note (an engine note, say).
func lastNote(m *Module, id string) string {
	c := m.Conv.Get(id)
	for i := len(c.Messages) - 1; i >= 0; i-- {
		if strings.HasPrefix(c.Messages[i].ID, "note-") {
			return deref(c.Messages[i].Content)
		}
	}
	return ""
}

// A turn piko could not run because it has no key for the chat's endpoint
// (its Keychain item removed by hand) says so in words, with the way out:
// for an entry the person added in a terminal, piko's own command; the raw
// error goes behind the details, and the page is told for its button.
func TestAnEndpointChatWithoutItsKeySaysSo(t *testing.T) {
	noKey := []map[string]any{{"type": "error", "content": "stream error: could not read the inference server token from the OS credential store on this host"}}
	f, e := &fakePW{script: helloTurn}, &fakePW{script: noKey, model: "inference-server/mine/tiny"}
	// mine is the person's own, and no sign-in lets the account's piko
	// answer: the endpoint daemon's, with no key the Studio gave.
	m, base, _, _ := endpointOnlyBed(t, f, e, "", true)
	c := m.Conv.Create(nil, "")
	sse := post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "pwcodeModel": "inference-server/mine/tiny", "newChatEngine": "pwcode",
		"messages": []any{map[string]any{"role": "user", "content": "Hello"}}})
	got := replyOf(m, c.ID)
	want := "piko has no key for mine on this computer now. Run pw piko inference-servers auth mine"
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
