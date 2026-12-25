package chat

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// lostChat is a chat on session s1 whose last turn began with "alpha"
// (piko's id msg-a) and whose reply is reply (nil for none), after an
// earlier turn "first" (msg-f) that piko answered.
func lostChat(m *Module, reply *conversations.Message, link time.Time, sent time.Time) string {
	return lostChatIDs(m, reply, link, sent, true)
}

// lostChatIDs is lostChat, without piko's ids where ids is false (a chat
// kept before them).
func lostChatIDs(m *Module, reply *conversations.Message, link time.Time, sent time.Time, ids bool) string {
	piko := "piko · m1"
	at := func(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
	msgs := []conversations.Message{
		{ID: "u1", Role: "user", Content: sp("first"), Timestamp: at(sent.Add(-time.Minute)), PikoMessage: "msg-f"},
		{ID: "a1", Role: "assistant", Content: sp("an answer"), ParentID: sp("u1"), Model: &piko, HasModel: true, Timestamp: at(sent)},
		{ID: "u2", Role: "user", Content: sp("alpha"), ParentID: sp("a1"), Timestamp: at(sent), PikoMessage: "msg-a"},
	}
	if !ids {
		for i := range msgs {
			msgs[i].PikoMessage = ""
		}
	}
	if reply != nil {
		r := *reply
		r.ParentID = sp("u2")
		msgs = append(msgs, r)
	}
	return m.Conv.CreateWith(nil, "", msgs, &conversations.PWCodeLink{Site: "local", Session: "s1", Model: "m1", CreatedAt: at(link)}).ID
}

func unfinishedReply() *conversations.Message {
	piko := "piko · m1"
	return &conversations.Message{ID: "a2", Role: "assistant", Content: sp(PikoUnfinished + "the session's events ended before the reply did"), Model: &piko, HasModel: true}
}

func unsentNow(m *Module, conv, id string) bool {
	for _, mm := range m.Conv.Get(conv).Messages {
		if mm.ID == id {
			return mm.Unsent
		}
	}
	return false
}

func userItem(id, text string) map[string]any {
	return map[string]any{"kind": "user", "text": text, "messageId": id, "replyId": id}
}

func lostItemText(to, text string) map[string]any {
	return map[string]any{"kind": "assistant", "text": text, "replyId": to}
}

func turnEnd(to string) map[string]any {
	return map[string]any{"kind": "turn_end", "turnEnd": map[string]any{"durationMs": 16}, "replyId": to}
}

func stopMark(to string) map[string]any {
	return map[string]any{"kind": "assistant", "text": "[Request interrupted by the user.]", "turnId": "tn-1", "replyId": to}
}

func errorItem(to string) map[string]any {
	return map[string]any{"kind": "error", "text": "model endpoint answered 500", "turnId": "tn-2", "replyId": to}
}

// piko keeps a message only once its model has taken it: a turn its daemon
// ended before that (or a restart of the computer) is not in the session,
// and the view showed nothing of it. Its message is kept as not sent, as
// the session's view reads the session, so the view's Not sent card shows
// it; where piko kept the message, or the turn finished, or another
// answered it, nothing changes.
func TestATurnPikoKeptNothingOfIsKeptAsNotSent(t *testing.T) {
	now := time.Now()
	idle := func(history ...any) map[string]any {
		return map[string]any{"status": "idle", "history": history}
	}
	answered := func(model, text string) *conversations.Message {
		return &conversations.Message{ID: "a2", Role: "assistant", Content: sp(text), Model: &model, HasModel: true}
	}
	// What 8.6.0 keeps of the earlier turn, answered, and after it.
	first := []any{userItem("msg-f", "first"), lostItemText("msg-f", "an answer"), turnEnd("msg-f")}
	and := func(more ...any) []any { return append(append([]any{}, first...), more...) }
	part := func(history []any) map[string]any {
		return map[string]any{"status": "idle", "historyStart": 40, "history": history}
	}
	for _, c := range []struct {
		name   string
		reply  *conversations.Message
		link   time.Time
		detail map[string]any
		lost   bool
	}{
		{"nothing kept, the turn unfinished", unfinishedReply(), now, idle(first...), true},
		{"nothing kept, no reply saved", nil, now, idle(first...), true},
		{"the earlier turn ended by a stop", unfinishedReply(), now, idle(userItem("msg-f", "first"), lostItemText("msg-f", "an ans"), stopMark("msg-f")), true},
		{"the earlier turn ended by an error, then its end", unfinishedReply(), now, idle(and(errorItem("msg-f"))...), true},
		{"piko kept the message", unfinishedReply(), now, idle(and(userItem("msg-a", "alpha"))...), false},
		{"piko kept an error of the turn, without the message", unfinishedReply(), now, idle(and(errorItem("msg-a"))...), false},
		{"the earlier turn without its end", unfinishedReply(), now, idle(userItem("msg-f", "first"), lostItemText("msg-f", "an ans")), false},
		{"a compaction after the earlier turn", unfinishedReply(), now, idle(and(map[string]any{"kind": "compaction", "text": "summary"})...), false},
		{"a message after the earlier turn the chat does not have", unfinishedReply(), now, idle(and(userItem("msg-z", "typed in piko"), lostItemText("msg-z", "ok"), turnEnd("msg-z"))...), false},
		{"nothing at all in the session (cleared)", unfinishedReply(), now, idle(), false},
		{"the turn finished", answered("piko · m1", "done"), now, idle(first...), false},
		{"the Studio's assistant answered it", answered("gpt-x", PikoUnfinished+"x"), now, idle(first...), false},
		{"piko runs a turn", unfinishedReply(), now, map[string]any{"status": "running", "history": first}, false},
		{"a part of the history that does not reach the turn", unfinishedReply(), now, part([]any{userItem("msg-z", "later")}), false},
		{"a part of the history that reaches the earlier turn", unfinishedReply(), now, part(first), true},
		{"sent before the session", unfinishedReply(), now.Add(2 * lostFrom), idle(first...), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fakePW{detail: c.detail}
			m, base := pwModule(t, f, nil)
			conv := lostChat(m, c.reply, c.link, now)
			if code, _, _ := send(t, http.MethodGet, base+"/api/code/machines/"+directMachine+"/sessions/s1", ""); code != 200 {
				t.Fatalf("the view's read: %d", code)
			}
			if got := unsentNow(m, conv, "u2"); got != c.lost {
				t.Fatalf("kept as not sent: %v, want %v", got, c.lost)
			}
			if unsentNow(m, conv, "u1") {
				t.Fatal("the earlier turn was marked")
			}
		})
	}
}

