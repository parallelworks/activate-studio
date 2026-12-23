package chat

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/harness"
)

// The messages a person sends while a new chat is made wait for its first
// reply, and the page then sends them together in one turn: the history,
// those held, and the last. heldTurn is that request for messages 2 to n,
// after the first reply (replyID); the second message has an attachment.
// A page that names them (named) gives each held message its id and
// parent; an older page names only the last held one, as the parent of
// the turn's own, which the chat does not hold.
func heldTurn(conv string, n int, named bool, replyID, att string, more map[string]any) map[string]any {
	msgs := []any{
		map[string]any{"role": "user", "content": "message 1"},
		map[string]any{"role": "assistant", "content": "the first reply"},
	}
	parent := replyID
	for i := 2; i < n; i++ {
		mm := map[string]any{"role": "user", "content": fmt.Sprintf("message %d", i)}
		if i == 2 && att != "" {
			mm["attachment_ids"] = []string{att}
		}
		if named {
			mm["id"], mm["parent_id"] = heldID(i), parent
		}
		msgs = append(msgs, mm)
		parent = heldID(i)
		if !named {
			parent = fmt.Sprintf("pm-%d", i)
		}
	}
	own := map[string]any{"role": "user", "content": fmt.Sprintf("message %d", n)}
	if n == 2 && att != "" {
		own["attachment_ids"] = []string{att}
	}
	msgs = append(msgs, own)
	body := map[string]any{"conversationId": conv, "userMessageId": fmt.Sprintf("u%d", n), "parentMessageId": parent, "messages": msgs}
	for k, v := range more {
		body[k] = v
	}
	return body
}

// heldID is the id a page gives the i-th message, in the page's form.
func heldID(i int) string { return fmt.Sprintf("0000000%d-0000-4000-8000-000000000000", i) }

// lastReplyID is the id of the chat's last reply.
func lastReplyID(t *testing.T, m *Module, conv string) string {
	t.Helper()
	c := m.Conv.Get(conv)
	for i := len(c.Messages) - 1; i >= 0; i-- {
		if c.Messages[i].Role == "assistant" {
			return c.Messages[i].ID
		}
	}
	t.Fatalf("no reply in %+v", c.Messages)
	return ""
}

// reloaded is the chat as a page that opens it again reads it.
func reloaded(t *testing.T, base, conv string) []map[string]any {
	t.Helper()
	res, err := http.Get(base + "/api/chat/conversations/" + conv)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	var c struct {
		Messages []map[string]any `json:"messages"`
	}
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatalf("%s: %v", b, err)
	}
	return c.Messages
}

// holdsAll checks that the chat holds messages 1 to n, each once, in their
// order, the attachment on the second, each after the one before it and
// the second after the first reply: on the page as it reloads the chat.
func holdsAll(t *testing.T, base, conv string, n int, att string) {
	t.Helper()
	msgs := reloaded(t, base, conv)
	byID := map[string]map[string]any{}
	var said []string
	for _, mm := range msgs {
		byID[fmt.Sprint(mm["id"])] = mm
		if mm["role"] == "user" {
			said = append(said, fmt.Sprint(mm["content"]))
		}
	}
	var want []string
	for i := 1; i <= n; i++ {
		want = append(want, fmt.Sprintf("message %d", i))
	}
	if strings.Join(said, "|") != strings.Join(want, "|") {
		t.Fatalf("the person's messages after a reload: %q", said)
	}
	// From the last back to the first reply, by their parents.
	var chain []string
	for mm := byID[fmt.Sprintf("u%d", n)]; mm != nil && mm["role"] == "user"; mm = byID[fmt.Sprint(mm["parentId"])] {
		chain = append([]string{fmt.Sprint(mm["content"])}, chain...)
		if p := byID[fmt.Sprint(mm["parentId"])]; p != nil && p["role"] == "assistant" {
			chain = append([]string{"reply"}, chain...)
		}
	}
	if strings.Join(chain, "|") != "reply|"+strings.Join(want[1:], "|") {
		t.Errorf("the chain they follow: %q", chain)
	}
	if att == "" {
		return
	}
	for _, mm := range msgs {
		if mm["content"] != "message 2" {
			continue
		}
		a, _ := mm["attachments"].([]any)
		if len(a) != 1 || a[0].(map[string]any)["id"] != att || a[0].(map[string]any)["filename"] != "notes.txt" {
			t.Errorf("message 2's attachments after a reload: %v", mm["attachments"])
		}
	}
}

