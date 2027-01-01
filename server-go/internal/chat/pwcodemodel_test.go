package chat

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/llm"
)

func TestPWCodeChatPicksAModelTheConnectionOffers(t *testing.T) {
	offered := []string{"acct:codex/gpt-a", "acct:codex/gpt-b", "test-model"}
	for _, c := range []struct{ current, chosen, want string }{
		{"acct:anthropic/sonnet-x", "acct:codex/gpt-b", "acct:codex/gpt-b"}, // the Studio assistant's model
		{"acct:anthropic/sonnet-x", "test-model", "acct:codex/gpt-a"},       // not a platform model: the first one offered
		{"acct:anthropic/sonnet-x", "", "acct:codex/gpt-a"},
		{"acct:codex/gpt-a", "acct:codex/gpt-b", ""},  // offered: kept
		{"claude-code/haiku", "acct:codex/gpt-b", ""}, // pw code's own backend: kept
		{"", "acct:codex/gpt-b", ""},
	} {
		if got := pickPWCodeModel(c.current, c.chosen, offered, nil); got != c.want {
			t.Errorf("pick(%q, %q) = %q, want %q", c.current, c.chosen, got, c.want)
		}
	}
	if pickPWCodeModel("acct:anthropic/sonnet-x", "", nil, nil) != "" {
		t.Error("an empty listing changes nothing")
	}
	// A model offered whose call just failed for this person is left for
	// one that did not fail; a failing chosen model is passed over.
	failing := map[string]bool{"acct:codex/gpt-a": true}
	if got := pickPWCodeModel("acct:codex/gpt-a", "acct:codex/gpt-b", offered, failing); got != "acct:codex/gpt-b" {
		t.Errorf("off a failing model: %q", got)
	}
	if got := pickPWCodeModel("acct:anthropic/sonnet-x", "acct:codex/gpt-a", offered, failing); got != "acct:codex/gpt-b" {
		t.Errorf("a failing choice: %q", got)
	}
	if got := pickPWCodeModel("acct:codex/gpt-a", "", []string{"acct:codex/gpt-a"}, failing); got != "" {
		t.Errorf("nothing else to move to: %q", got)
	}
}

// Review 1, finding 10: a model's failed call is remembered for the key
// that made it. Another person's failure leaves this chat where it is; the
// person's own moves it, and the note says it failed rather than that it
// is not enabled.
func TestPWCodeChatModelFailuresArePerKey(t *testing.T) {
	f := &fakePW{script: helloTurn, model: "acct:codex/gpt-a"}
	m, base, gw := pwModuleGW(t, f, nil)
	gw.models = `{"data":[{"id":"acct:codex/gpt-a","object":"model"},{"id":"acct:codex/gpt-b","object":"model"}]}`
	m.LLM.RecordOutcome("someone-elses-key", "acct:codex/gpt-a", &llm.ModelFailure{Message: "rate limited", Status: 429})
	c := m.Conv.Create(nil, "")
	sse := post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "model": "acct:codex/gpt-b",
		"messages": []any{map[string]any{"role": "user", "content": "Hi"}}})
	if len(f.settings) != 0 || !strings.Contains(sse, `"modelMoved":false`) {
		t.Fatalf("another person's failure moved the chat: settings %q\n%s", f.settings, sse)
	}
	m.LLM.RecordOutcome("", "acct:codex/gpt-a", &llm.ModelFailure{Message: "rate limited", Status: 429})
	f.mcp = "ok"
	sse = post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u2", "model": "acct:codex/gpt-b",
		"messages": []any{map[string]any{"role": "user", "content": "Again"}}})
	if len(f.settings) != 1 || f.settings[0] != `{"model":"acct:codex/gpt-b"}` {
		t.Fatalf("their own failure: settings %q", f.settings)
	}
	if !strings.Contains(sse, `"modelNote":"Runs on gpt-b because gpt-a failed for you in the last ten minutes.`) ||
		strings.Contains(sse, "not enabled") {
		t.Errorf("note:\n%s", sse)
	}
}

// Review 1, finding 21: a move that fails is said in the chat, not only
// logged, and the link keeps the model the session is on.
func TestPWCodeChatSaysWhenTheModelCannotMove(t *testing.T) {
	f := &fakePW{script: helloTurn, model: "acct:anthropic/sonnet-x", refuseSettings: true}
	m, base, gw := pwModuleGW(t, f, nil)
	gw.models = `{"data":[{"id":"acct:codex/gpt-a","object":"model"}]}`
	c := m.Conv.Create(nil, "")
	sse := post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1",
		"messages": []any{map[string]any{"role": "user", "content": "Hi"}}})
	if !strings.Contains(sse, `"modelStuck":true`) || !strings.Contains(sse, "sonnet-x is not enabled for you, and piko did not take gpt-a in its place: ") ||
		!strings.Contains(sse, `"modelMoved":false`) {
		t.Errorf("pwcode event:\n%s", sse)
	}
	if l := m.Conv.Get(c.ID).PWCode; l == nil || l.Model != "acct:anthropic/sonnet-x" {
		t.Errorf("link: %+v", l)
	}
}

