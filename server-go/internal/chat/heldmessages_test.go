package chat

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/harness"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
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

// A first reply that failed: the held ones go with the next message, and
// the failed first one does not come with them; only Retry sends it.
func TestHeldMessagesAfterAFirstReplyThatFailedGoWithoutIt(t *testing.T) {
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
	inOrder(t, sent[0], 2, 4)
	if strings.Contains(sent[0], "message 1") {
		t.Errorf("the failed one went too: %q", sent[0])
	}
}

// failPW makes piko's session refuse the messages sent to it, or take
// them again.
func failPW(f *fakePW, fail bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes = nil
	if fail {
		f.routes = map[string]http.HandlerFunc{"POST /v1/sessions/s1/messages": func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, `{"error":"busy"}`, http.StatusBadRequest)
		}}
	}
}

// pikoGot is the last message piko was sent, and how many it was sent.
func pikoGot(f *fakePW) (string, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.messages) == 0 {
		return "", 0
	}
	return f.messages[len(f.messages)-1], len(f.messages)
}

// A message the person types after one that failed goes alone: they saw
// the first fail and may have written the second in its place.
func TestAMessageAfterOneThatFailedGoesAlone(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "message 1"}}})
	reply := lastReplyID(t, m, c.ID)
	first := []any{map[string]any{"role": "user", "content": "message 1"}, map[string]any{"role": "assistant", "content": "the first reply"}}
	failPW(f, true)
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "uA", "parentMessageId": reply,
		"messages": append(first[:2:2], map[string]any{"role": "user", "content": "delete the old logs"})})
	failPW(f, false)
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "uB", "parentMessageId": "uA",
		"messages": append(first[:2:2], map[string]any{"role": "user", "content": "delete the old logs"}, map[string]any{"role": "user", "content": "only list the old logs"})})
	got, n := pikoGot(f)
	if n != 2 || !strings.Contains(got, "only list the old logs") || strings.Contains(got, "delete the old logs") {
		t.Fatalf("sent %d, the last %q", n, got)
	}
}

// Retry of a turn sends again what that turn carried, no more: not an
// older failed message above it.
func TestRetrySendsOnlyTheTurnItRetries(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "message 1"}}})
	reply := lastReplyID(t, m, c.ID)
	first := []any{map[string]any{"role": "user", "content": "message 1"}, map[string]any{"role": "assistant", "content": "the first reply"}}
	a := map[string]any{"role": "user", "content": "message A"}
	b := map[string]any{"role": "user", "content": "message B"}
	failPW(f, true)
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "uA", "parentMessageId": reply, "messages": append(first[:2:2], a)})
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "uB", "parentMessageId": "uA", "messages": append(first[:2:2], a, b)})
	failPW(f, false)
	// Retry on B: B again as a new message, after what B followed.
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "uBr", "parentMessageId": "uA", "messages": append(first[:2:2], a, b, b)})
	got, n := pikoGot(f)
	if n != 2 || got != "message B" && !strings.HasSuffix(got, "\nmessage B") || strings.Contains(got, "message A") {
		t.Fatalf("sent %d, the last %q", n, got)
	}
	for _, mm := range m.Conv.Get(c.ID).Messages {
		if mm.ID == "uA" && !mm.Unsent {
			t.Errorf("A is marked sent")
		}
	}
}

// A steer with the words of a message the turn carries is that message
// only once, and only near the turn's start: "continue" sent again later
// is a message of its own.
func TestASteerWithTheWordsOfACarriedMessageIsTakenOnce(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	gw.load([]reply{text("the first reply"), text("Done.")})
	post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "message 1"}}})
	end := m.Conv.BeginAnswer("c1")
	m.Conv.QueueSteer("c1", "q3", "message 3")
	m.Conv.QueueSteer("c1", "q3b", "message 3")
	sse := post(t, srv.URL, heldTurn("c1", 4, true, lastReplyID(t, m, "c1"), "", map[string]any{"model": "test-model"}))
	end()
	if strings.Count(sse, `*You added:* message 3\n\n"}`) != 1 {
		t.Errorf("want the second taken in once: %s", sse)
	}
	now := time.Now()
	for _, c := range []struct {
		at   time.Time
		want bool
	}{{now, true}, {now.Add(9 * time.Second), true}, {now.Add(-9 * time.Second), true}, {now.Add(11 * time.Second), false}, {now.Add(time.Minute), false}, {time.Time{}, false}} {
		if got := carriedSteer(now, c.at); got != c.want {
			t.Errorf("a steer %v after the turn's start: %v", c.at.Sub(now), got)
		}
	}
}

