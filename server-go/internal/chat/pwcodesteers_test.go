package chat

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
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
	m.steerSeen(conv, "s1", "note-1", "tn-b", true)
	m.steerSeen(conv, "s1", "note-1", "", true)
	if got := m.Conv.PikoSteers(conv); len(got) != 2 {
		t.Fatalf("a frame of another turn, or of none, dropped: %+v", got)
	}
	m.steerSeen(conv, "s1", "note-1", "tn-a", true)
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
			map[string]any{"status": "idle", "withdrawnNoteIds": []any{"note-1"}, "history": and(append(alpha, turnEnd("msg-a"))...)}, nil, nil},
		{"landed: in the history after its turn's message", done, []string{"bravo"},
			map[string]any{"status": "idle", "history": and(append(alpha, userItem("msg-b", "bravo"), lostItemText("msg-b", "ok"), turnEnd("msg-b"))...)}, nil, nil},
		{"lost with the daemon: nothing of the turn", unfinishedReply(), []string{"bravo"},
			map[string]any{"status": "idle", "history": first}, nil, []string{"bravo"}},
		{"the counter started again: note-1 taken back is another daemon's", unfinishedReply(), []string{"bravo"},
			map[string]any{"status": "idle", "withdrawnNoteIds": []any{"note-1"}, "history": first}, nil, []string{"bravo"}},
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
						// The page's own request after the reply is held past
						// the queue's grace before it fails with no turn.
						if tc.sentAfter {
							time.Sleep(time.Second)
						}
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
			// Waits, with a deadline, until the queue holds nothing.
			for deadline := time.Now().Add(10 * time.Second); m.Conv.HasPikoSteers(c.ID) && time.Now().Before(deadline); {
				time.Sleep(20 * time.Millisecond)
			}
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

func unsentTexts(m *Module, conv string) (out []string) {
	for _, mm := range m.Conv.Get(conv).Messages {
		if mm.Unsent {
			out = append(out, mm.Text())
		}
	}
	return
}