// A chat kept before piko's ids, and one whose turn the Studio still
// follows, are left as they are.
func TestATurnWithoutPikosIdOrStillFollowedIsLeft(t *testing.T) {
	now := time.Now()
	lived := []any{userItem("msg-f", "first"), lostItemText("msg-f", "an answer"), turnEnd("msg-f")}
	f := &fakePW{detail: map[string]any{"status": "idle", "history": lived}}
	m, base := pwModule(t, f, nil)
	conv := lostChatIDs(m, unfinishedReply(), now, now, false)
	send(t, http.MethodGet, base+"/api/code/machines/"+directMachine+"/sessions/s1", "")
	if unsentNow(m, conv, "u2") {
		t.Fatal("a chat without piko's ids was marked")
	}
	m2, base2 := pwModule(t, &fakePW{detail: map[string]any{"status": "idle", "history": lived}}, nil)
	conv2 := lostChat(m2, nil, now, now)
	m2.pw.mu.Lock()
	m2.pw.turns = map[string][]*pwTurn{conv2: {{}}}
	m2.pw.mu.Unlock()
	send(t, http.MethodGet, base2+"/api/code/machines/"+directMachine+"/sessions/s1", "")
	if unsentNow(m2, conv2, "u2") {
		t.Fatal("a turn the Studio still follows was marked")
	}
}

