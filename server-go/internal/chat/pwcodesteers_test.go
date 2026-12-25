package chat

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// steerVia gives the chat's running turn direction through the Studio, as
// the session's view does.
func steerVia(t *testing.T, base string, body map[string]any) int {
	t.Helper()
	b, _ := json.Marshal(body)
	code, _, _ := send(t, http.MethodPost, base+"/api/code/machines/"+directMachine+"/sessions/s1/direction", string(b))
	return code
}

// detailOf is a session's detail as the Studio decodes it.
func detailOf(t *testing.T, d map[string]any) any {
	t.Helper()
	b, _ := json.Marshal(d)
	v, err := jsonv.Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// order is the chat's messages as id and words, with a * on each kept as
// not sent.
func order(m *Module, conv string) []string {
	var out []string
	for _, mm := range m.Conv.Get(conv).Messages {
		s := mm.Role + ":" + mm.Text()
		if mm.Unsent {
			s += "*"
		}
		out = append(out, s)
	}
	return out
}

// steerChat is lostChat's chat ("first" answered, then "alpha", piko's
// msg-a, answered by reply), with steers given to alpha's turn tn-a.
func steerChat(m *Module, reply *conversations.Message, at time.Time, steers ...string) string {
	conv := lostChat(m, reply, at, at)
	for i, s := range steers {
		m.Conv.AddPikoSteer(conv, conversations.PikoSteer{Session: "s1", Note: "note-" + string(rune('1'+i)), Turn: "tn-a", After: "u2",
			At: at.UTC().Format(time.RFC3339Nano), Text: s})
	}
	return conv
}

// k80: a new chat, and a second message given to its first reply as
// direction within two seconds; piko's daemon ends before the reply does,
// and before the steer landed, which it then never keeps. The chat has
// the steer, not sent, after the turn, where the session's view offers it
// with Retry; also with the page closed meanwhile (the Studio's own
// following of the turn settles it, or, where the session could not be
// read at the turn's end, the chat's next opening).
func TestASteerTheDaemonsEndLostIsKeptAsNotSentAfterItsTurn(t *testing.T) {
	for _, readAtEnd := range []bool{true, false} {
		name := "read at the turn's end"
		if !readAtEnd {
			name = "the session unread at the turn's end, read as the chat opens"
		}
		t.Run(name, func(t *testing.T) {
			gone := make(chan struct{})
			f := &fakePW{script: []map[string]any{{"type": "chunk", "content": "Working on it. "}}}
			reads, down := 0, false
			f.routes = map[string]http.HandlerFunc{
				"GET /v1/sessions/s1/events": func(w http.ResponseWriter, r *http.Request) {
					websocket.Server{Handler: func(ws *websocket.Conn) {
						go f.stream(ws)
						select {
						case <-gone:
						case <-time.After(5 * time.Second):
						}
						ws.Close()
					}}.ServeHTTP(w, r)
				},
				"POST /v1/sessions/s1/direction": serveAs("application/json", `{"delivered":true,"id":"note-1"}`),
				// The new daemon has the session without the turn: nothing
				// of it was kept.
				"GET /v1/sessions/s1": func(w http.ResponseWriter, r *http.Request) {
					f.mu.Lock()
					reads++
					failed := down
					f.mu.Unlock()
					if failed {
						w.WriteHeader(http.StatusBadGateway)
						return
					}
					serveAs("application/json", `{"id":"s1","status":"idle","history":[]}`)(w, r)
				},
			}
			m, base := pwModule(t, f, nil)
			c := m.Conv.Create(nil, "")
			done := make(chan struct{})
			var closed sync.Once
			t.Cleanup(func() { closed.Do(func() { close(gone) }); <-done })
			go func() {
				defer close(done)
				post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1",
					"messages": []any{map[string]any{"role": "user", "content": "take 15s alpha one"}}})
			}()
			for i := 0; i < 100 && !m.following(c.ID); i++ {
				time.Sleep(20 * time.Millisecond)
			}
			time.Sleep(100 * time.Millisecond)
			if code := steerVia(t, base, map[string]any{"text": "bravo two"}); code != 200 {
				t.Fatalf("the steer: %d", code)
			}
			if got := m.Conv.PikoSteers(c.ID); len(got) != 1 || got[0].Turn != "tn1" || got[0].After != "u1" || got[0].Note != "note-1" {
				t.Fatalf("the steer piko took was not kept by its turn: %+v", got)
			}
			f.mu.Lock()
			down = !readAtEnd
			f.mu.Unlock()
			closed.Do(func() { close(gone) })
			<-done
			settle(m)
			if !readAtEnd {
				if got := order(m, c.ID); strings.Contains(strings.Join(got, "|"), "bravo") {
					t.Fatalf("settled without a read of the session: %v", got)
				}
				f.mu.Lock()
				down = false
				f.mu.Unlock()
				send(t, http.MethodGet, base+"/api/code/machines/"+directMachine+"/sessions/s1", "")
				settle(m)
			}
			got := order(m, c.ID)
			if len(got) < 2 || got[len(got)-1] != "user:bravo two*" || !strings.HasPrefix(got[0], "user:take 15s alpha one") {
				t.Fatalf("the chat: %v", got)
			}
			if readAtEnd && (len(got) != 3 || !strings.HasPrefix(got[1], "assistant:Working on it.")) {
				t.Fatalf("the chat: %v", got)
			}
			if m.Conv.HasPikoSteers(c.ID) {
				t.Fatal("the steer is still waiting")
			}
		})
	}
}