// Only a file of the chat's attachments folder is kept with its size and
// time; an id naming another file of the library is not taken.
func TestAttachmentsKeptAreTheAttachmentsFolders(t *testing.T) {
	m, _, _, _ := newTestModule(t, nil)
	att := attach(t, m, "notes.txt", []byte("notes"))
	deep := filepath.Join(m.A.Cfg.KBRoot, attachDir, "deep")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deep, "plan.txt"), []byte("plan"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.A.Cfg.KBRoot, "plan.txt"), []byte("plan"), 0o644); err != nil {
		t.Fatal(err)
	}
	refs := m.attachmentRefs(httptest.NewRequest("GET", "/", nil), []string{att, encodeAttachID(attachDir + "/deep/plan.txt"), encodeAttachID("plan.txt"), encodeAttachID(attachDir + "/../plan.txt")})
	var got []map[string]any
	if err := json.Unmarshal(refs, &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0]["size"] != float64(5) || got[0]["uploadedAt"] == nil || got[1]["size"] != float64(0) || got[1]["uploadedAt"] != nil {
		t.Errorf("kept %s", refs)
	}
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

// p80: a new chat's first message failed, and a message sent during it
// waited in the page's queue. Retry sends the failed one again in its place
// and brings the waiting one with it, which the chat keeps after it, where
// it goes with no turn: it is kept as not sent, with a Retry of its own,
// and piko gets the first once.
func TestAMessageThatCameWithARetryInItsPlaceIsKeptAsNotSent(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	failPW(f, true)
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "message 1"}}})
	failPW(f, false)
	// As the page sends it: the waiting one first, named, after what the
	// failed one followed (nothing); the failed one's id, and its parent
	// the waiting one.
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "parentMessageId": heldID(2),
		"messages": []any{map[string]any{"role": "user", "content": "bravo two", "id": heldID(2), "parent_id": nil}, map[string]any{"role": "user", "content": "message 1"}}})
	settle(m)
	got, n := pikoGot(f)
	if n != 1 || got != "message 1" {
		t.Fatalf("sent %d, the last %q", n, got)
	}
	var bravo []conversations.Message
	for _, mm := range m.Conv.Get(c.ID).Messages {
		if mm.Text() == "bravo two" {
			bravo = append(bravo, mm)
		}
		if mm.ID == "u1" && mm.Unsent {
			t.Errorf("the first is still not sent")
		}
	}
	if len(bravo) != 1 || !bravo[0].Unsent {
		t.Fatalf("the waiting message: %+v (chat %v)", bravo, order(m, c.ID))
	}
}

// p80 where the chat's queue had taken the waiting message: it has its
// card already when the failed first message's Retry brings it again.
// The chat keeps one card for it.
func TestAMessageThatCameWithARetryInItsPlaceAndHasACardHasOne(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	failPW(f, true)
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "message 1"}}})
	failPW(f, false)
	m.Conv.SteerUnsent(c.ID, conversations.PikoSteer{Session: "s1", Note: queuedNote + "q1", After: "u1", At: m.Conv.Now(), Text: "bravo two"})
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "parentMessageId": heldID(2),
		"messages": []any{map[string]any{"role": "user", "content": "bravo two", "id": heldID(2), "parent_id": nil}, map[string]any{"role": "user", "content": "message 1"}}})
	settle(m)
	if n := cards(m, c.ID, "bravo two"); n != 1 {
		t.Fatalf("cards: %d (%v)", n, order(m, c.ID))
	}
}

// A long steer is taken whole: the chat's queue keeps it so, and the
// Studio's assistant, whose model's window the Studio does not know, takes
// all of it, as it takes a message of that length.
func TestTheStudiosAssistantTakesALongSteerWhole(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	gw.load([]reply{text("the first reply"), text("Done.")})
	post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "message 1"}}})
	end := m.Conv.BeginAnswer("c1")
	long := strings.Repeat("x", 6000)
	if code, out, _ := send(t, http.MethodPost, srv.URL+"/api/chat/steer", `{"conversationId":"c1","id":"q2","text":"`+long+`"}`); code != 200 || out["queued"] != true {
		t.Fatalf("steer: %d %v", code, out)
	}
	sse := post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u3", "parentMessageId": lastReplyID(t, m, "c1"), "messages": []any{
		map[string]any{"role": "user", "content": "message 1"}, map[string]any{"role": "assistant", "content": "the first reply"}, map[string]any{"role": "user", "content": "message 3"}}})
	end()
	if !strings.Contains(sse, `*You added:* `+long+`\n\n"}`) || strings.Contains(sse, "steer_refused") {
		t.Errorf("the steer taken: %.300s", sse)
	}
	if asked := modelAsked(t, gw); !strings.Contains(asked, "take it into account from here on: "+long+`"`) {
		t.Errorf("the model was not given it whole: %d characters asked", len(asked))
	}
}