// inOrder checks that text has messages from to n, in order, a blank line
// apart, and none before from.
func inOrder(t *testing.T, text string, from, n int) {
	t.Helper()
	var want []string
	for i := from; i <= n; i++ {
		want = append(want, fmt.Sprintf("message %d", i))
	}
	if !strings.Contains(text, strings.Join(want, "\n\n")) {
		t.Errorf("sent %q, want %q in it", text, strings.Join(want, "\n\n"))
	}
	for i := 1; i < from; i++ {
		if strings.Contains(text, fmt.Sprintf("message %d\n", i)) || strings.HasSuffix(text, fmt.Sprintf("message %d", i)) {
			t.Errorf("message %d went again: %q", i, text)
		}
	}
}

func eachPage(t *testing.T, run func(t *testing.T, n int, named bool)) {
	for _, n := range []int{2, 3, 4} {
		for _, named := range []bool{true, false} {
			page := "an older page"
			if named {
				page = "a page that names them"
			}
			t.Run(fmt.Sprintf("%d messages, %s", n, page), func(t *testing.T) { run(t, n, named) })
		}
	}
}

// piko is sent all of them as one message, in their order a blank line
// apart, with the attachment; the chat keeps each, once, in its order.
func TestMessagesSentWhileAPikoChatIsMadeAllReachIt(t *testing.T) {
	eachPage(t, func(t *testing.T, n int, named bool) {
		f := &fakePW{script: helloTurn}
		m, base := pwModule(t, f, nil)
		att := attach(t, m, "notes.txt", []byte("the budget is in notes"))
		c := m.Conv.Create(nil, "")
		post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "message 1"}}})
		body := heldTurn(c.ID, n, named, lastReplyID(t, m, c.ID), att, nil)
		if sse := post(t, base, body); !strings.Contains(sse, "event: done") {
			t.Fatalf("%s", sse)
		}
		holdsAll(t, base, c.ID, n, att)
		f.mu.Lock()
		sent := append([]string(nil), f.messages...)
		f.mu.Unlock()
		if len(sent) != 2 {
			t.Fatalf("sent %q", sent)
		}
		inOrder(t, sent[1], 2, n)
		if !strings.Contains(sent[1], "[Attached file: notes.txt") {
			t.Errorf("without the attachment: %q", sent[1])
		}
		if strings.Contains(sent[1], "The person: message") {
			t.Errorf("told of them twice: %q", sent[1])
		}
		// The same turn sent again (a lost connection) keeps none twice.
		post(t, base, body)
		holdsAll(t, base, c.ID, n, att)
	})
}

// The Studio's own engine is given all of them already; the chat keeps
// each, once, in its order, with the attachment.
func TestMessagesSentWhileAStudioChatIsMadeAreAllKept(t *testing.T) {
	eachPage(t, func(t *testing.T, n int, named bool) {
		m, srv, gw, _ := newTestModule(t, nil)
		att := attach(t, m, "notes.txt", []byte("the budget is in notes"))
		gw.load([]reply{text("the first reply"), text("Done."), text("Again.")})
		post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "message 1"}}})
		body := heldTurn("c1", n, named, lastReplyID(t, m, "c1"), att, map[string]any{"model": "test-model"})
		post(t, srv.URL, body)
		holdsAll(t, srv.URL, "c1", n, att)
		post(t, srv.URL, body)
		holdsAll(t, srv.URL, "c1", n, att)
	})
}

// An outside harness is sent all of them as one message too.
func TestMessagesSentWhileAHarnessChatIsMadeAllReachIt(t *testing.T) {
	eachPage(t, func(t *testing.T, n int, named bool) {
		f := &fakeHarness{run: says("the first reply")}
		m, base, _ := withHarness(t, f)
		att := attach(t, m, "notes.txt", []byte("the budget is in notes"))
		c := m.Conv.Create(nil, "")
		askIt(t, base, c.ID, "u1", "message 1", nil)
		post(t, base, heldTurn(c.ID, n, named, lastReplyID(t, m, c.ID), att, map[string]any{"engine": "ursa", "model": "test-model"}))
		holdsAll(t, base, c.ID, n, att)
		f.mu.Lock()
		sent := append([]harness.Message(nil), f.sent...)
		f.mu.Unlock()
		if len(sent) != 2 {
			t.Fatalf("sent %v", sent)
		}
		inOrder(t, sent[1].Text, 2, n)
		if strings.Contains(sent[1].Text, "The person: message") {
			t.Errorf("told of them twice: %q", sent[1].Text)
		}
	})
}