func TestPWCodeChatMovesOffAModelTheConnectionDoesNotOffer(t *testing.T) {
	f := &fakePW{script: helloTurn, model: "acct:anthropic/sonnet-x"}
	m, base, gw := pwModuleGW(t, f, nil)
	gw.models = `{"data":[{"id":"acct:codex/gpt-a","object":"model"},{"id":"acct:codex/gpt-b","object":"model"}]}`
	c := m.Conv.Create(nil, "")
	sse := post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "model": "acct:codex/gpt-b",
		"messages": []any{map[string]any{"role": "user", "content": "What is the budget?"}}})
	if len(f.settings) != 1 || f.settings[0] != `{"model":"acct:codex/gpt-b"}` {
		t.Fatalf("settings sent: %q", f.settings)
	}
	if !strings.Contains(sse, `"model":"acct:codex/gpt-b","modelNote":"Runs on gpt-b because sonnet-x is not enabled for you. Choose another under Settings, External access, piko model."`) ||
		!strings.Contains(sse, `"modelMoved":true`) {
		t.Errorf("pwcode event:\n%s", sse)
	}
	l := m.Conv.Get(c.ID).PWCode
	if l == nil || l.Model != "acct:codex/gpt-b" || !strings.Contains(l.ModelNote, "Settings, External access, piko model") || l.ModelFrom != "acct:anthropic/sonnet-x" {
		t.Fatalf("link: %+v", l)
	}
	// The next message finds the session on an offered model and leaves it.
	f.mcp = "ok"
	sse = post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u2", "model": "acct:codex/gpt-a",
		"messages": []any{map[string]any{"role": "user", "content": "And last year?"}}})
	if len(f.settings) != 1 || !strings.Contains(sse, `"modelMoved":false`) {
		t.Errorf("second turn: settings %q\n%s", f.settings, sse)
	}
}

func TestPWCodeChatKeepsTheModelSettingsName(t *testing.T) {
	f := &fakePW{script: helloTurn, model: "acct:anthropic/sonnet-x"}
	m, base, gw := pwModuleGW(t, f, map[string]string{"PWCODE_MODEL": "acct:anthropic/sonnet-x"})
	gw.models = `{"data":[{"id":"acct:codex/gpt-a","object":"model"}]}`
	c := m.Conv.Create(nil, "")
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1",
		"messages": []any{map[string]any{"role": "user", "content": "Hi"}}})
	if len(f.settings) != 0 || m.Conv.Get(c.ID).PWCode.ModelNote != "" {
		t.Errorf("settings sent: %q", f.settings)
	}
}

// Retest A: a session the Studio starts for an agent (delegated from a pw
// code chat, or a standing agent's) moves off pw code's model when the
// connection does not offer it, as the chat's own session does, and a
// pw code chat's tools carry the model the chat runs on, so a delegated
// session starts on it.
func TestAnAgentSessionStartsOnAModelTheConnectionOffers(t *testing.T) {
	f := &fakePW{script: helloTurn, model: "acct:anthropic/sonnet-x"}
	m, _, gw := pwModuleGW(t, f, nil)
	gw.models = `{"data":[{"id":"acct:codex/gpt-a","object":"model"},{"id":"acct:codex/gpt-b","object":"model"}]}`
	r := httptest.NewRequest("POST", "/api/chat", nil)
	if m.A.Providers.AgentModel == nil {
		t.Fatal("the chat does not offer the rule to agents")
	}
	pick, why := m.A.Providers.AgentModel(r, "acct:anthropic/sonnet-x", "acct:codex/gpt-b")
	if pick != "acct:codex/gpt-b" || !strings.Contains(why, "acct:anthropic/sonnet-x is not enabled for the AI connection") {
		t.Fatalf("pick %q, %q", pick, why)
	}
	if pick, _ := m.agentModel(r, "acct:anthropic/sonnet-x", ""); pick != "acct:codex/gpt-a" {
		t.Fatalf("with nothing chosen: %q", pick)
	}
	if pick, _ := m.agentModel(r, "acct:codex/gpt-a", "acct:codex/gpt-b"); pick != "" {
		t.Fatalf("an offered model was moved: %q", pick)
	}

	c := m.Conv.Create(nil, "")
	m.Conv.SetPWCode(c.ID, &conversations.PWCodeLink{Session: "20261122-100000-chatch", Model: "acct:codex/gpt-b"})
	tc, _ := m.chatToolCtx(r, c.ID)
	if deref(tc.Model) != "acct:codex/gpt-b" {
		t.Fatalf("the chat's tools run without its model: %q", deref(tc.Model))
	}
}