// A steer too long for the model's window, with what the turn holds, is
// refused with why, not cut: it goes after the reply as its own message
// (the page keeps it), and so does each sent after it, in their order. One
// that fits before it is taken in.
func TestASteerTooLongForTheModelsWindowGoesAfterTheReply(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, map[string]string{"CHAT_MODEL_WINDOWS": `{"test-model":30000}`})
	gw.load([]reply{text("the first reply"), text("Done.")})
	post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "message 1"}}})
	end := m.Conv.BeginAnswer("c1")
	long := strings.Repeat("x ", 60000)
	for _, s := range []struct{ id, text string }{{"q1", "a short one"}, {"q2", long}, {"q3", "a short one after it"}} {
		b, _ := json.Marshal(map[string]any{"conversationId": "c1", "id": s.id, "text": s.text})
		if code, out, _ := send(t, http.MethodPost, srv.URL+"/api/chat/steer", string(b)); code != 200 || out["queued"] != true {
			t.Fatalf("steer %s: %d %v", s.id, code, out)
		}
	}
	sse := post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u3", "parentMessageId": lastReplyID(t, m, "c1"), "messages": []any{
		map[string]any{"role": "user", "content": "message 1"}, map[string]any{"role": "assistant", "content": "the first reply"}, map[string]any{"role": "user", "content": "message 3"}}})
	end()
	if !strings.Contains(sse, `*You added:* a short one\n\n"}`) || !strings.Contains(sse, `event: steer`+"\n"+`data: {"id":"q1"}`) {
		t.Errorf("the short one before it was not taken in: %.400s", sse)
	}
	for _, id := range []string{"q2", "q3"} {
		if !strings.Contains(sse, `event: steer_refused`+"\n"+`data: {"id":"`+id+`","why":"`+steerTooLong+`"}`) {
			t.Errorf("%s not refused with why: %.600s", id, sse)
		}
		if strings.Contains(sse, `event: steer`+"\n"+`data: {"id":"`+id+`"}`) {
			t.Errorf("%s said taken", id)
		}
	}
	if asked := modelAsked(t, gw); strings.Contains(asked, "x x x") || strings.Contains(asked, "a short one after it") {
		t.Errorf("the model was given what was refused")
	}
}

// modelAsked is the last request the model was sent.
func modelAsked(t *testing.T, gw *fakeGateway) string {
	t.Helper()
	gw.mu.Lock()
	defer gw.mu.Unlock()
	if len(gw.requests) == 0 {
		t.Fatal("the model was asked nothing")
	}
	return string(gw.requests[len(gw.requests)-1])
}

