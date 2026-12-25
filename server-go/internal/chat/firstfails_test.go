//go:build !windows

package chat

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
)

// failingFirst is a new piko chat whose first message ("alpha one", u1)
// fails before piko has a session: the daemon refuses to make one. While
// the request runs (held until hold is closed, where hold is given), during
// is called: the page's post of a message the person sent meanwhile.
func failingFirst(t *testing.T, hold chan struct{}, during func(m *Module, base, conv string)) (*Module, string, string, *fakePW) {
	t.Helper()
	f := &fakePW{script: helloTurn}
	f.routes = map[string]http.HandlerFunc{"POST /v1/sessions": func(w http.ResponseWriter, r *http.Request) {
		if hold != nil {
			<-hold
		}
		http.Error(w, `{"error":"no daemon"}`, http.StatusBadGateway)
	}}
	m, base := pwModule(t, f, nil)
	m.pw.mu.Lock()
	m.pw.queueGrace = 50 * time.Millisecond
	m.pw.mu.Unlock()
	c := m.Conv.Create(nil, "")
	done := make(chan string)
	go func() {
		done <- post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1",
			"messages": []any{map[string]any{"role": "user", "content": "alpha one"}}})
	}()
	if hold != nil {
		for i := 0; i < 200 && !m.Conv.Answering(c.ID); i++ {
			time.Sleep(10 * time.Millisecond)
		}
		during(m, base, c.ID)
		close(hold)
	}
	if sse := <-done; !strings.Contains(sse, "event: error") {
		t.Fatalf("the first message did not fail: %s", sse)
	}
	if hold == nil {
		during(m, base, c.ID)
	}
	if got := m.Conv.Get(c.ID); got.PWCode != nil && got.PWCode.Session != "" || !unsent(m, c.ID, "u1") {
		t.Fatalf("not a first message that failed before piko had a session: %+v", got)
	}
	f.mu.Lock()
	f.routes = nil
	f.mu.Unlock()
	return m, base, c.ID, f
}

// steerPost is the page's post of a message sent while a reply runs.
func steerPost(t *testing.T, base, conv, id, text string) map[string]any {
	t.Helper()
	code, out, _ := send(t, http.MethodPost, base+"/api/chat/steer", `{"conversationId":"`+conv+`","id":"`+id+`","text":"`+text+`"}`)
	if code != 200 {
		t.Fatalf("steer: %d %v", code, out)
	}
	return out
}

// keepPost is the page's word that the reply a held message waited for
// failed: the chat keeps it as not sent, after the message that failed.
func keepPost(t *testing.T, base, conv, id, text, after string, attached ...string) map[string]any {
	t.Helper()
	body := map[string]any{"conversationId": conv, "id": id, "text": text, "unsent": true, "after": after}
	if len(attached) > 0 {
		body["attachmentIds"] = attached
	}
	b, _ := json.Marshal(body)
	code, out, _ := send(t, http.MethodPost, base+"/api/chat/steer", string(b))
	if code != 200 {
		t.Fatalf("keep: %d %v", code, out)
	}
	return out
}

// heldCards checks that the chat holds alpha, failed, and then each held
// message once, in order, each not sent, and that a page that opens it
// reads each with its Retry, in the words of a message not sent.
func heldCards(t *testing.T, m *Module, base, conv string, held ...string) {
	t.Helper()
	settle(m)
	want := []string{"user:alpha one*"}
	for _, h := range held {
		want = append(want, "user:"+h+"*")
	}
	if got := order(m, conv); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("the chat: %v, want %v", got, want)
	}
	if m.Conv.HasPikoSteers(conv) {
		t.Errorf("still on the list: %+v", m.Conv.PikoSteers(conv))
	}
	for _, mm := range reloaded(t, base, conv) {
		if mm["role"] == "user" && mm["error"] != conversations.NotSentNote {
			t.Errorf("%q reads %q", mm["content"], mm["error"])
		}
	}
}

// The page's post of the message sent during the first reply came after
// the reply's request ended, as a browser that holds it does: the chat's
// queue refused it. The page's word that the reply failed keeps it, once,
// however often it comes.
func TestAMessageWhosePostCameAfterTheFirstFailedIsKeptAsNotSent(t *testing.T) {
	m, base, conv, _ := failingFirst(t, nil, func(m *Module, base, conv string) {
		if out := steerPost(t, base, conv, "q1", "bravo two"); out["queued"] != false {
			t.Fatalf("a post after the reply was taken: %v", out)
		}
	})
	if out := keepPost(t, base, conv, "q1", "bravo two", "u1"); out["kept"] != true {
		t.Fatalf("not kept: %v", out)
	}
	keepPost(t, base, conv, "q1", "bravo two", "u1")
	heldCards(t, m, base, conv, "bravo two")
}