// The everyday steer: its frame says it landed, and it leaves the list;
// the turn's end then reads the session no more than a turn without a
// steer does (once, for its fill). The frame may come before the steer's
// answer is handled (Send now, a steer as the turn ends): it is then never
// kept.
func TestASteerThatLandedLeavesTheListAndTheTurnsEndReadsNothing(t *testing.T) {
	run := func(t *testing.T, steer, frameFirst bool) int {
		f := &fakePW{script: []map[string]any{{"type": "chunk", "content": "Working on it. "}}}
		land := func() {
			f.mu.Lock()
			f.add(map[string]any{"type": "user_note", "content": "bravo two", "noteId": "note-1", "messageId": "msg-b", "turnId": "tn1"})
			f.mu.Unlock()
		}
		f.routes = map[string]http.HandlerFunc{
			"POST /v1/sessions/s1/direction": func(w http.ResponseWriter, r *http.Request) {
				if frameFirst {
					land()
					time.Sleep(200 * time.Millisecond)
				}
				serveAs("application/json", `{"delivered":true,"id":"note-1"}`)(w, r)
			},
		}
		m, base := pwModule(t, f, nil)
		c := m.Conv.Create(nil, "")
		done := make(chan struct{})
		var ended sync.Once
		end := func() {
			ended.Do(func() {
				f.mu.Lock()
				f.add(map[string]any{"type": "done", "content": "Working on it. Done.", "turnId": "tn1"})
				f.mu.Unlock()
			})
		}
		// A test that fails ends the turn too, so its server closes.
		t.Cleanup(func() { end(); <-done })
		go func() {
			defer close(done)
			post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1",
				"messages": []any{map[string]any{"role": "user", "content": "alpha"}}})
		}()
		for i := 0; i < 100 && !m.following(c.ID); i++ {
			time.Sleep(20 * time.Millisecond)
		}
		time.Sleep(100 * time.Millisecond)
		if steer {
			steerVia(t, base, map[string]any{"text": "bravo two"})
			if !frameFirst {
				land()
			}
			for i := 0; i < 100 && m.Conv.HasPikoSteers(c.ID); i++ {
				time.Sleep(20 * time.Millisecond)
			}
			if m.Conv.HasPikoSteers(c.ID) {
				t.Fatal("a steer that landed is still waiting")
			}
		}
		_, before := f.took()
		end()
		<-done
		settle(m)
		_, after := f.took()
		reads := 0
		for _, p := range after[len(before):] {
			if p == "GET /v1/sessions/s1" {
				reads++
			}
		}
		for _, mm := range m.Conv.Get(c.ID).Messages {
			if mm.Unsent {
				t.Fatalf("kept as not sent: %+v", mm)
			}
		}
		return reads
	}
	without := run(t, false, false)
	for _, frameFirst := range []bool{false, true} {
		name := "the frame after the answer"
		if frameFirst {
			name = "the frame before the answer"
		}
		t.Run(name, func(t *testing.T) {
			if got := run(t, true, frameFirst); got != without {
				t.Fatalf("the session was read %d times at the turn's end, %d without a steer", got, without)
			}
		})
	}
}