// A steer the reply refused as too long goes after it from the page. Where
// the page went first (closed, reloaded), the chat keeps it as a message
// not sent after the turn, whole, once; where the page sent it, where the
// person took it back, and after Stop (the page that stopped keeps it
// queued), the chat does not.
func TestARefusedSteerThePageDidNotSendIsKeptNotSent(t *testing.T) {
	long := "LONG " + strings.Repeat("x ", 60000) + "END"
	for _, tc := range []string{"page went", "page sent it", "page sent it late", "retried", "taken back", "stopped"} {
		t.Run(tc, func(t *testing.T) {
			m, srv, gw, _ := newTestModule(t, map[string]string{"CHAT_MODEL_WINDOWS": `{"test-model":30000}`})
			m.pw.mu.Lock()
			m.pw.queueGrace = 50 * time.Millisecond
			m.pw.mu.Unlock()
			hold := make(chan struct{})
			release := sync.OnceFunc(func() { close(hold) })
			t.Cleanup(release)
			held := text("Done.")
			held.wait = hold
			gw.load([]reply{text("the first reply"), held, text("Next answered.")})
			post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u1", "messages": []any{userMsg("message 1")}})
			first := lastReplyID(t, m, "c1")
			end := m.Conv.BeginAnswer("c1")
			if code, out, _ := send(t, http.MethodPost, srv.URL+"/api/chat/steer", `{"conversationId":"c1","id":"q1","text":"`+long+`"}`); code != 200 || out["queued"] != true {
				t.Fatalf("steer: %d %v", code, out)
			}
			done := make(chan string, 1)
			go func() {
				done <- post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u3", "parentMessageId": first,
					"messages": []any{userMsg("message 1"), replyMsg("the first reply"), userMsg("message 3")}})
			}()
			asked := func() int {
				gw.mu.Lock()
				defer gw.mu.Unlock()
				return len(gw.requests)
			}
			for i := 0; i < 200 && asked() < 2; i++ {
				time.Sleep(10 * time.Millisecond)
			}
			switch tc {
			case "taken back":
				if code, out, _ := send(t, http.MethodPost, srv.URL+"/api/chat/steer", `{"conversationId":"c1","id":"q1","withdraw":true}`); code != 200 || out["withdrawn"] != true {
					t.Fatalf("withdraw: %d %v", code, out)
				}
			case "stopped":
				if code, out, _ := send(t, http.MethodPost, srv.URL+"/api/chat/conversations/c1/stop", `{}`); code != 200 {
					t.Fatalf("stop: %d %v", code, out)
				}
			}
			release()
			if sse := <-done; !strings.Contains(sse, `event: steer_refused`) {
				t.Fatalf("not refused: %.300s", sse)
			}
			end()
			// The page's queue after the reply: the refused one, then the
			// turn's own; late, where the page was on another chat until the
			// chat had kept it.
			sendQueue := func() {
				queued := map[string]any{"role": "user", "content": long, "id": heldID(4), "parent_id": lastReplyID(t, m, "c1")}
				post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u5", "parentMessageId": heldID(4),
					"messages": []any{userMsg("message 1"), replyMsg("the first reply"), userMsg("message 3"), replyMsg("Done."), queued, userMsg("next")}})
			}
			switch tc {
			case "page sent it":
				sendQueue()
			case "page went":
				keptNotSent(t, srv.URL, "c1", strings.TrimSpace(long))
			case "page sent it late":
				keptNotSent(t, srv.URL, "c1", strings.TrimSpace(long))
				sendQueue()
			case "retried":
				// Retry on the kept one, as the ui sends it: its words, a new
				// id, its parent.
				kept := keptNotSent(t, srv.URL, "c1", strings.TrimSpace(long))
				post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u7", "parentMessageId": kept["parentId"],
					"messages": []any{userMsg("message 1"), replyMsg("the first reply"), userMsg("message 3"), replyMsg("Done."), userMsg(long)}})
			}
			pastRequests(t, m)
			got := theirs(t, srv.URL, "c1")
			n := 0
			for _, s := range got {
				if strings.HasPrefix(s, strings.TrimSpace(long)) {
					n++
				}
			}
			want := map[string]int{"page went": 1, "page sent it": 1, "page sent it late": 1, "retried": 1, "taken back": 0, "stopped": 0}[tc]
			if n != want {
				t.Fatalf("the long message stands %d times, want %d: %q", n, want, short(got))
			}
			if (tc == "page sent it" || tc == "page sent it late") && got[len(got)-2] != strings.TrimSpace(long) {
				t.Errorf("the page's copy is not the one that stands: %q", short(got))
			}
			if tc == "retried" && got[len(got)-1] != strings.TrimSpace(long) {
				t.Errorf("the page's copy is not the one that stands: %q", short(got))
			}
			if tc == "page went" {
				last := got[len(got)-1]
				if !strings.HasPrefix(last, strings.TrimSpace(long)+" [error: "+conversations.NotSentNote+"]") {
					t.Errorf("not kept whole as not sent, last: %.80q ... %.200q", last, last[max(0, len(last)-200):])
				}
				if c := m.Conv.Get("c1"); c.Messages[len(c.Messages)-1].Text() != strings.TrimSpace(long) || !c.Messages[len(c.Messages)-1].Unsent {
					t.Errorf("not kept whole as not sent at the chat's end")
				}
			}
		})
	}
}

// short is each message's first and last words, for a failure's message.
func short(l []string) []string {
	out := make([]string, len(l))
	for i, s := range l {
		if len(s) > 120 {
			s = s[:40] + " ... " + s[len(s)-80:]
		}
		out[i] = s
	}
	return out
}

