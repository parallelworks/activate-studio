package chat

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// failing is a model's failure, as a provider's 500.
func failing() reply {
	return reply{status: 500, body: map[string]any{"error": map[string]any{"message": "the provider failed this one"}}}
}

// asked is the person's messages of the model's last request.
func asked(t *testing.T, gw *fakeGateway) []string {
	t.Helper()
	gw.mu.Lock()
	defer gw.mu.Unlock()
	if len(gw.requests) == 0 {
		t.Fatal("the model was not asked")
	}
	var req struct {
		Messages []struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		} `json:"messages"`
	}
	json.Unmarshal(gw.requests[len(gw.requests)-1], &req)
	var out []string
	for _, m := range req.Messages {
		if m.Role == "user" {
			s, ok := m.Content.(string)
			if !ok {
				b, _ := json.Marshal(m.Content)
				s = string(b)
			}
			out = append(out, s)
		}
	}
	return out
}

// theirs is the person's messages of the chat as a page reads it: words,
// error and the NotSent mark.
func theirs(t *testing.T, base, conv string) []string {
	t.Helper()
	var out []string
	for _, mm := range reloaded(t, base, conv) {
		if mm["role"] != "user" {
			continue
		}
		s := fmt.Sprint(mm["content"])
		if e, _ := mm["error"].(string); e != "" {
			s += " [error: " + e + "]"
		}
		if mm["notSent"] == true {
			s += " [not sent]"
		}
		out = append(out, s)
	}
	return out
}

func userMsg(s string) map[string]any  { return map[string]any{"role": "user", "content": s} }
func replyMsg(s string) map[string]any { return map[string]any{"role": "assistant", "content": s} }

// A message the model failed on stays in the chat as history: the turns
// after it do not tell the model of it, and its Retry, sent at the end of
// the chat, is told once. It reads back as not sent: with Retry until it is
// sent again, then with the quiet mark, no error.
func TestAFailedMessageIsToldToTheModelOnlyByItsRetry(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	gw.load([]reply{failing(), text("bravo answered"), text("retry answered")})
	if sse := post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u1", "messages": []any{userMsg("fail-me alpha")}}); !strings.Contains(sse, "event: error") {
		t.Fatalf("the failure: %s", sse)
	}
	post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u2", "parentMessageId": "u1",
		"messages": []any{userMsg("fail-me alpha"), userMsg("bravo after it")}})
	if got := asked(t, gw); strings.Join(got, "|") != "bravo after it" {
		t.Fatalf("the model was told, with bravo: %q", got)
	}
	if got := theirs(t, srv.URL, "c1"); len(got) != 2 || got[0] != "fail-me alpha [error: "+conversations.NotSentNote+"]" {
		t.Fatalf("before the Retry, read back: %q", got)
	}
	reply := lastReplyID(t, m, "c1")
	post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u3", "parentMessageId": reply,
		"messages": []any{userMsg("fail-me alpha"), userMsg("bravo after it"), replyMsg("bravo answered"), userMsg("fail-me alpha")}})
	if got := asked(t, gw); strings.Join(got, "|") != "bravo after it|fail-me alpha" {
		t.Fatalf("the model was told, with the Retry: %q", got)
	}
	if got := theirs(t, srv.URL, "c1"); strings.Join(got, "|") != "fail-me alpha [not sent]|bravo after it|fail-me alpha" {
		t.Fatalf("after the Retry, read back: %q", got)
	}
}

// A Retry with the failed message's own id takes its place: the record
// holds it once, the model is told it once, through a second failure, an
// edit of its words, and with its attachment.
func TestARetryInItsPlaceKeepsOneCopy(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	att := attach(t, m, "notes.txt", []byte("the budget is in notes"))
	gw.load([]reply{text("hello answered"), failing(), failing(), failing(), text("answered at last")})
	post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u1", "messages": []any{userMsg("hello first")}})
	reply := lastReplyID(t, m, "c1")
	f := map[string]any{"role": "user", "content": "fail-me alpha", "attachment_ids": []string{att}}
	turn := func(f map[string]any, history ...any) string {
		msgs := append([]any{userMsg("hello first"), replyMsg("hello answered")}, history...)
		return post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u2", "parentMessageId": reply, "messages": append(msgs, f)})
	}
	if sse := turn(f); !strings.Contains(sse, "event: error") {
		t.Fatalf("the failure: %s", sse)
	}
	// Retry, failing again: an older page also sends the failed one before it.
	turn(f, f)
	// An edit of it, failing again.
	edited := map[string]any{"role": "user", "content": "fail-me beta", "attachment_ids": []string{att}}
	turn(edited)
	if got := theirs(t, srv.URL, "c1"); strings.Join(got, "|") != "hello first|fail-me beta [error: "+conversations.NoReplyNote+"]" {
		t.Fatalf("after two failures and an edit: %q", got)
	}
	// Retry, answered.
	turn(edited, edited)
	if got := theirs(t, srv.URL, "c1"); strings.Join(got, "|") != "hello first|fail-me beta" {
		t.Fatalf("answered: %q", got)
	}
	n := 0
	for _, s := range asked(t, gw) {
		if strings.Contains(s, "fail-me") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("the model was told it %d times: %q", n, asked(t, gw))
	}
	c := m.Conv.Get("c1")
	var held int
	for _, cm := range c.Messages {
		if cm.ID == "u2" {
			held++
			var as []map[string]any
			json.Unmarshal(cm.Attachments, &as)
			if len(as) != 1 || cm.Unsent {
				t.Errorf("its attachments: %s, unsent %v", cm.Attachments, cm.Unsent)
			}
		}
	}
	if held != 1 {
		t.Fatalf("the record holds it %d times", held)
	}
	gw.mu.Lock()
	last := string(gw.requests[len(gw.requests)-1])
	gw.mu.Unlock()
	if strings.Count(last, "the budget is in notes") > 1 {
		t.Errorf("the attachment went more than once: %s", last)
	}
}