// The page opens a chat by its transcript, which a daemon that streams
// answers as it comes (codeStream): the session is read there too, before
// the transcript goes, so the record the page reads after it has the mark.
// A turn piko kept is read for once, not at each opening.
func TestATurnPikoKeptNothingOfIsMarkedOnTheStreamedTranscript(t *testing.T) {
	now := time.Now()
	lived := []any{userItem("msg-f", "first"), lostItemText("msg-f", "an answer"), turnEnd("msg-f")}
	streamed := map[string]http.HandlerFunc{"GET /v1/sessions/s1/transcript": serveAs("application/json", `{"tail":{"id":"s1"},"older":[]}`)}
	reads := func(f *fakePW) int {
		_, paths := f.took()
		n := 0
		for _, p := range paths {
			if p == "GET /v1/sessions/s1" {
				n++
			}
		}
		return n
	}
	open := func(base string) {
		t.Helper()
		res := getRaw(t, base+"/api/code/machines/"+directMachine+"/sessions/s1/transcript?tail=20", "identity")
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 200 || string(b) != `{"tail":{"id":"s1"},"older":[]}` {
			t.Fatalf("the transcript: %d %q", res.StatusCode, b)
		}
	}

	f := &fakePW{detail: map[string]any{"status": "idle", "history": lived}, routes: streamed}
	m, base := pwModule(t, f, nil)
	conv := lostChat(m, unfinishedReply(), now, now)
	open(base)
	if !unsentNow(m, conv, "u2") {
		t.Fatal("the lost turn was not marked on the streamed transcript")
	}
	settle(m)
	before := reads(f)
	open(base)
	if reads(f) != before {
		t.Fatalf("a turn already marked had the session read again: %d then %d", before, reads(f))
	}

	kept := append(append([]any{}, lived...), userItem("msg-a", "alpha"), stopMark("msg-a"))
	f2 := &fakePW{detail: map[string]any{"status": "idle", "history": kept}, routes: streamed}
	m2, base2 := pwModule(t, f2, nil)
	conv2 := lostChat(m2, unfinishedReply(), now, now)
	open(base2)
	settle(m2)
	first := reads(f2)
	open(base2)
	open(base2)
	settle(m2)
	if unsentNow(m2, conv2, "u2") {
		t.Fatal("a turn piko kept was marked")
	}
	// One read to fill the chat (fillOnTranscript, once a minute), one to
	// settle its last turn.
	if first != 2 || reads(f2) != first {
		t.Fatalf("the session of a turn piko kept was read %d times on the first opening, %d in all", first, reads(f2))
	}

	f3 := &fakePW{detail: map[string]any{"status": "idle", "history": lived}, routes: streamed}
	m3, base3 := pwModule(t, f3, nil)
	piko := "piko · m1"
	lostChat(m3, &conversations.Message{ID: "a2", Role: "assistant", Content: sp("done"), Model: &piko, HasModel: true}, now, now)
	open(base3)
	settle(m3)
	if reads(f3) != 1 {
		t.Fatalf("a chat whose last turn finished had its session read %d times, past the one to fill it", reads(f3))
	}
}

// A message sent after the read of the session began is not in what it
// read: it is never marked from that read.
func TestAMessageSentAfterTheReadBeganIsLeft(t *testing.T) {
	now := time.Now()
	lived := []any{userItem("msg-f", "first"), lostItemText("msg-f", "an answer"), turnEnd("msg-f")}
	b, _ := json.Marshal(map[string]any{"status": "idle", "history": lived})
	d, err := jsonv.Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	m, _ := pwModule(t, &fakePW{}, nil)
	conv := lostChat(m, nil, now, now)
	m.settleLost(conv, d, now.Add(-time.Second))
	if unsentNow(m, conv, "u2") {
		t.Fatal("a message sent after the read began was marked")
	}
	m.settleLost(conv, d, now.Add(time.Second))
	if !unsentNow(m, conv, "u2") {
		t.Fatal("a message sent before the read began was not marked")
	}
}

