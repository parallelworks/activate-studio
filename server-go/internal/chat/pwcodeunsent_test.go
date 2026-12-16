package chat

import (
	"strings"
	"testing"
)

// A message refused before it reached pw code is no turn the session
// missed: sent again, after one refusal or two, it goes by itself.
func TestARefusedMessageSentAgainIsNotItsOwnHistory(t *testing.T) {
	for _, refusals := range []int{1, 2} {
		f := &fakePW{script: helloTurn, status: map[string]any{"machineId": "d9", "hostname": "login1"}}
		w := &clusterWhoami{said: noSignIn, code: 1}
		m := unsignedCluster(t, f, w)
		c := m.Conv.CreateWith(nil, "cy", nil, nil)
		ids := []string{"u1", "u2", "u3"}
		for _, id := range ids[:refusals] {
			if sse := sendAs(t, m, "cy", c.ID, id, "", ""); !strings.Contains(sse, "is not signed in to ACTIVATE") {
				t.Fatalf("%d refusals: not refused:\n%s", refusals, sse)
			}
		}
		// They stay in the chat.
		if got := m.Conv.Get(c.ID); len(got.Messages) != refusals {
			t.Errorf("%d refusals: the chat has %d messages", refusals, len(got.Messages))
		}
		w.set("cy", 0)
		if sse := sendAs(t, m, "cy", c.ID, ids[refusals], "", ""); !strings.Contains(sse, "event: done") {
			t.Fatalf("%d refusals: sent again:\n%s", refusals, sse)
		}
		f.mu.Lock()
		sent := append([]string(nil), f.messages...)
		f.mu.Unlock()
		if len(sent) != 1 || strings.Count(sent[0], "hello") != 1 || strings.Contains(sent[0], "before you joined it") {
			t.Errorf("%d refusals: pw code had %q", refusals, sent)
		}
	}
}

// A message pw code had, whose answer failed, is a turn like any other:
// a new session is told of it.
func TestAMessageWhoseAnswerFailedStaysInTheHistory(t *testing.T) {
	f := &fakePW{script: []map[string]any{{"type": "error", "content": "the model call ended"}}}
	m, base := pwModule(t, f, nil)
	id := m.Conv.Create(nil, "").ID
	say := func(msg, parent, text string) string {
		return post(t, base, map[string]any{"conversationId": id, "userMessageId": msg, "parentMessageId": parent,
			"messages": []any{map[string]any{"role": "user", "content": text}}})
	}
	if sse := say("u1", "", "What is the budget?"); !strings.Contains(sse, "the model call ended") {
		t.Fatalf("the answer did not fail:\n%s", sse)
	}
	// The chat goes on in a new session.
	m.Conv.SetPWCode(id, nil)
	f.mu.Lock()
	f.script = helloTurn
	f.mu.Unlock()
	ms := m.Conv.Get(id).Messages
	say("u2", ms[len(ms)-1].ID, "go on")
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.messages) != 2 || !strings.Contains(f.messages[1], "The person: What is the budget?") || !strings.HasSuffix(f.messages[1], "go on") {
		t.Errorf("pw code had %q", f.messages)
	}
}