// A new pw code chat's composer offers pw code's models before the first
// message: the model picked there, with the allocation that bills it, is
// the one the session is made with, over the Studio's own (Settings), and
// the Studio does not move it to another.
func TestANewPWCodeChatStartsOnTheModelPickedBeforeItsFirstMessage(t *testing.T) {
	first := func(t *testing.T, env map[string]string, pick map[string]any) (*fakePW, *conversations.PWCodeLink) {
		t.Helper()
		f := &fakePW{script: helloTurn, model: "acct:anthropic/sonnet-x"}
		m, base, gw := pwModuleGW(t, f, env)
		gw.models = `{"data":[{"id":"acct:codex/gpt-a","object":"model"}]}`
		c := m.Conv.Create(nil, "")
		body := map[string]any{"conversationId": c.ID, "userMessageId": "u1", "model": "acct:codex/gpt-a",
			"messages": []any{map[string]any{"role": "user", "content": "Hi"}}}
		for k, v := range pick {
			body[k] = v
		}
		post(t, base, body)
		if len(f.created) != 1 {
			t.Fatalf("created %d sessions", len(f.created))
		}
		return f, m.Conv.Get(c.ID).PWCode
	}
	// A platform model the connection does not offer, picked by the
	// person: the session is made with it and the allocation that bills
	// it, and the Studio does not move it to one it offers.
	f, l := first(t, nil, map[string]any{"pwcodeModel": "acct:anthropic/sonnet-x", "pwcodeAllocation": "alloc-1"})
	if f.created[0]["model"] != "acct:anthropic/sonnet-x" || f.created[0]["allocation"] != "alloc-1" || len(f.settings) != 0 || l.ModelNote != "" {
		t.Errorf("picked: created %v %v, settings %q, note %q", f.created[0]["model"], f.created[0]["allocation"], f.settings, l.ModelNote)
	}
	// The pick wins over the model Settings names.
	if f, _ := first(t, map[string]string{"PWCODE_MODEL": "claude-code/haiku"}, map[string]any{"pwcodeModel": "claude-code/sonnet"}); f.created[0]["model"] != "claude-code/sonnet" || f.created[0]["allocation"] != nil {
		t.Errorf("over Settings: %v %v", f.created[0]["model"], f.created[0]["allocation"])
	}
	// The effort chosen with it, of pw code's levels; pw code's own without one.
	if f, _ := first(t, nil, map[string]any{"pwcodeEffort": "xhigh"}); f.created[0]["effort"] != "xhigh" {
		t.Errorf("effort: %v", f.created[0]["effort"])
	}
	for _, pick := range []map[string]any{{"pwcodeEffort": "minimal"}, {"pwcodeEffort": "bogus"}, {"effort": "max"}} {
		if f, _ := first(t, nil, pick); f.created[0]["effort"] != nil {
			t.Errorf("effort %v: %v", pick, f.created[0]["effort"])
		}
	}
	// Without a pick, the Studio's own, as before.
	if f, _ := first(t, map[string]string{"PWCODE_MODEL": "claude-code/haiku"}, nil); f.created[0]["model"] != "claude-code/haiku" {
		t.Errorf("no pick: %v", f.created[0]["model"])
	}
}

// The permission mode chosen in a new chat's composer for the Studio's own
// machine is the one its session starts in, over the mode Settings names;
// without one, Settings' mode holds, and one the Studio does not know is
// refused before a session is made.
func TestANewPWCodeChatOnTheStudiosMachineStartsInTheModePicked(t *testing.T) {
	first := func(t *testing.T, env map[string]string, pick map[string]any) (*fakePW, string) {
		t.Helper()
		f := &fakePW{script: helloTurn}
		m, base := pwModule(t, f, env)
		c := m.Conv.Create(nil, "")
		body := map[string]any{"conversationId": c.ID, "userMessageId": "u1",
			"messages": []any{map[string]any{"role": "user", "content": "Hi"}}}
		for k, v := range pick {
			body[k] = v
		}
		return f, post(t, base, body)
	}
	for _, mode := range []string{"read-only", "accept-edits", "auto", "bypass-permissions"} {
		f, _ := first(t, map[string]string{"PWCODE_PERMISSION_MODE": "auto"}, map[string]any{"pwcodeMode": mode})
		if len(f.created) != 1 || f.created[0]["permissionMode"] != mode {
			t.Errorf("%s: created %v", mode, f.created)
		}
	}
	// The Studio's machine named by its id is the same machine.
	if f, _ := first(t, nil, map[string]any{"pwcodeMachine": "studio", "pwcodeMode": "read-only"}); len(f.created) != 1 || f.created[0]["permissionMode"] != "read-only" {
		t.Errorf("named studio: %v", f.created)
	}
	if f, _ := first(t, map[string]string{"PWCODE_PERMISSION_MODE": "accept-edits"}, nil); len(f.created) != 1 || f.created[0]["permissionMode"] != "accept-edits" {
		t.Errorf("no pick: %v", f.created)
	}
	// Plan is taken where piko takes it (pwcodeplanstart_test.go).
	for _, mode := range []string{"everything"} {
		if f, sse := first(t, nil, map[string]any{"pwcodeMode": mode}); len(f.created) != 0 || !strings.Contains(sse, "does not start a session in "+mode+" mode") {
			t.Errorf("%s: created %v, %s", mode, f.created, sse)
		}
	}
}