// piko's note ids start again at note-1 with each daemon, in the same
// session too: a frame of another turn leaves a steer of the same note id,
// and one whose turn the Studio did not know is left to a read.
func TestAFrameDropsOnlyTheSteerOfItsOwnTurn(t *testing.T) {
	m, _ := pwModule(t, &fakePW{}, nil)
	conv := steerChat(m, unfinishedReply(), time.Now(), "bravo")
	m.Conv.AddPikoSteer(conv, conversations.PikoSteer{Session: "s1", Note: "note-1", Text: "unknown turn", At: m.Conv.Now()})
	m.steerSeen(conv, "s1", "note-1", "tn-b")
	m.steerSeen(conv, "s1", "note-1", "")
	if got := m.Conv.PikoSteers(conv); len(got) != 2 {
		t.Fatalf("a frame of another turn, or of none, dropped: %+v", got)
	}
	m.steerSeen(conv, "s1", "note-1", "tn-a")
	if got := m.Conv.PikoSteers(conv); len(got) != 1 || got[0].Text != "unknown turn" {
		t.Fatalf("after the frame of its own turn: %+v", got)
	}
}

// What a read of the session settles of each steer.
func TestASteerIsSettledByAReadOfTheSession(t *testing.T) {
	now := time.Now()
	first := []any{userItem("msg-f", "first"), lostItemText("msg-f", "an answer"), turnEnd("msg-f")}
	and := func(more ...any) []any { return append(append([]any{}, first...), more...) }
	piko := "piko · m1"
	done := &conversations.Message{ID: "a2", Role: "assistant", Content: sp("done"), Model: &piko, HasModel: true}
	alpha := []any{userItem("msg-a", "alpha"), lostItemText("msg-a", "on it")}
	for _, c := range []struct {
		name   string
		reply  *conversations.Message
		steers []string
		detail map[string]any
		// left is the steers still waiting; unsent, those put in the chat.
		left, unsent []string
	}{
		{"waiting in the turn that runs", nil, []string{"bravo"},
			map[string]any{"status": "running", "turnId": "tn-a", "steered": []any{map[string]any{"text": "bravo", "noteId": "note-1"}}, "history": and(alpha...)}, []string{"bravo"}, nil},
		{"the turn runs, not landed yet nor waiting", nil, []string{"bravo"},
			map[string]any{"status": "running", "turnId": "tn-a", "history": and(alpha...)}, []string{"bravo"}, nil},
		{"taken back in its turn", done, []string{"bravo"},
			map[string]any{"status": "idle", "turnId": "tn-a", "withdrawnNoteIds": []any{"note-1"}, "history": and(append(alpha, turnEnd("msg-a"))...)}, nil, nil},
		{"landed: in the history after its turn's message", done, []string{"bravo"},
			map[string]any{"status": "idle", "turnId": "tn-a", "history": and(append(alpha, userItem("msg-b", "bravo"), lostItemText("msg-b", "ok"), turnEnd("msg-b"))...)}, nil, nil},
		{"lost with the daemon: nothing of the turn", unfinishedReply(), []string{"bravo"},
			map[string]any{"status": "idle", "history": first}, nil, []string{"bravo"}},
		{"the counter started again: note-1 taken back is another daemon's", unfinishedReply(), []string{"bravo"},
			map[string]any{"status": "idle", "turnId": "tn-z", "withdrawnNoteIds": []any{"note-1"}, "history": first}, nil, []string{"bravo"}},
		{"a later turn runs, the steer not in the history", unfinishedReply(), []string{"bravo"},
			map[string]any{"status": "running", "turnId": "tn-z", "steered": []any{map[string]any{"text": "bravo", "noteId": "note-1"}}, "history": first}, nil, []string{"bravo"}},
		{"the same words twice, one landed", done, []string{"again", "again"},
			map[string]any{"status": "idle", "history": and(append(alpha, userItem("msg-b", "again"), turnEnd("msg-b"))...)}, nil, []string{"again"}},
		{"the same words before the turn are not it", unfinishedReply(), []string{"first"},
			map[string]any{"status": "idle", "history": and(alpha...)}, nil, []string{"first"}},
		{"open elsewhere", unfinishedReply(), []string{"bravo"},
			map[string]any{"status": "live_elsewhere", "history": first}, []string{"bravo"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, _ := pwModule(t, &fakePW{}, nil)
			conv := steerChat(m, c.reply, now.Add(-time.Second), c.steers...)
			m.settleSteers(conv, detailOf(t, c.detail), now)
			var left []string
			for _, p := range m.Conv.PikoSteers(conv) {
				left = append(left, p.Text)
			}
			var unsent []string
			for _, mm := range m.Conv.Get(conv).Messages {
				if mm.Unsent {
					unsent = append(unsent, mm.Text())
				}
			}
			if strings.Join(left, "|") != strings.Join(c.left, "|") || strings.Join(unsent, "|") != strings.Join(c.unsent, "|") {
				t.Fatalf("left %q, kept as not sent %q; want %q and %q", left, unsent, c.left, c.unsent)
			}
		})
	}
}