// run is a chat on session s1 of the person's messages as given (id, piko's
// id, unsent), each with the reply given ("" for none), in order, sent a
// second apart until now.
type chatTurn struct {
	id, piko string
	unsent   bool
	reply    string
}

func runChat(m *Module, turns ...chatTurn) string {
	piko := "piko · m1"
	now := time.Now()
	at := func(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
	var msgs []conversations.Message
	for k, u := range turns {
		when := at(now.Add(time.Duration(k-len(turns)) * time.Second))
		msgs = append(msgs, conversations.Message{ID: u.id, Role: "user", Content: sp(u.id + " words"), Timestamp: when, PikoMessage: u.piko, Unsent: u.unsent})
		if u.reply != "" {
			msgs = append(msgs, conversations.Message{ID: "r-" + u.id, Role: "assistant", Content: sp(u.reply), ParentID: sp(u.id), Model: &piko, HasModel: true, Timestamp: when})
		}
	}
	return m.Conv.CreateWith(nil, "", msgs, &conversations.PWCodeLink{Site: "local", Session: "s1", Model: "m1", CreatedAt: at(now.Add(-time.Hour))}).ID
}

// Two turns in a row that did not finish (the model's endpoint down and
// the person trying again, or piko's daemon ending twice): each piko kept
// nothing of is marked, back to the last turn piko kept.
func TestTwoUnfinishedTurnsInARowAreBothKeptAsNotSent(t *testing.T) {
	failed := PikoUnfinished + "the model failed"
	firstTurn := []any{userItem("msg-f", "first"), lostItemText("msg-f", "an answer"), turnEnd("msg-f")}
	for _, c := range []struct {
		name    string
		turns   []chatTurn
		history []any
		unsent  map[string]bool
	}{
		{"down twice from the first message",
			[]chatTurn{{"u1", "msg-a", false, failed}, {"u2", "msg-b", false, failed}},
			[]any{}, map[string]bool{"u1": true, "u2": true}},
		{"a finished turn, then two failures",
			[]chatTurn{{"u0", "msg-f", false, "an answer"}, {"u1", "msg-a", false, failed}, {"u2", "msg-b", false, ""}},
			firstTurn, map[string]bool{"u1": true, "u2": true}},
		{"the first of the two marked before, the second failed since",
			[]chatTurn{{"u0", "msg-f", false, "an answer"}, {"u1", "msg-a", true, failed}, {"u2", "msg-b", false, failed}},
			firstTurn, map[string]bool{"u1": true, "u2": true}},
		{"the first of two in the history",
			[]chatTurn{{"u0", "msg-f", false, "an answer"}, {"u1", "msg-a", false, failed}, {"u2", "msg-b", false, failed}},
			append(append([]any{}, firstTurn...), userItem("msg-a", "alpha"), stopMark("msg-a")), map[string]bool{"u2": true}},
		{"the first of two in the history, its turn not ended",
			[]chatTurn{{"u0", "msg-f", false, "an answer"}, {"u1", "msg-a", false, failed}, {"u2", "msg-b", false, failed}},
			append(append([]any{}, firstTurn...), userItem("msg-a", "alpha")), map[string]bool{}},
		{"the second of two in the history",
			[]chatTurn{{"u0", "msg-f", false, "an answer"}, {"u1", "msg-a", false, failed}, {"u2", "msg-b", false, failed}},
			append(append([]any{}, firstTurn...), userItem("msg-b", "bravo"), stopMark("msg-b")), map[string]bool{}},
		{"a turn stopped before piko's first word between, piko lacks it",
			[]chatTurn{{"u0", "msg-f", false, "an answer"}, {"u1", "msg-s", false, "Stopped."}, {"u2", "msg-b", false, failed}},
			firstTurn, map[string]bool{"u2": true}},
		{"a turn stopped before piko's first word between, piko has it",
			[]chatTurn{{"u0", "msg-f", false, "an answer"}, {"u1", "msg-s", false, "Stopped."}, {"u2", "msg-b", false, failed}},
			append(append([]any{}, firstTurn...), userItem("msg-s", "stopped"), stopMark("msg-s")), map[string]bool{"u2": true}},
		{"the last turn stopped before piko's first word",
			[]chatTurn{{"u0", "msg-f", false, "an answer"}, {"u1", "msg-s", false, "Stopped."}},
			firstTurn, map[string]bool{}},
		{"a message never sent to piko between them",
			[]chatTurn{{"u0", "msg-f", false, "an answer"}, {"u1", "msg-a", false, failed}, {"ux", "", true, ""}, {"u2", "msg-b", false, failed}},
			firstTurn, map[string]bool{"u1": true, "ux": true, "u2": true}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fakePW{detail: map[string]any{"status": "idle", "history": c.history}}
			m, base := pwModule(t, f, nil)
			conv := runChat(m, c.turns...)
			if code, _, _ := send(t, http.MethodGet, base+"/api/code/machines/"+directMachine+"/sessions/s1", ""); code != 200 {
				t.Fatalf("the view's read: %d", code)
			}
			for _, u := range c.turns {
				if got := unsentNow(m, conv, u.id); got != c.unsent[u.id] {
					t.Errorf("%s kept as not sent: %v, want %v", u.id, got, c.unsent[u.id])
				}
			}
		})
	}
}