// The post came while the reply ran: the chat's queue took it, and the
// request kept it as it ended. Whether the page's word that the reply
// failed comes before the Studio settles it or after, the chat has one
// card.
func TestAMessageWhosePostCameBeforeTheFirstFailedHasOneCard(t *testing.T) {
	for _, settledFirst := range []bool{false, true} {
		name := "the page's word first"
		if settledFirst {
			name = "settled first"
		}
		t.Run(name, func(t *testing.T) {
			m, base, conv, _ := failingFirst(t, make(chan struct{}), func(m *Module, base, conv string) {
				if out := steerPost(t, base, conv, "q1", "bravo two"); out["queued"] != true {
					t.Fatalf("the chat's queue did not take it: %v", out)
				}
			})
			if settledFirst {
				time.Sleep(100 * time.Millisecond)
				settle(m)
				if n := cards(m, conv, "bravo two"); n != 1 {
					t.Fatalf("settled: %d cards (%v)", n, order(m, conv))
				}
			}
			keepPost(t, base, conv, "q1", "bravo two", "u1")
			time.Sleep(100 * time.Millisecond)
			heldCards(t, m, base, conv, "bravo two")
		})
	}
}

// Three held, the second with a file: each kept, in order, the file with
// its message, so its Retry sends it.
func TestSeveralHeldMessagesAreKeptInOrderWithTheirFiles(t *testing.T) {
	m, base, conv, _ := failingFirst(t, nil, func(*Module, string, string) {})
	keepPost(t, base, conv, "q1", "bravo two", "u1")
	keepPost(t, base, conv, "q2", "charlie three", "u1", "dXBsb2Fkcy9jaGF0L25vdGVzLnR4dA")
	keepPost(t, base, conv, "q3", "delta four", "u1")
	heldCards(t, m, base, conv, "bravo two", "charlie three", "delta four")
	for _, mm := range m.Conv.Get(conv).Messages {
		if mm.Text() != "charlie three" {
			continue
		}
		var files []map[string]any
		if json.Unmarshal(mm.Attachments, &files); len(files) != 1 || files[0]["id"] != "dXBsb2Fkcy9jaGF0L25vdGVzLnR4dA" {
			t.Errorf("its files: %s", mm.Attachments)
		}
	}
}

// Retry on the first message, as the page sends it with the held one kept
// after it: the first goes at the end of the chat, piko gets it once and
// the held one not at all; the held one stays one card, not sent, until
// its own Retry, which piko gets once.
func TestRetryOnTheFirstLeavesTheHeldOneToItsOwnRetry(t *testing.T) {
	m, base, conv, f := failingFirst(t, nil, func(*Module, string, string) {})
	keepPost(t, base, conv, "q1", "bravo two", "u1")
	settle(m)
	bravo := ""
	for _, mm := range m.Conv.Get(conv).Messages {
		if mm.Text() == "bravo two" {
			bravo = mm.ID
		}
	}
	history := []any{map[string]any{"role": "user", "content": "alpha one", "history_id": "u1"}, map[string]any{"role": "user", "content": "bravo two", "history_id": bravo}}
	post(t, base, map[string]any{"conversationId": conv, "userMessageId": "u1r", "parentMessageId": bravo,
		"messages": append(history[:2:2], map[string]any{"role": "user", "content": "alpha one"})})
	settle(m)
	f.mu.Lock()
	sent := append([]string(nil), f.messages...)
	f.mu.Unlock()
	if len(sent) != 1 || sent[0] != "alpha one" {
		t.Fatalf("piko got %q", sent)
	}
	if n := cards(m, conv, "bravo two"); n != 1 {
		t.Fatalf("bravo's cards: %d (%v)", n, order(m, conv))
	}
	// bravo's Retry: at the end of the chat, after alpha's reply.
	reply := lastReplyID(t, m, conv)
	post(t, base, map[string]any{"conversationId": conv, "userMessageId": "u2r", "parentMessageId": reply,
		"messages": append(history[:2:2], map[string]any{"role": "assistant", "content": "Hello"}, map[string]any{"role": "user", "content": "bravo two"})})
	settle(m)
	f.mu.Lock()
	sent = append([]string(nil), f.messages...)
	f.mu.Unlock()
	if len(sent) != 2 || sent[1] != "bravo two" {
		t.Fatalf("piko got %q", sent)
	}
	if n := cards(m, conv, "bravo two"); n != 0 {
		t.Fatalf("bravo's cards after its Retry: %d (%v)", n, order(m, conv))
	}
}