// a message that waited for its turn landed while the Studio was away, and the chat has piko's id for it.
func TestAWaitingMessageThatLandedWhileTheStudioWasAwayIsNotSaidLost(t *testing.T) {
	now := time.Now()
	at := func(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
	piko := "piko · m1"
	m, _ := pwModule(t, &fakePW{}, nil)
	conv := m.Conv.CreateWith(nil, "", []conversations.Message{
		{ID: "u1", Role: "user", Content: sp("alpha"), Timestamp: at(now.Add(-time.Minute)), PikoMessage: "msg-a"},
		{ID: "a1", Role: "assistant", Content: sp("done"), ParentID: sp("u1"), Model: &piko, HasModel: true, Timestamp: at(now.Add(-50 * time.Second))},
		{ID: "u2", Role: "user", Content: sp("bravo"), ParentID: sp("a1"), Timestamp: at(now.Add(-40 * time.Second)), PikoMessage: "msg-b"},
	}, &conversations.PWCodeLink{Site: "local", Session: "s1", Model: "m1", CreatedAt: at(now.Add(-time.Hour))}).ID
	m.Conv.AddPikoSteer(conv, conversations.PikoSteer{Session: "s1", Turn: "tn-b", After: "u2", Message: "u2", At: at(now.Add(-40 * time.Second)), Text: "bravo"})
	m.settleSteers(conv, detailOf(t, map[string]any{"status": "idle", "history": []any{userItem("msg-a", "alpha"), lostItemText("msg-a", "done"), turnEnd("msg-a"), userItem("msg-b", "bravo"), lostItemText("msg-b", "ok"), turnEnd("msg-b")}}), now)
	if got := unsentTexts(m, conv); len(got) > 0 {
		t.Fatalf("an answered message is said to be not sent: %v", got)
	}
}

// a steer given and taken back in a turn the Studio does not follow.
func TestASteerTakenBackInATurnTheStudioDoesNotFollowLeavesTheList(t *testing.T) {
	f := &fakePW{}
	f.routes = map[string]http.HandlerFunc{
		"POST /v1/sessions/s1/direction":          serveAs("application/json", `{"delivered":true,"id":"note-1"}`),
		"POST /v1/sessions/s1/direction/withdraw": serveAs("application/json", `{"withdrawn":["note-1"]}`),
	}
	m, base := pwModule(t, f, nil)
	piko := "piko · m1"
	conv := lostChat(m, &conversations.Message{ID: "a2", Role: "assistant", Content: sp("done"), Model: &piko, HasModel: true}, time.Now().Add(-time.Minute), time.Now().Add(-time.Minute))
	if c := steerVia(t, base, map[string]any{"text": "bravo"}); c != 200 {
		t.Fatal(c)
	}
	if n := len(m.Conv.PikoSteers(conv)); n != 1 {
		t.Fatalf("listed %d", n)
	}
	code, _, _ := send(t, http.MethodPost, base+"/api/code/machines/"+directMachine+"/sessions/s1/direction/withdraw", `{"ids":["note-1"]}`)
	time.Sleep(20 * time.Millisecond)
	m.settleSteers(conv, detailOf(t, map[string]any{"status": "idle", "history": []any{userItem("msg-f", "first"), lostItemText("msg-f", "an answer"), turnEnd("msg-f"), userItem("msg-a", "alpha"), lostItemText("msg-a", "done"), turnEnd("msg-a")}}), time.Now())
	if got := unsentTexts(m, conv); len(got) > 0 {
		t.Fatalf("withdraw %d; a message taken back is said to be not sent: %v", code, got)
	}
}

// the read has only the end of a long history, which reaches neither the turn's message nor the steer.
func TestAReadOfTheHistorysEndSettlesNothingItDoesNotReach(t *testing.T) {
	now := time.Now()
	piko := "piko · m1"
	m, _ := pwModule(t, &fakePW{}, nil)
	conv := steerChat(m, &conversations.Message{ID: "a2", Role: "assistant", Content: sp("done"), Model: &piko, HasModel: true}, now.Add(-time.Second), "bravo")
	m.settleSteers(conv, detailOf(t, map[string]any{"status": "idle", "historyStart": 40, "history": []any{lostItemText("msg-b", "tool"), lostItemText("msg-b", "ok"), turnEnd("msg-b")}}), now)
	if got := unsentTexts(m, conv); len(got) > 0 {
		t.Fatalf("a message the read does not reach is said to be not sent: %v", got)
	}
}

// the same words steered into an earlier turn, which landed; the later turn and its steer were lost.
func TestTheSameWordsSteeredIntoAnEarlierTurnAreNotTheLostSteer(t *testing.T) {
	now := time.Now()
	at := func(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
	m, _ := pwModule(t, &fakePW{}, nil)
	piko := "piko · m1"
	conv := m.Conv.CreateWith(nil, "", []conversations.Message{
		{ID: "u1", Role: "user", Content: sp("first"), Timestamp: at(now.Add(-time.Minute)), PikoMessage: "msg-f"},
		{ID: "pwm-msg-g", Role: "user", Content: sp("go on"), ParentID: sp("u1"), Timestamp: at(now.Add(-55 * time.Second))},
		{ID: "a1", Role: "assistant", Content: sp("an answer"), ParentID: sp("pwm-msg-g"), Model: &piko, HasModel: true, Timestamp: at(now.Add(-50 * time.Second))},
		{ID: "u2", Role: "user", Content: sp("alpha"), ParentID: sp("a1"), Timestamp: at(now.Add(-40 * time.Second)), PikoMessage: "msg-a"},
		{ID: "a2", Role: "assistant", Content: sp(PikoUnfinished + "x"), ParentID: sp("u2"), Model: &piko, HasModel: true, Timestamp: at(now.Add(-30 * time.Second))},
	}, &conversations.PWCodeLink{Site: "local", Session: "s1", Model: "m1", CreatedAt: at(now.Add(-time.Hour))}).ID
	m.Conv.AddPikoSteer(conv, conversations.PikoSteer{Session: "s1", Note: "note-1", Turn: "tn-a", After: "u2", At: at(now.Add(-35 * time.Second)), Text: "go on"})
	m.settleSteers(conv, detailOf(t, map[string]any{"status": "idle", "history": []any{userItem("msg-f", "first"), lostItemText("msg-f", "x"), userItem("msg-g", "go on"), lostItemText("msg-g", "an answer"), turnEnd("msg-g")}}), now)
	if got := unsentTexts(m, conv); len(got) != 1 || got[0] != "go on" {
		t.Fatalf("a lost message went without a word: not sent %v, waiting %v", got, m.Conv.PikoSteers(conv))
	}
}

// A page that sends its two waiting messages after the cards were made (a
// slow relay, a laptop that slept) sends each as a message of its own: the
// chat has each card's words after it, the last's card named sent again
// and the first's followed by the same words, sent, which the page counts
// as sent again (unsentOf).
func TestTwoWaitingMessagesThePageSendsLateLeaveNoCardStanding(t *testing.T) {
	m, _ := pwModule(t, &fakePW{}, nil)
	piko := "piko · m1"
	at := time.Now().Add(-time.Minute)
	conv := lostChat(m, &conversations.Message{ID: "a2", Role: "assistant", Content: sp("done"), Model: &piko, HasModel: true}, at, at)
	for i, w := range []string{"bravo", "charlie"} {
		m.Conv.AddPikoSteer(conv, conversations.PikoSteer{Session: "s1", Note: queuedNote + string(rune('1'+i)), After: "u2", At: at.UTC().Format(time.RFC3339Nano), Text: w})
	}
	m.settleQueued(conv)
	if got := unsentTexts(m, conv); len(got) != 2 {
		t.Fatalf("cards: %v", got)
	}
	// As the page sends its queue: the first a message before the turn's
	// own, both after the chat's last.
	m.Conv.RecordSent(conv, "u9", "charlie", sp("a2"), []conversations.Sent{{ID: "u8", ParentID: sp("a2"), HasParent: true, Content: "bravo"}}, false, "")
	m.Conv.RecordUserTurnWith(conv, "u9", "charlie", sp("u8"), "", nil)
	msgs := m.Conv.Get(conv).Messages
	for i, mm := range msgs {
		if !mm.Unsent {
			continue
		}
		if mm.SentAgainAs != "" {
			continue
		}
		if !slices.ContainsFunc(msgs[i+1:], func(x conversations.Message) bool { return x.Role == "user" && !x.Unsent && x.Text() == mm.Text() }) {
			t.Fatalf("the card %q stands: %v", mm.Text(), order(m, conv))
		}
	}
}

// A steer taken back, its frame missed (the Studio restarted, or it was
// taken back on piko's web), settled by the read after its turn ended. Real
// pw 8.6.0 answers an idle session with no turnId, and keeps the note in
// withdrawnNoteIds after the turn (measured, steer-ids-8.6.0.md, case 6).
func TestASteerTakenBackAndReadAfterItsTurnIsNotSaidNotSent(t *testing.T) {
	now := time.Now()
	piko := "piko · m1"
	done := &conversations.Message{ID: "a2", Role: "assistant", Content: sp("done"), Model: &piko, HasModel: true}
	first := []any{userItem("msg-f", "first"), lostItemText("msg-f", "an answer"), turnEnd("msg-f")}
	alpha := []any{userItem("msg-a", "alpha"), lostItemText("msg-a", "on it"), turnEnd("msg-a")}
	m, _ := pwModule(t, &fakePW{}, nil)
	conv := steerChat(m, done, now.Add(-time.Second), "bravo")
	d := map[string]any{"status": "idle", "withdrawnNoteIds": []any{"note-1"}, "history": append(first, alpha...)}
	m.settleSteers(conv, detailOf(t, d), now)
	if u := unsentTexts(m, conv); len(u) > 0 {
		t.Fatalf("a steer the person took back is kept as not sent: %q (chat %v)", u, order(m, conv))
	}
}

// Steers given to turns the Studio does not follow (begun in a terminal
// or on piko's web) are kept with turn "", and piko's note ids start again
// with each daemon: a second steer, note-1 again after a restart, in a later
// such turn, is the same entry and is not kept at all.
func TestTwoSteersOfTurnsTheStudioDoesNotFollowAreBothKept(t *testing.T) {
	m, _ := pwModule(t, &fakePW{}, nil)
	conv := m.Conv.Create(nil, "").ID
	t0 := time.Now().UTC()
	m.Conv.AddPikoSteer(conv, conversations.PikoSteer{Session: "s1", Note: "note-1", At: t0.Format(time.RFC3339Nano), Text: "first steer"})
	m.Conv.AddPikoSteer(conv, conversations.PikoSteer{Session: "s1", Note: "note-1", At: t0.Add(time.Hour).Format(time.RFC3339Nano), Text: "second steer, after a restart"})
	var got []string
	for _, p := range m.Conv.PikoSteers(conv) {
		got = append(got, p.Text)
	}
	if len(got) != 2 {
		t.Fatalf("kept: %s", strings.Join(got, " | "))
	}
}

// A steer or a waiting message older than a day when it is read goes
// without a card: one put in the middle of a chat that went on since would
// say less than none.
func TestASteerKeptLongerThanADayGoesWithoutACard(t *testing.T) {
	now := time.Now()
	old := now.Add(-25 * time.Hour)
	first := []any{userItem("msg-f", "first"), lostItemText("msg-f", "an answer"), turnEnd("msg-f")}
	m, _ := pwModule(t, &fakePW{}, nil)
	conv := steerChat(m, unfinishedReply(), old, "bravo")
	m.Conv.AddPikoSteer(conv, conversations.PikoSteer{Session: "s1", Note: queuedNote + "q1", After: "u2", At: old.UTC().Format(time.RFC3339Nano), Text: "charlie"})
	m.Conv.AddPikoSteer(conv, conversations.PikoSteer{Session: "s1", Turn: "tn9", After: "u2", Message: "u2", At: old.UTC().Format(time.RFC3339Nano), Text: "alpha"})
	m.settleSteers(conv, detailOf(t, map[string]any{"status": "idle", "history": first}), now)
	if got := unsentTexts(m, conv); len(got) > 0 {
		t.Fatalf("an old steer has a card: %v", got)
	}
	if m.Conv.HasPikoSteers(conv) {
		t.Fatalf("still kept: %+v", m.Conv.PikoSteers(conv))
	}
}

// cards is the chat's Not sent cards with these words, as the page lists
// them (unsentOf): kept as not sent, not named sent again, and not followed
// by the same words sent.
func cards(m *Module, conv, text string) int {
	msgs := m.Conv.Get(conv).Messages
	n := 0
	for i, mm := range msgs {
		if mm.Role != "user" || !mm.Unsent || mm.SentAgainAs != "" || mm.Dismissed || mm.Text() != text {
			continue
		}
		if slices.ContainsFunc(msgs[i+1:], func(x conversations.Message) bool { return x.Role == "user" && !x.Unsent && x.Text() == text }) {
			continue
		}
		n++
	}
	return n
}

// A message waiting in the chat's queue, then Stop (the page keeps its
// queue: the reply's request ends with it left), then another message: the
// held one is kept as not sent after a moment, and the page sends it again
// ahead of the new one. However that request names it, the chat has at
// most one card for it, none where piko got it, and piko gets it once,
// with the card's Retry where one is left.
func TestAMessageHeldThroughAStopHasOneCardAndGoesOnce(t *testing.T) {
	for _, named := range []bool{true, false} {
		t.Run(fmt.Sprint("named ", named), func(t *testing.T) { heldThroughAStop(t, named) })
	}
}

func heldThroughAStop(t *testing.T, named bool) {
	gone := make(chan struct{})
	conns := 0
	f := &fakePW{script: []map[string]any{{"type": "chunk", "content": "Working on it. "}}}
	f.routes = map[string]http.HandlerFunc{
		"GET /v1/sessions/s1/events": func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			conns++
			first := conns == 1
			f.mu.Unlock()
			websocket.Server{Handler: func(ws *websocket.Conn) {
				go f.stream(ws)
				if first {
					select {
					case <-gone:
					case <-time.After(5 * time.Second):
					}
				} else {
					time.Sleep(2 * time.Second)
				}
				ws.Close()
			}}.ServeHTTP(w, r)
		},
		"GET /v1/sessions/s1": serveAs("application/json", `{"id":"s1","status":"idle","history":[]}`),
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
	if code, out, _ := send(t, http.MethodPost, base+"/api/chat/steer", `{"conversationId":"`+c.ID+`","id":"q1","text":"bravo two"}`); code != 200 || out["queued"] != true {
		t.Fatalf("the chat's queue did not take it: %d %v", code, out)
	}
	// The reply ends (Stop) and its request with it, the queue left.
	closed.Do(func() { close(gone) })
	<-done
	time.Sleep(100 * time.Millisecond)
	settle(m)
	if n := cards(m, c.ID, "bravo two"); n != 1 {
		t.Fatalf("cards after the stop: %d (%v)", n, order(m, c.ID))
	}
	reply := lastReplyID(t, m, c.ID)
	// The next message, with the held one ahead of it, as the page sends.
	held := map[string]any{"role": "user", "content": "bravo two"}
	body := map[string]any{"conversationId": c.ID, "userMessageId": "u3", "parentMessageId": reply}
	if named {
		held["id"], held["parent_id"], body["parentMessageId"] = heldID(2), reply, heldID(2)
	}
	body["messages"] = []any{map[string]any{"role": "user", "content": "take 15s alpha one"}, map[string]any{"role": "assistant", "content": "Working on it."},
		held, map[string]any{"role": "user", "content": "and also charlie"}}
	post(t, base, body)
	settle(m)
	got := func() int {
		f.mu.Lock()
		defer f.mu.Unlock()
		n := 0
		for _, s := range f.messages {
			n += strings.Count(s, "bravo two")
		}
		return n
	}
	if n := cards(m, c.ID, "bravo two"); n+got() != 1 {
		t.Fatalf("cards after the next message: %d, piko got it %d times (%v)", n, got(), order(m, c.ID))
	}
	if cards(m, c.ID, "bravo two") == 1 {
		// Retry on the card: the words, sent from the session's view.
		if code, _, _ := send(t, http.MethodPost, base+"/api/code/machines/"+directMachine+"/sessions/s1/messages", `{"text":"bravo two"}`); code != 200 {
			t.Fatalf("retry: %d", code)
		}
		settle(m)
	}
	if got() != 1 || cards(m, c.ID, "bravo two") != 0 {
		t.Fatalf("piko got it %d times; cards left %d (%v)", got(), cards(m, c.ID, "bravo two"), order(m, c.ID))
	}
}

// A steer still waiting when the person stopped its turn, and that nobody
// took back (another window, piko's web, a take-back that failed, a page
// closed), is piko's for the next turn (pw 8.6.0, measured):
//   - a, Stop before piko's first word: piko drops the stopped turn whole,
//     its message too; the idle detail (no turnId) lists the steer in
//     steered[]; with the next message it lands ahead of it, in the new turn.
//   - b, Stop while the reply is written: the turn stays, ended by the mark
//     of the stop (no turn_end); the steer as in a.
//   - c, Stop while a tool runs: the steer lands in the stopped turn at
//     once, after the tool's result, before the mark.
//   - d, as a with two steers, both ahead of the next message, in order.
//
// None of that is a steer piko lost: a card for it would send it twice.
func TestASteerWaitingWhenThePersonStopsIsNotSaidLost(t *testing.T) {
	now := time.Now()
	at := now.Add(-time.Minute).UTC().Format(time.RFC3339Nano)
	first := []any{userItem("msg-f", "first"), lostItemText("msg-f", "an answer"), turnEnd("msg-f")}
	mark := map[string]any{"kind": "assistant", "text": "[Request interrupted by the user.]", "turnId": "tn-a", "replyId": "msg-a"}
	steer := func(n int, text string) map[string]any {
		return map[string]any{"kind": "user", "text": text, "messageId": fmt.Sprintf("msg-s%d", n)}
	}
	h := func(parts ...[]any) []any {
		out := append([]any{}, first...)
		for _, p := range parts {
			out = append(out, p...)
		}
		return out
	}
	// The chat: "alpha" (piko's msg-a), stopped; then "charlie" (msg-c),
	// given after the Stop, where next is true.
	chat := func(t *testing.T, stoppedReply string, steers []string, next bool) (*Module, string) {
		m, _ := pwModule(t, &fakePW{}, nil)
		piko := "piko · m1"
		msgs := []conversations.Message{
			{ID: "u1", Role: "user", Content: sp("first"), Timestamp: at, PikoMessage: "msg-f"},
			{ID: "a1", Role: "assistant", Content: sp("an answer"), ParentID: sp("u1"), Model: &piko, HasModel: true, Timestamp: at},
			{ID: "u2", Role: "user", Content: sp("alpha"), ParentID: sp("a1"), Timestamp: at, PikoMessage: "msg-a", PikoTurn: "tn-a"},
			{ID: "a2", Role: "assistant", Content: sp(stoppedReply), ParentID: sp("u2"), Model: &piko, HasModel: true, Timestamp: at},
		}
		if next {
			msgs = append(msgs,
				conversations.Message{ID: "u3", Role: "user", Content: sp("charlie"), ParentID: sp("a2"), Timestamp: at, PikoMessage: "msg-c", PikoTurn: "tn-c"},
				conversations.Message{ID: "a3", Role: "assistant", Content: sp("done"), ParentID: sp("u3"), Model: &piko, HasModel: true, Timestamp: at})
		}
		conv := m.Conv.CreateWith(nil, "", msgs, &conversations.PWCodeLink{Site: "local", Session: "s1", Model: "m1", CreatedAt: at}).ID
		for n, text := range steers {
			m.Conv.AddPikoSteer(conv, conversations.PikoSteer{Session: "s1", Note: fmt.Sprintf("note-%d", n+1), Turn: "tn-a", After: "u2", At: at, Text: text})
		}
		return m, conv
	}
	listed := func(steers []string) []any {
		var out []any
		for n, text := range steers {
			out = append(out, map[string]any{"noteId": fmt.Sprintf("note-%d", n+1), "text": text})
		}
		return out
	}
	settle := func(t *testing.T, m *Module, conv string, d map[string]any, stage string, left int) {
		t.Helper()
		m.settleSteers(conv, detailOf(t, d), now)
		if u := unsentTexts(m, conv); len(u) > 0 {
			t.Fatalf("%s: cards %q (chat %v)", stage, u, order(m, conv))
		}
		if got := m.Conv.PikoSteers(conv); len(got) != left {
			t.Fatalf("%s: kept %+v, want %d", stage, got, left)
		}
	}
	nextTurn := []any{userItem("msg-c", "charlie"), lostItemText("msg-c", "done"), turnEnd("msg-c")}
	runningNext := []any{map[string]any{"kind": "user", "text": "charlie", "messageId": "msg-c", "turnId": "tn-c"}}
	for _, c := range []struct {
		name    string
		reply   string
		steers  []string
		stopped []any // the stopped turn in the history after the Stop
		listed  bool  // the idle detail lists the steers in steered[]
		after   []any // the history the next turn adds, once it ended
	}{
		{"a, stopped before the first word", "Stopped.", []string{"bravo"}, nil, true,
			append([]any{steer(1, "bravo")}, nextTurn...)},
		{"b, stopped while the reply is written", "eight words of a", []string{"bravo"},
			[]any{userItem("msg-a", "alpha"), lostItemText("msg-a", "eight words of a"), mark}, true,
			append([]any{steer(1, "bravo")}, nextTurn...)},
		{"c, stopped while a tool runs", "Stopped.", []string{"bravo"},
			[]any{userItem("msg-a", "alpha"), map[string]any{"kind": "tool_call"}, map[string]any{"kind": "tool_result", "text": "Exit code: -1"}, steer(1, "bravo"), mark}, false,
			nextTurn},
		{"d, two steers, stopped before the first word", "Stopped.", []string{"bravo", "delta"}, nil, true,
			append([]any{steer(1, "bravo"), steer(2, "delta")}, nextTurn...)},
	} {
		t.Run(c.name, func(t *testing.T) {
			left := len(c.steers)
			if !c.listed {
				left = 0 // c: landed in the stopped turn, in the history at once
			}
			// Right after the Stop: idle, no turnId.
			m, conv := chat(t, c.reply, c.steers, false)
			idle := map[string]any{"status": "idle", "history": h(c.stopped)}
			if c.listed {
				idle["steered"] = listed(c.steers)
			}
			settle(t, m, conv, idle, "idle after the Stop", left)
			// The next turn runs: piko writes its messages at its end.
			m, conv = chat(t, c.reply, c.steers, true)
			settle(t, m, conv, map[string]any{"status": "running", "turnId": "tn-c", "history": h(c.stopped, runningNext)}, "the next turn running", left)
			// The next turn ended, no frame heard.
			m, conv = chat(t, c.reply, c.steers, true)
			settle(t, m, conv, map[string]any{"status": "idle", "history": h(c.stopped, c.after)}, "after the next turn", 0)
		})
	}
	// The stopped turn's mark ends it: the same words given in the next
	// turn, after its first message, are not the steer, which piko lost.
	t.Run("the words after the next turn's head are not it", func(t *testing.T) {
		m, conv := chat(t, "eight words of a", []string{"bravo"}, true)
		stopped := []any{userItem("msg-a", "alpha"), lostItemText("msg-a", "eight words of a"), mark}
		later := []any{userItem("msg-c", "charlie"), lostItemText("msg-c", "on it"), steer(9, "bravo"), lostItemText("msg-c", "done"), turnEnd("msg-c")}
		m.settleSteers(conv, detailOf(t, map[string]any{"status": "idle", "history": h(stopped, later)}), now)
		if u := unsentTexts(m, conv); len(u) != 1 || u[0] != "bravo" {
			t.Fatalf("cards %q (chat %v)", u, order(m, conv))
		}
	})
}

// With the next message, a held-over steer lands ahead of it in the new
// turn, and its frame says so: user_note with "before" (the new message's
// id) and the new turn's id, while the steer's entry names the stopped
// turn. The newest entry of that session and note goes, as for a take-back.
func TestAHeldOverSteersFrameInTheNextTurnDropsIt(t *testing.T) {
	m, _ := pwModule(t, &fakePW{}, nil)
	conv := steerChat(m, unfinishedReply(), time.Now(), "bravo")
	c := m.Conv.Get(conv)
	turn := &pwTurn{m: m, convID: conv, id: "tn-c", link: c.PWCode, done: make(chan struct{})}
	// Without "before", a frame of another turn's note leaves it.
	turn.handle(jsonv.NewObject("type", "user_note", "noteId", "note-1", "messageId", "msg-x", "turnId", "tn-c"))
	if !m.Conv.HasPikoSteers(conv) {
		t.Fatalf("a frame without before dropped the stopped turn's steer")
	}
	turn.handle(jsonv.NewObject("type", "user_note", "noteId", "note-1", "messageId", "msg-s1", "before", "msg-c", "turnId", "tn-c"))
	if m.Conv.HasPikoSteers(conv) {
		t.Fatalf("kept after its frame in the next turn: %+v", m.Conv.PikoSteers(conv))
	}
}