// A refused steer whose next send goes to piko, gone from this computer:
// it stands once, as piko's refusal says, with Install, whether the page
// sent it at once or the chat had kept it as not sent and its Retry went;
// never as not sent and refused both.
func TestARefusedSteerSentToPikoGoneStandsOnceAsPikosRefusal(t *testing.T) {
	long := "LONG " + strings.Repeat("x ", 60000) + "END"
	for _, tc := range []string{"sent at once", "kept, then Retry"} {
		t.Run(tc, func(t *testing.T) {
			dir := t.TempDir()
			m, base, gw := pwModuleOn(t, http.NotFoundHandler(), map[string]string{
				"PW_CODE_SOCKET": dir + "/none.sock", "PW_CLI": dir + "/pw", "CHAT_MODEL_WINDOWS": `{"test-model":30000}`,
			})
			m.pw.mu.Lock()
			m.pw.queueGrace = 50 * time.Millisecond
			m.pw.mu.Unlock()
			gw.load([]reply{text("the first reply"), text("Done.")})
			studio := map[string]any{"model": "test-model", "conversationId": "c1", "engine": engineStudio}
			with := func(extra map[string]any) map[string]any {
				b := map[string]any{}
				for k, v := range studio {
					b[k] = v
				}
				for k, v := range extra {
					b[k] = v
				}
				return b
			}
			post(t, base, with(map[string]any{"userMessageId": "u1", "messages": []any{userMsg("message 1")}}))
			first := lastReplyID(t, m, "c1")
			end := m.Conv.BeginAnswer("c1")
			if code, out, _ := send(t, http.MethodPost, base+"/api/chat/steer", `{"conversationId":"c1","id":"q1","text":"`+long+`"}`); code != 200 || out["queued"] != true {
				t.Fatalf("steer: %d %v", code, out)
			}
			if sse := post(t, base, with(map[string]any{"userMessageId": "u3", "parentMessageId": first,
				"messages": []any{userMsg("message 1"), replyMsg("the first reply"), userMsg("message 3")}})); !strings.Contains(sse, "event: steer_refused") {
				t.Fatalf("not refused: %.300s", sse)
			}
			end()
			reply := lastReplyID(t, m, "c1")
			history := []any{userMsg("message 1"), replyMsg("the first reply"), userMsg("message 3"), replyMsg("Done."), userMsg(long)}
			toPiko := map[string]any{"engine": enginePWCode, "messages": history}
			if tc == "kept, then Retry" {
				kept := keptNotSent(t, base, "c1", strings.TrimSpace(long))
				if kept["install"] != nil {
					t.Fatalf("kept, it has install")
				}
				toPiko["parentMessageId"] = kept["parentId"]
			} else {
				toPiko["parentMessageId"] = reply
			}
			toPiko["userMessageId"] = "u7"
			if sse := post(t, base, with(toPiko)); !strings.Contains(sse, `"pikoGone":true`) || !strings.Contains(sse, `"install":true`) {
				t.Fatalf("piko did not refuse it: %.300s", sse)
			}
			pastRequests(t, m)
			n := 0
			for _, mm := range reloaded(t, base, "c1") {
				if mm["content"] != strings.TrimSpace(long) {
					if mm["install"] != nil {
						t.Errorf("%.40q has install", mm["content"])
					}
					continue
				}
				n++
				if mm["error"] != pwcode.PikoGone || mm["install"] != true {
					t.Errorf("it reads %q, install %v; want piko's refusal with install", mm["error"], mm["install"])
				}
			}
			if n != 1 {
				t.Errorf("it stands %d times", n)
			}
		})
	}
}

// keptNotSent waits until the chat reads back a message with these words
// kept as not sent, and answers it as the page reads it; it fails after
// 10 s.
func keptNotSent(t *testing.T, base, conv, text string) map[string]any {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); ; {
		for _, mm := range reloaded(t, base, conv) {
			if mm["content"] == text && mm["error"] == conversations.NotSentNote {
				return mm
			}
		}
		if time.Now().After(end) {
			t.Fatalf("the chat did not keep it as not sent: %q", short(theirs(t, base, conv)))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// pastRequests waits for the Studio's work past its requests to end, the
// queue's timer among it (keepSteers); it fails after 10 s.
func pastRequests(t *testing.T, m *Module) {
	t.Helper()
	done := make(chan struct{})
	go func() { m.pw.bg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the work past the requests did not end")
	}
}