// A steer is put in after its turn: after the turn's message, its reply
// and the steers of the turn put in before it, before the next message;
// once, however often it is settled. A steer given after the read began is
// left for the next one. Its pictures, which the Studio does not hold, are
// counted on it.
func TestALostSteerGoesAfterItsTurnOnce(t *testing.T) {
	now := time.Now()
	m, _ := pwModule(t, &fakePW{}, nil)
	at := func(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
	piko := "piko · m1"
	conv := m.Conv.CreateWith(nil, "", []conversations.Message{
		{ID: "u1", Role: "user", Content: sp("alpha"), Timestamp: at(now.Add(-time.Minute)), PikoMessage: "msg-a"},
		{ID: "a1", Role: "assistant", Content: sp(PikoUnfinished + "x"), ParentID: sp("u1"), Model: &piko, HasModel: true, Timestamp: at(now.Add(-time.Minute))},
		{ID: "u2", Role: "user", Content: sp("charlie"), ParentID: sp("a1"), Timestamp: at(now.Add(-time.Second)), Unsent: true, UnsentIn: "u2"},
	}, &conversations.PWCodeLink{Site: "local", Session: "s1", CreatedAt: at(now.Add(-time.Hour))}).ID
	for i, s := range []string{"bravo", "bravo 2"} {
		m.Conv.AddPikoSteer(conv, conversations.PikoSteer{Session: "s1", Note: "note-" + string(rune('1'+i)), Turn: "tn-a", After: "u1",
			At: at(now.Add(-50 * time.Second).Add(time.Duration(i) * time.Second)), Text: s, Pictures: i})
	}
	m.Conv.AddPikoSteer(conv, conversations.PikoSteer{Session: "s1", Note: "note-3", Turn: "tn-a", After: "u1", At: at(now.Add(time.Second)), Text: "late"})
	d := detailOf(t, map[string]any{"status": "idle", "history": []any{}})
	m.settleSteers(conv, d, now)
	m.settleSteers(conv, d, now)
	want := []string{"user:alpha", "assistant:" + PikoUnfinished + "x", "user:bravo*", "user:bravo 2*", "user:charlie*"}
	if got := order(m, conv); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("the chat: %v", got)
	}
	c := m.Conv.Get(conv)
	for i := 1; i < len(c.Messages); i++ {
		if p := c.Messages[i].ParentID; p == nil || *p != c.Messages[i-1].ID {
			t.Fatalf("message %d does not follow the one before: %+v", i, c.Messages[i])
		}
	}
	if c.Messages[3].PicturesLeft != 1 || c.Messages[2].PicturesLeft != 0 {
		t.Fatalf("pictures left: %d %d", c.Messages[2].PicturesLeft, c.Messages[3].PicturesLeft)
	}
	if got := m.Conv.PikoSteers(conv); len(got) != 1 || got[0].Text != "late" {
		t.Fatalf("waiting: %+v", got)
	}
}