// The page's word comes only for a reply that failed; one for a message
// that did not fail (a reply that went, or a message the chat does not
// have) keeps nothing, and the page sends it as it does now.
func TestNoHeldMessageIsKeptAfterAReplyThatWent(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "alpha one"}}})
	if out := steerPost(t, base, c.ID, "q1", "bravo two"); out["queued"] != false {
		t.Fatalf("a late post was taken: %v", out)
	}
	for _, after := range []string{"u1", "nosuch", ""} {
		if out := keepPost(t, base, c.ID, "q1", "bravo two", after); out["kept"] != false {
			t.Errorf("after %q: kept %v", after, out)
		}
	}
	settle(m)
	if got := order(m, c.ID); strings.Contains(strings.Join(got, "|"), "bravo") {
		t.Fatalf("the chat: %v", got)
	}
}

// A chat the Studio answers: its reply failed with nothing said, and the
// message held behind it is kept the same way.
func TestAMessageHeldBehindAStudioReplyThatFailedIsKept(t *testing.T) {
	m, base := pwModule(t, &fakePW{}, nil)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	conv := m.Conv.CreateWith(nil, "", []conversations.Message{{ID: "u1", Role: "user", Content: sp("alpha one"), Timestamp: now, Unsent: true, UnsentIn: "u1"}}, nil).ID
	if out := keepPost(t, base, conv, "q1", "bravo two", "u1"); out["kept"] != true {
		t.Fatalf("not kept: %v", out)
	}
	heldCards(t, m, base, conv, "bravo two")
}

// piko was refused before the turn was kept (the Studio asked pw to start
// its daemon, and it failed): the chat has nothing of the first message.
// The page's word for the held message brings the failed one's words,
// which keep it first, both not sent, each with its Retry.
func TestAHeldMessageKeepsTheFailedFirstTheChatDoesNotHave(t *testing.T) {
	cli, _ := brokenPW(t)
	f := &fakePW{script: helloTurn}
	sock := pwcodetest.Socket(t, f)
	m, base, _ := pwModuleGW(t, f, map[string]string{"PW_CODE_SOCKET": sock, "PW_CLI": cli})
	os.Remove(sock)
	c := m.Conv.Create(nil, "")
	if sse := post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "newChatEngine": enginePWCode, "messages": []any{map[string]any{"role": "user", "content": "alpha one"}}}); !strings.Contains(sse, "event: error") || strings.Contains(sse, "fallback") {
		t.Fatalf("the first message did not fail: %s", sse)
	}
	if n := len(m.Conv.Get(c.ID).Messages); n != 0 {
		t.Fatalf("the chat has %d messages", n)
	}
	b, _ := json.Marshal(map[string]any{"conversationId": c.ID, "id": "q1", "text": "bravo two", "unsent": true, "after": "u1", "afterText": "alpha one"})
	if code, out, _ := send(t, http.MethodPost, base+"/api/chat/steer", string(b)); code != 200 || out["kept"] != true {
		t.Fatalf("keep: %d %v", code, out)
	}
	send(t, http.MethodPost, base+"/api/chat/steer", string(b))
	heldCards(t, m, base, c.ID, "bravo two")
	if got := m.Conv.Get(c.ID).Messages; got[0].ID != "u1" || got[1].ParentID == nil || *got[1].ParentID != "u1" {
		t.Errorf("the chat: %+v", got)
	}
}

// heldLen is the length of the words of the chat's user message that
// begins with prefix, and how many such messages it has.
func heldLen(m *Module, conv, prefix string) (n, count int) {
	for _, mm := range m.Conv.Get(conv).Messages {
		if mm.Role == "user" && strings.HasPrefix(mm.Text(), prefix) {
			n, count = len(mm.Text()), count+1
		}
	}
	return
}

// A long held message is kept whole, whichever way it came: the page's
// queue leaves it once it is kept.
func TestALongHeldMessageIsKeptWhole(t *testing.T) {
	long := "bravo " + strings.Repeat("x", 6000)
	t.Run("page's word only", func(t *testing.T) {
		m, base, conv, _ := failingFirst(t, nil, func(*Module, string, string) {})
		keepPost(t, base, conv, "q1", long, "u1")
		if n, c := heldLen(m, conv, "bravo "); n != len(long) || c != 1 {
			t.Errorf("sent %d characters, the chat kept %d (%d copies)", len(long), n, c)
		}
	})
	t.Run("taken by the chat's queue first", func(t *testing.T) {
		m, base, conv, _ := failingFirst(t, make(chan struct{}), func(m *Module, base, conv string) { steerPost(t, base, conv, "q1", long) })
		time.Sleep(200 * time.Millisecond)
		settle(m)
		keepPost(t, base, conv, "q1", long, "u1")
		settle(m)
		if n, c := heldLen(m, conv, "bravo "); n != len(long) || c != 1 {
			t.Errorf("sent %d characters, the chat kept %d (%d copies)", len(long), n, c)
		}
	})
}