// A turn that does not reach piko marks all of its messages not sent, and
// Retry sends them all again, together, keeping none twice.
func TestRetrySendsAllTheHeldMessagesToPikoAgain(t *testing.T) {
	for _, named := range []bool{true, false} {
		t.Run(fmt.Sprint("named ", named), func(t *testing.T) {
			f := &fakePW{script: helloTurn}
			m, base := pwModule(t, f, nil)
			c := m.Conv.Create(nil, "")
			post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "message 1"}}})
			reply := lastReplyID(t, m, c.ID)
			f.mu.Lock()
			f.routes = map[string]http.HandlerFunc{"POST /v1/sessions/s1/messages": func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, `{"error":"busy"}`, http.StatusBadRequest)
			}}
			f.mu.Unlock()
			body := heldTurn(c.ID, 4, named, reply, "", nil)
			if sse := post(t, base, body); !strings.Contains(sse, "event: error") {
				t.Fatalf("the send did not fail: %s", sse)
			}
			unsent := 0
			for _, mm := range m.Conv.Get(c.ID).Messages {
				if mm.Unsent {
					unsent++
				}
			}
			if unsent != 3 {
				t.Fatalf("not sent: %d of 3", unsent)
			}
			f.mu.Lock()
			f.routes = nil
			f.mu.Unlock()
			// Retry: the failed message again, as a new one after what it
			// followed; the history has the others and the failed one.
			retry := heldTurn(c.ID, 4, false, reply, "", nil)
			msgs := retry["messages"].([]any)
			msgs = append(msgs[:len(msgs)-1], map[string]any{"role": "user", "content": "message 2"}, map[string]any{"role": "user", "content": "message 3"},
				map[string]any{"role": "user", "content": "message 4"}, map[string]any{"role": "user", "content": "message 4"})
			retry["messages"] = append(msgs[:2], msgs[len(msgs)-4:]...)
			retry["userMessageId"] = "u4r"
			retry["parentMessageId"] = heldID(3)
			if !named {
				retry["parentMessageId"] = "pm-3"
			}
			post(t, base, retry)
			f.mu.Lock()
			sent := append([]string(nil), f.messages...)
			f.mu.Unlock()
			if len(sent) != 2 {
				t.Fatalf("sent %q", sent)
			}
			inOrder(t, sent[1], 2, 4)
			counts := map[string]int{}
			for _, mm := range m.Conv.Get(c.ID).Messages {
				if mm.Role == "user" {
					counts[mm.Text()]++
				}
				if mm.Unsent && mm.ID != "u4" {
					t.Errorf("still not sent: %s %q", mm.ID, mm.Text())
				}
			}
			if counts["message 2"] != 1 || counts["message 3"] != 1 {
				t.Errorf("kept: %v", counts)
			}
		})
	}
}