// A steer the session's view passed on from the chat's own queue (POST
// /api/chat/steer) is kept once: the queue leaves it, and the Studio's
// assistant never sends it a second time.
func TestASteerPassedOnFromTheChatsQueueIsKeptOnce(t *testing.T) {
	f := &fakePW{routes: map[string]http.HandlerFunc{"POST /v1/sessions/s1/direction": serveAs("application/json", `{"delivered":true,"id":"note-1"}`)}}
	m, base := pwModule(t, f, nil)
	conv := steerChat(m, unfinishedReply(), time.Now())
	end := m.Conv.BeginAnswer(conv)
	m.Conv.QueueSteer(conv, "q1", "bravo two")
	end()
	steerVia(t, base, map[string]any{"text": "bravo two"})
	if got := m.Conv.TakeSteers(conv); len(got) != 0 {
		t.Fatalf("still in the chat's queue: %+v", got)
	}
	if got := m.Conv.PikoSteers(conv); len(got) != 1 {
		t.Fatalf("kept: %+v", got)
	}
	// One piko did not take (an idle session) is not kept.
	f2 := &fakePW{routes: map[string]http.HandlerFunc{"POST /v1/sessions/s1/direction": serveAs("application/json", `{"delivered":false}`)}}
	m2, base2 := pwModule(t, f2, nil)
	conv2 := steerChat(m2, unfinishedReply(), time.Now())
	steerVia(t, base2, map[string]any{"text": "bravo two"})
	if m2.Conv.HasPikoSteers(conv2) {
		t.Fatal("a steer piko did not take was kept")
	}
}

// A take-back through the Studio drops what piko says it took back.
func TestASteerTakenBackLeavesTheList(t *testing.T) {
	f := &fakePW{routes: map[string]http.HandlerFunc{"POST /v1/sessions/s1/direction/withdraw": serveAs("application/json", `{"withdrawn":["note-1"]}`)}}
	m, base := pwModule(t, f, nil)
	conv := steerChat(m, unfinishedReply(), time.Now(), "bravo", "keep")
	m.Conv.AddPikoSteer(conv, conversations.PikoSteer{Session: "s1", Note: "note-1", Text: "no turn", At: m.Conv.Now()})
	m.pw.mu.Lock()
	m.pw.turns = map[string][]*pwTurn{conv: {{id: "tn-a", convID: conv}}}
	m.pw.mu.Unlock()
	send(t, http.MethodPost, base+"/api/code/machines/"+directMachine+"/sessions/s1/direction/withdraw", `{"ids":["note-1"]}`)
	var left []string
	for _, p := range m.Conv.PikoSteers(conv) {
		left = append(left, p.Text)
	}
	if strings.Join(left, "|") != "keep|no turn" {
		t.Fatalf("left: %v", left)
	}
}

// A lost turn whose earlier turn had a steer: the steer's items, answered
// under its own id, are of that turn, and the lost turn is still found.
func TestATurnWithASteerIsSeenAsEndedBeforeALostOne(t *testing.T) {
	now := time.Now()
	f := &fakePW{detail: map[string]any{"status": "idle", "history": []any{
		userItem("msg-f", "first"), lostItemText("msg-f", "on it"), userItem("msg-s", "a steer"), lostItemText("msg-s", "an answer"), turnEnd("msg-s")}}}
	m, base := pwModule(t, f, nil)
	conv := lostChat(m, unfinishedReply(), now, now)
	send(t, http.MethodGet, base+"/api/code/machines/"+directMachine+"/sessions/s1", "")
	if !unsentNow(m, conv, "u2") {
		t.Fatal("the lost turn after a turn with a steer was not marked")
	}
}

// The list goes with nothing but the chat: a chat deleted takes its steers
// with it, and a chat made from another (continued, copied) has none.
func TestTheSteersGoWithTheChatOnly(t *testing.T) {
	m, _ := pwModule(t, &fakePW{}, nil)
	conv := steerChat(m, unfinishedReply(), time.Now(), "bravo")
	c := m.Conv.Get(conv)
	copied := m.Conv.CreateWith(nil, "", c.Messages, c.PWCode).ID
	if m.Conv.HasPikoSteers(copied) {
		t.Fatal("a copy took the steers")
	}
	b, _ := json.Marshal(m.Conv.Get(conv))
	if strings.Contains(string(b), "bravo") {
		t.Fatalf("the chat as read has the steer: %s", b)
	}
	m.Conv.Delete(map[string]bool{conv: true}, func(*conversations.Conversation) bool { return true })
	if m.Conv.HasPikoSteers(conv) {
		t.Fatal("a deleted chat kept its steers")
	}
}