// A failed first message the chat does not have is kept whole, with its
// files, so that its Retry sends what the person sent.
func TestAFailedFirstTheChatDoesNotHaveIsKeptWholeWithItsFiles(t *testing.T) {
	long := "alpha " + strings.Repeat("y", 6000)
	const file = "dXBsb2Fkcy9jaGF0L25vdGVzLnR4dA"
	cli, _ := brokenPW(t)
	f := &fakePW{script: helloTurn}
	sock := pwcodetest.Socket(t, f)
	m, base, _ := pwModuleGW(t, f, map[string]string{"PW_CODE_SOCKET": sock, "PW_CLI": cli})
	os.Remove(sock)
	c := m.Conv.Create(nil, "")
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "newChatEngine": enginePWCode, "messages": []any{map[string]any{"role": "user", "content": long}}})
	if n := len(m.Conv.Get(c.ID).Messages); n != 0 {
		t.Fatalf("the chat has %d messages", n)
	}
	b, _ := json.Marshal(map[string]any{"conversationId": c.ID, "id": "q1", "text": "bravo two", "unsent": true, "after": "u1", "afterText": long, "afterAttachmentIds": []string{file}})
	if code, out, _ := send(t, http.MethodPost, base+"/api/chat/steer", string(b)); code != 200 || out["kept"] != true {
		t.Fatalf("keep: %d %v", code, out)
	}
	if n, k := heldLen(m, c.ID, "alpha "); n != len(long) || k != 1 {
		t.Errorf("sent %d characters, the chat kept %d (%d copies)", len(long), n, k)
	}
	// What the page reads again, and its Retry sends.
	_, out, _ := send(t, http.MethodGet, base+"/api/chat/conversations/"+c.ID, "")
	msgs, _ := out["messages"].([]any)
	if len(msgs) == 0 {
		t.Fatalf("the chat: %v", out)
	}
	first, _ := msgs[0].(map[string]any)
	files, _ := first["attachments"].([]any)
	if first["id"] != "u1" || len(files) != 1 || files[0].(map[string]any)["id"] != file {
		t.Errorf("the failed message as the page reads it: %v", first)
	}
}

// A held message the person dismissed stays away: a late word from the
// page and the queue's settling do not bring it back.
func TestADismissedHeldMessageStaysAway(t *testing.T) {
	m, base, conv, _ := failingFirst(t, nil, func(*Module, string, string) {})
	keepPost(t, base, conv, "q1", "bravo two", "u1")
	id := ""
	for _, mm := range m.Conv.Get(conv).Messages {
		if mm.Text() == "bravo two" {
			id = mm.ID
		}
	}
	m.Conv.DismissUnsent(conv, id)
	keepPost(t, base, conv, "q1", "bravo two", "u1")
	settle(m)
	n := 0
	for _, mm := range m.Conv.Get(conv).Messages {
		if mm.Text() == "bravo two" {
			n++
			if !mm.Dismissed {
				t.Error("back after Dismiss")
			}
		}
	}
	if n != 1 {
		t.Errorf("%d copies", n)
	}
}

// A held message and a failed one keep all their files, 20 here, as a
// message sent the usual way does.
func TestHeldAndFailedMessagesKeepAllTheirFiles(t *testing.T) {
	var files []string
	for i := 0; i < 20; i++ {
		files = append(files, encodeAttachID(attachDir+"/f"+strings.Repeat("x", i)+".txt"))
	}
	count := func(m *Module, conv, id string) int {
		for _, mm := range m.Conv.Get(conv).Messages {
			if mm.ID == id {
				var got []map[string]any
				json.Unmarshal(mm.Attachments, &got)
				return len(got)
			}
		}
		return -1
	}
	cli, _ := brokenPW(t)
	f := &fakePW{script: helloTurn}
	sock := pwcodetest.Socket(t, f)
	m, base, _ := pwModuleGW(t, f, map[string]string{"PW_CODE_SOCKET": sock, "PW_CLI": cli})
	os.Remove(sock)
	c := m.Conv.Create(nil, "")
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "newChatEngine": enginePWCode, "messages": []any{map[string]any{"role": "user", "content": "alpha one"}}})
	b, _ := json.Marshal(map[string]any{"conversationId": c.ID, "id": "q1", "text": "bravo two", "unsent": true, "after": "u1", "afterText": "alpha one", "afterAttachmentIds": files, "attachmentIds": files})
	if code, out, _ := send(t, http.MethodPost, base+"/api/chat/steer", string(b)); code != 200 || out["kept"] != true {
		t.Fatalf("keep: %d %v", code, out)
	}
	held := ""
	for _, mm := range m.Conv.Get(c.ID).Messages {
		if mm.Text() == "bravo two" {
			held = mm.ID
		}
	}
	if n := count(m, c.ID, "u1"); n != 20 {
		t.Errorf("the failed message kept %d of 20 files", n)
	}
	if n := count(m, c.ID, held); n != 20 {
		t.Errorf("the held message kept %d of 20 files", n)
	}
}