// A first reply that failed: its message goes with the held ones, as
// piko never had it.
func TestHeldMessagesAfterAFirstReplyThatFailedGoWithIt(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	f.routes = map[string]http.HandlerFunc{"POST /v1/sessions/s1/messages": func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"busy"}`, http.StatusBadRequest)
	}}
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "message 1"}}})
	f.mu.Lock()
	f.routes = nil
	f.mu.Unlock()
	body := heldTurn(c.ID, 4, true, "", "", nil)
	msgs := body["messages"].([]any)
	body["messages"] = append([]any{msgs[0]}, msgs[2:]...)
	body["messages"].([]any)[1].(map[string]any)["parent_id"] = "u1"
	post(t, base, body)
	f.mu.Lock()
	sent := append([]string(nil), f.messages...)
	f.mu.Unlock()
	if len(sent) != 1 {
		t.Fatalf("sent %q", sent)
	}
	inOrder(t, sent[0], 1, 4)
}

// A message edited, or another branch, is no held message: what the
// history has is the chat's.
func TestAnEditedMessageKeepsNoHistoryAgain(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	gw.load([]reply{text("one"), text("two")})
	one, two := "message 1", "message 2"
	m.Conv.CreateWith(nil, "", []conversations.Message{
		{ID: "u1", Role: "user", Content: &one},
		{ID: "u2", Role: "user", Content: &two, ParentID: sp("u1")},
	}, nil)
	c := m.Conv.List()[0]
	post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": c.ID, "userMessageId": "u2e", "parentMessageId": "u1",
		"messages": []any{map[string]any{"role": "user", "content": "message 1"}, map[string]any{"role": "user", "content": "message 2, edited"}}})
	var said []string
	for _, mm := range m.Conv.Get(c.ID).Messages {
		if mm.Role == "user" {
			said = append(said, mm.Text())
		}
	}
	if strings.Join(said, "|") != "message 1|message 2|message 2, edited" {
		t.Errorf("kept: %q", said)
	}
}

// A message the page posted to a reply as a steer that reached it only as
// the reply after it began is not taken in again: the turn has it.
func TestASteerOfAMessageTheTurnCarriesIsNotAddedAgain(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	att := attach(t, m, "notes.txt", []byte("notes"))
	gw.load([]reply{text("the first reply"), text("Done.")})
	post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "message 1"}}})
	end := m.Conv.BeginAnswer("c1")
	m.Conv.QueueSteer("c1", "q3", "message 3")
	sse := post(t, srv.URL, heldTurn("c1", 4, true, lastReplyID(t, m, "c1"), att, map[string]any{"model": "test-model"}))
	end()
	if strings.Contains(sse, "You added") || !strings.Contains(sse, `event: steer`+"\n"+`data: {"id":"q3"}`) {
		t.Errorf("%s", sse)
	}
}

// A page that had not the first reply yet (piko's session view sent the
// first message) sends that message again before the held ones: it is
// kept once, and piko is not sent it again.
func TestHeldMessagesFromAPageWithoutTheFirstReply(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "message 1"}}})
	body := heldTurn(c.ID, 4, false, lastReplyID(t, m, c.ID), "", nil)
	msgs := body["messages"].([]any)
	body["messages"] = append([]any{msgs[0]}, msgs[2:]...)
	post(t, base, body)
	holdsAll(t, base, c.ID, 4, "")
	f.mu.Lock()
	sent := append([]string(nil), f.messages...)
	f.mu.Unlock()
	if len(sent) != 2 {
		t.Fatalf("sent %q", sent)
	}
	inOrder(t, sent[1], 2, 4)
}

// A held message with the same words as the one the reply answered is a
// message of its own.
func TestAHeldMessageWithTheWordsOfTheFirstIsKept(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	gw.load([]reply{text("the first reply"), text("Done.")})
	post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "ok"}}})
	post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u3", "parentMessageId": "pm-2", "messages": []any{
		map[string]any{"role": "user", "content": "ok"}, map[string]any{"role": "assistant", "content": "the first reply"},
		map[string]any{"role": "user", "content": "ok"}, map[string]any{"role": "user", "content": "and more"}}})
	var said []string
	for _, mm := range m.Conv.Get("c1").Messages {
		if mm.Role == "user" {
			said = append(said, mm.Text())
		}
	}
	if strings.Join(said, "|") != "ok|ok|and more" {
		t.Errorf("kept: %q", said)
	}
}

// A held message's id is taken only in the form the page makes, and only
// when the chat does not hold it; its parent only when the chat holds it.
// The message is kept all the same, in its place; a page-form id the chat
// holds is a message sent again, kept once (see the tests above).
func TestHeldMessageIDsTheChatDoesNotTake(t *testing.T) {
	odd := func(body map[string]any, reply string) {
		msgs := body["messages"].([]any)
		msgs[2].(map[string]any)["id"] = "../../etc/passwd"
		msgs[2].(map[string]any)["parent_id"] = "no-such-message"
		msgs[3].(map[string]any)["id"] = "u1"
		msgs[3].(map[string]any)["parent_id"] = "../../etc/passwd"
		msgs = append(msgs[:4], map[string]any{"role": "user", "content": "message 4", "id": heldID(4), "parent_id": "u1"}, msgs[4])
		msgs[5].(map[string]any)["content"] = "message 5"
		body["messages"], body["userMessageId"], body["parentMessageId"] = msgs, "u5", heldID(4)
	}
	check := func(t *testing.T, m *Module, conv, reply string) {
		t.Helper()
		c := m.Conv.Get(conv)
		var said []string
		for _, mm := range c.Messages {
			if mm.ID == "../../etc/passwd" {
				t.Errorf("took the id %q", mm.ID)
			}
			if mm.Role == "user" {
				said = append(said, mm.Text())
			}
		}
		// message 3, named u1, is kept under an id of the turn's.
		if strings.Join(said, "|") != "message 1|message 2|message 3|message 4|message 5" {
			t.Errorf("kept: %q", said)
		}
		for _, mm := range c.Messages {
			if mm.Text() == "message 2" && deref(mm.ParentID) != reply {
				t.Errorf("message 2 follows %q", deref(mm.ParentID))
			}
			if mm.ID == "u1" && mm.Text() != "message 1" {
				t.Errorf("u1 now says %q", mm.Text())
			}
		}
	}
	t.Run("piko", func(t *testing.T) {
		f := &fakePW{script: helloTurn}
		m, base := pwModule(t, f, nil)
		c := m.Conv.Create(nil, "")
		post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "message 1"}}})
		reply := lastReplyID(t, m, c.ID)
		body := heldTurn(c.ID, 4, true, reply, "", nil)
		odd(body, reply)
		post(t, base, body)
		check(t, m, c.ID, reply)
	})
	t.Run("the Studio's own engine", func(t *testing.T) {
		m, srv, gw, _ := newTestModule(t, nil)
		gw.load([]reply{text("the first reply"), text("Done.")})
		post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "message 1"}}})
		reply := lastReplyID(t, m, "c1")
		body := heldTurn("c1", 4, true, reply, "", map[string]any{"model": "test-model"})
		odd(body, reply)
		post(t, srv.URL, body)
		check(t, m, "c1", reply)
	})
}