// A message the session's view sent while a turn ran, which piko queued
// for a turn of its own (POST /messages answered queued), is lost the same
// way when the daemon ends before its turn begins: it is kept as not sent.
// Its turn beginning, or its take-back, takes it off the list.
func TestAMessageThatWaitedForItsTurnIsKeptAsNotSentWhenPikoLostIt(t *testing.T) {
	gone := make(chan struct{})
	f := &fakePW{detail: map[string]any{"status": "idle", "history": []any{userItem("msg-f", "first"), lostItemText("msg-f", "an answer"), turnEnd("msg-f")}}}
	f.routes = map[string]http.HandlerFunc{
		"POST /v1/sessions/s1/messages": serveAs("application/json", `{"queued":true,"turnId":"tn9"}`),
		"GET /v1/sessions/s1/events": func(w http.ResponseWriter, r *http.Request) {
			websocket.Server{Handler: func(ws *websocket.Conn) {
				go f.stream(ws)
				<-gone
				ws.Close()
			}}.ServeHTTP(w, r)
		},
	}
	m, base := pwModule(t, f, nil)
	piko := "piko · m1"
	conv := lostChat(m, &conversations.Message{ID: "a2", Role: "assistant", Content: sp("done"), Model: &piko, HasModel: true}, time.Now(), time.Now())
	send(t, http.MethodPost, base+"/api/code/machines/"+directMachine+"/sessions/s1/messages", `{"text":"charlie"}`)
	got := m.Conv.PikoSteers(conv)
	if len(got) != 1 || got[0].Turn != "tn9" || got[0].Message == "" {
		t.Fatalf("the waiting message was not kept: %+v", got)
	}
	close(gone)
	settle(m)
	for i := 0; i < 50 && m.Conv.HasPikoSteers(conv); i++ {
		time.Sleep(50 * time.Millisecond)
		settle(m)
	}
	if !unsentNow(m, conv, got[0].Message) {
		t.Fatalf("the message piko lost is not kept as not sent: %v", order(m, conv))
	}
}

// What a read of the session settles of a message that waited.
func TestAWaitingMessageIsSettledByAReadOfTheSession(t *testing.T) {
	now := time.Now()
	first := []any{userItem("msg-f", "first"), lostItemText("msg-f", "an answer"), turnEnd("msg-f"), userItem("msg-a", "alpha"), lostItemText("msg-a", "ok"), turnEnd("msg-a")}
	piko := "piko · m1"
	for _, c := range []struct {
		name         string
		detail       map[string]any
		left, unsent bool
	}{
		{"still in piko's queue", map[string]any{"status": "running", "turnId": "tn-a", "queued": []any{map[string]any{"text": "charlie", "turnId": "tn9"}}, "history": first}, true, false},
		{"its turn runs", map[string]any{"status": "running", "turnId": "tn9", "history": first}, true, false},
		{"it ran, with the Studio's words before it", map[string]any{"status": "idle", "history": append(append([]any{}, first...), userItem("msg-c", "[the turns you missed]\n\ncharlie"), turnEnd("msg-c"))}, false, false},
		{"piko lost it", map[string]any{"status": "idle", "history": first}, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, _ := pwModule(t, &fakePW{}, nil)
			conv := lostChat(m, &conversations.Message{ID: "a2", Role: "assistant", Content: sp("ok"), Model: &piko, HasModel: true}, now.Add(-time.Minute), now.Add(-time.Minute))
			m.Conv.RecordUserTurn(conv, "u3", "charlie", sp("a2"), "")
			m.Conv.AddPikoSteer(conv, conversations.PikoSteer{Session: "s1", Turn: "tn9", After: "u3", Message: "u3", At: now.Add(-time.Second).UTC().Format(time.RFC3339Nano), Text: "charlie"})
			m.settleSteers(conv, detailOf(t, c.detail), now)
			if left := m.Conv.HasPikoSteers(conv); left != c.left {
				t.Fatalf("left: %v", left)
			}
			if u := unsentNow(m, conv, "u3"); u != c.unsent {
				t.Fatalf("kept as not sent: %v", u)
			}
		})
	}
}