// A turn whose events end after piko's first words keeps them as its
// reply, and says it did not finish: its finish reason, and the chat's
// words for why at the end of its details. So a session that kept nothing
// of it (its daemon killed) is marked not sent, with the words for the card.
func TestATurnCutAfterPikosFirstWordsIsKeptAsUnfinished(t *testing.T) {
	f := &fakePW{script: []map[string]any{{"type": "chunk", "content": "Working on it. "}}}
	f.routes = map[string]http.HandlerFunc{"GET /v1/sessions/s1/events": func(w http.ResponseWriter, r *http.Request) {
		websocket.Server{Handler: func(ws *websocket.Conn) {
			go f.stream(ws)
			time.Sleep(300 * time.Millisecond)
			ws.Close()
		}}.ServeHTTP(w, r)
	}}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1",
		"messages": []any{map[string]any{"role": "user", "content": "take 15s alpha one"}}})
	var reply *conversations.Message
	for _, mm := range m.Conv.Get(c.ID).Messages {
		if mm.Role == "assistant" {
			reply = &mm
		}
	}
	if reply == nil || reply.Text() != "Working on it. " || reply.FinishReason != UnfinishedReason ||
		!strings.HasSuffix(reply.Reasoning, PikoUnfinished+"the session's events ended before the reply did") {
		t.Fatalf("the reply kept: %+v", reply)
	}
	// Such a turn piko kept nothing of is marked as one without words.
	piko := "piko · m1"
	f2 := &fakePW{detail: map[string]any{"status": "idle", "history": []any{userItem("msg-f", "first"), lostItemText("msg-f", "an answer"), turnEnd("msg-f")}}}
	m2, base2 := pwModule(t, f2, nil)
	conv := lostChat(m2, &conversations.Message{ID: "a2", Role: "assistant", Content: sp("Working on it. "), Model: &piko, HasModel: true, FinishReason: UnfinishedReason}, time.Now(), time.Now())
	if code, _, _ := send(t, http.MethodGet, base2+"/api/code/machines/"+directMachine+"/sessions/s1", ""); code != 200 {
		t.Fatalf("the view's read: %d", code)
	}
	if !unsentNow(m2, conv, "u2") {
		t.Fatal("a turn piko kept nothing of, cut after its first words, was not marked")
	}
}