// k86 and p80 with the page's own queue: a message sent during a new
// chat's first reply, before the session's view opens, waits in the chat's
// queue (POST /api/chat/steer), which piko never takes in. The page that
// left meanwhile, or whose reply failed, never sends it: the chat keeps it
// as not sent after the turn, once. A page that sends it after the reply
// leaves nothing kept.
func TestASteerLeftInTheChatsQueueIsKeptAsNotSentAfterItsTurn(t *testing.T) {
	for _, tc := range []struct {
		name      string
		sentAfter bool
	}{{"the page left", false}, {"the page sent it after the reply", true}} {
		t.Run(tc.name, func(t *testing.T) {
			gone := make(chan struct{})
			down := false
			f := &fakePW{script: []map[string]any{{"type": "chunk", "content": "Working on it. "}}}
			f.routes = map[string]http.HandlerFunc{
				"GET /v1/sessions/s1/events": func(w http.ResponseWriter, r *http.Request) {
					websocket.Server{Handler: func(ws *websocket.Conn) {
						go f.stream(ws)
						select {
						case <-gone:
						case <-time.After(5 * time.Second):
						}
						ws.Close()
					}}.ServeHTTP(w, r)
				},
				// piko's daemon ends with the turn: the session cannot be read.
				"GET /v1/sessions/s1": func(w http.ResponseWriter, r *http.Request) {
					f.mu.Lock()
					failed := down
					f.mu.Unlock()
					if failed {
						w.WriteHeader(http.StatusBadGateway)
						return
					}
					serveAs("application/json", `{"id":"s1","status":"running","history":[]}`)(w, r)
				},
			}
			m, base := pwModule(t, f, nil)
			m.pw.mu.Lock()
			m.pw.queueGrace = 50 * time.Millisecond
			m.pw.mu.Unlock()
			c := m.Conv.Create(nil, "")
			done := make(chan struct{})
			var closed sync.Once
			t.Cleanup(func() { closed.Do(func() { close(gone) }); <-done })
			go func() {
				defer close(done)
				post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1",
					"messages": []any{map[string]any{"role": "user", "content": "take 15s alpha one"}}})
			}()
			for i := 0; i < 100 && !m.following(c.ID); i++ {
				time.Sleep(20 * time.Millisecond)
			}
			time.Sleep(100 * time.Millisecond)
			code, out, _ := send(t, http.MethodPost, base+"/api/chat/steer", `{"conversationId":"`+c.ID+`","id":"q1","text":"bravo two"}`)
			if code != 200 || out["queued"] != true {
				t.Fatalf("the chat's queue did not take it: %d %s", code, out)
			}
			f.mu.Lock()
			down = true
			f.mu.Unlock()
			closed.Do(func() { close(gone) })
			<-done
			if tc.sentAfter {
				post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u2", "parentMessageId": "u1",
					"messages": []any{map[string]any{"role": "user", "content": "take 15s alpha one"}, map[string]any{"role": "user", "content": "bravo two"}}})
			}
			time.Sleep(100 * time.Millisecond)
			settle(m)
			got := order(m, c.ID)
			n := strings.Count(strings.Join(got, "|"), "bravo two")
			if tc.sentAfter {
				// The page's own message (here not sent either, with piko's
				// daemon down, and its own Retry), once.
				msgs := m.Conv.Get(c.ID).Messages
				if n != 1 || msgs[len(msgs)-1].ID != "u2" {
					t.Fatalf("the message the page sent is kept again: %v", got)
				}
			} else if n != 1 || got[len(got)-1] != "user:bravo two*" {
				t.Fatalf("the chat: %v", got)
			}
			if m.Conv.HasPikoSteers(c.ID) {
				t.Fatalf("still kept: %+v", m.Conv.PikoSteers(c.ID))
			}
		})
	}
}
