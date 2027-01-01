package chat

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// The turns of a session's history that ended, and the piko message each
// one's reply answers: the turn's last message, named by its last word
// (its end, its error, the mark of its stop, else its last reply). A turn
// whose replies name a message this history does not hold (one piko
// compacted, a session continued from another by a fork or a restart)
// answers nothing; a turn still running is not there.
func TestTheTurnsThatEndedAndWhatTheyAnswer(t *testing.T) {
	history := historyOf(t,
		userItem("msg_A", "take 15s alpha one"),
		lostItemText("msg_A", "first"),
		userItem("msg_B", "bravo two"),
		map[string]any{"kind": "tool_call", "toolName": "mcp__studio__search_kb", "toolArgs": "{}", "callId": "c1", "replyId": "msg_B"},
		map[string]any{"kind": "tool_result", "text": "notes.md", "callId": "c1", "replyId": "msg_B"},
		lostItemText("msg_B", "Hello."),
		turnEnd("msg_B"),
		userItem("msg_D", "model fails"),
		errorItem("msg_D"),
		turnEnd("msg_D"),
		userItem("msg_E", "take 2s first"),
		lostItemText("msg_E", "Answer"),
		userItem("msg_F", "steered slow"),
		stopMark("msg_F"),
		map[string]any{"kind": "compaction", "text": "summary"},
		lostItemText("msg_X", "from before the compaction"),
		turnEnd("msg_X"),
		userItem("msg_G", "after"),
		lostItemText("msg_Z", "a reply of another session's"),
		turnEnd("msg_Z"),
		userItem("msg_H", "last"),
		lostItemText("msg_H", "the last reply"),
		turnEnd("msg_H"),
		userItem("msg_R", "running"),
		map[string]any{"kind": "assistant", "text": "writing", "turnId": "tn-9", "replyId": "msg_R"},
	)
	got := ""
	for _, tn := range pikoEndedTurns(history, "tn-9") {
		got += fmt.Sprintf("[%s %q %q %v %d %v]", tn.answers(), tn.reply, tn.failed, tn.stopped, len(tn.tools), tn.last)
	}
	want := `[msg_B "Hello." "" false 1 false]` +
		`[msg_D "" "model endpoint answered 500" false 0 false]` +
		`[msg_F "Answer" "" true 0 false]` +
		`[ "a reply of another session's" "" false 0 false]` +
		`[msg_H "the last reply" "" false 0 false]`
	if got != want {
		t.Errorf("turns\n%s\nwant\n%s", got, want)
	}
	// Idle, the last turn is the session's last.
	idle := history[:len(history)-2]
	ts := pikoEndedTurns(idle, "")
	if n := len(ts); n == 0 || !ts[n-1].last || ts[n-2].last {
		t.Errorf("idle: %+v", ts)
	}
	// A message after the last end: the turn is not the session's last.
	more := append(append([]any{}, idle...), historyOf(t, userItem("msg_S", "waiting"))...)
	if ts := pikoEndedTurns(more, ""); ts[len(ts)-1].last {
		t.Error("a turn with a message after it is the last")
	}
}

// A kept reply is written when the session says: its last activity for
// its last turn, else a moment after the message it answers; never before
// that message, never later than now.
func TestWhenAKeptReplyWasWritten(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	iso := func(t time.Time) string { return t.Format("2006-01-02T15:04:05.000Z") }
	asked := iso(now.Add(-time.Hour))
	for _, c := range []struct {
		name      string
		last      bool
		asked, at string
		want      string
	}{
		{"the session's last turn", true, asked, iso(now.Add(-50 * time.Minute)), iso(now.Add(-50 * time.Minute))},
		{"an earlier turn", false, asked, iso(now.Add(-50 * time.Minute)), iso(now.Add(-time.Hour + replyAfter))},
		{"the session's time before the message", true, asked, iso(now.Add(-2 * time.Hour)), asked},
		{"the session's time later than now", true, asked, iso(now.Add(time.Hour)), iso(now)},
		{"no session time", true, asked, "", iso(now.Add(-time.Hour + replyAfter))},
		{"a message just now", false, iso(now), "", iso(now)},
		{"nothing known", false, "", "", iso(now)},
	} {
		if got := recoveredAt(pikoEnded{last: c.last}, c.asked, c.at, now); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

// What is kept for a turn, as the Studio keeps one it followed.
func TestAKeptReplyIsWhatTheTurnGave(t *testing.T) {
	r, ok := pikoRecovered(pikoEnded{reply: "Hello.", tools: []conversations.Part{{Kind: "tool_call", Name: "search_kb", Status: "ok"}}}, "m1")
	if !ok || r.Text() != "Hello." || *r.Model != "piko · m1" || r.Reasoning != "piko ran 1 tool call." || r.FinishReason != "stop" || len(r.Parts) != 1 {
		t.Errorf("a reply: %+v", r)
	}
	r, ok = pikoRecovered(pikoEnded{failed: "refused"}, "")
	if !ok || r.Text() != PikoUnfinished+"refused" || r.FinishReason != UnfinishedReason || *r.Model != "piko" {
		t.Errorf("an error: %+v", r)
	}
	r, ok = pikoRecovered(pikoEnded{reply: "Half", failed: "refused"}, "m1")
	if !ok || r.Text() != "Half" || r.FinishReason != UnfinishedReason || r.Reasoning != PikoUnfinished+"refused" {
		t.Errorf("an error after words: %+v", r)
	}
	r, ok = pikoRecovered(pikoEnded{stopped: true}, "m1")
	if !ok || r.Text() != "Stopped." || r.FinishReason != "stop" {
		t.Errorf("stopped: %+v", r)
	}
	if _, ok := pikoRecovered(pikoEnded{}, "m1"); ok {
		t.Error("a turn that gave nothing gave a reply")
	}
}

// catchUpChat is a chat on s1 for catchUp: "first" (msg-f) answered, then
// "alpha" (msg-a, or no id where ids is false) with no reply, sent at sent.
func catchUpChat(m *Module, sent time.Time, ids bool) string {
	return lostChatIDs(m, nil, sent.Add(-time.Hour), sent, ids)
}

func idleDetail(at time.Time, history ...any) map[string]any {
	return map[string]any{"status": "idle", "updatedAt": at.UTC().Format(time.RFC3339Nano), "history": history}
}

func repliesOf(m *Module, conv, to string) []conversations.Message {
	var out []conversations.Message
	for _, x := range m.Conv.Get(conv).Messages {
		if x.Role == "assistant" && x.ParentID != nil && *x.ParentID == to {
			out = append(out, x)
		}
	}
	return out
}

// Opened after its window closed as piko wrote: the reply piko finished is
// kept once, under the message it answers, at the session's time; the chat
// no longer says no reply was saved, and the turn is not taken as one piko
// kept nothing of.
func TestAReplyPikoFinishedAloneIsKeptWhenTheChatIsOpened(t *testing.T) {
	sent := time.Now().Add(-10 * time.Minute)
	first := []any{userItem("msg-f", "first"), lostItemText("msg-f", "an answer"), turnEnd("msg-f")}
	f := &fakePW{detail: idleDetail(sent.Add(time.Minute), append(first, userItem("msg-a", "alpha"), lostItemText("msg-a", "the reply piko finished"), turnEnd("msg-a"))...)}
	m, base := pwModule(t, f, nil)
	conv := catchUpChat(m, sent, true)
	for range 2 {
		if code, _, _ := send(t, http.MethodGet, base+"/api/code/machines/"+directMachine+"/sessions/s1", ""); code != 200 {
			t.Fatalf("the view's read: %d", code)
		}
		settle(m)
		m.pw.mu.Lock()
		m.pw.filled = nil
		m.pw.mu.Unlock()
	}
	got := repliesOf(m, conv, "u2")
	if len(got) != 1 || got[0].Text() != "the reply piko finished" || !conversations.IsRecoveredReply(got[0].ID) || got[0].Timestamp != sent.Add(time.Minute).UTC().Format("2006-01-02T15:04:05.000Z") {
		t.Fatalf("replies %+v", got)
	}
	if unsentNow(m, conv, "u2") {
		t.Error("kept as not sent")
	}
	for _, x := range m.Conv.WithUnanswered(m.Conv.Get(conv)).Messages {
		if x.Error != "" {
			t.Errorf("%s says %q", x.ID, x.Error)
		}
	}
	if st := lastReply(m.Conv.Get(conv)); !st.Recovered || st.ID != got[0].ID {
		t.Errorf("the chat's last reply: %+v", st)
	}
}

// The tester's case: closed as piko wrote, then the next turn sent and
// answered, the chat marked filled. Opened, it is read once more for the
// reply in the middle, which is kept in its place; a chat whose session
// has no reply for its message is marked read, and not read for it again.
func TestAFilledChatMissingAReplyIsReadOnceMore(t *testing.T) {
	sent := time.Now().Add(-10 * time.Minute)
	first := []any{userItem("msg-f", "first"), lostItemText("msg-f", "an answer"), turnEnd("msg-f")}
	for _, c := range []struct {
		name    string
		history []any
		kept    bool
	}{
		{"piko has the reply", append(append([]any{}, first...), userItem("msg-a", "alpha"), lostItemText("msg-a", "alpha's reply"), turnEnd("msg-a"), userItem("msg-b", "bravo"), lostItemText("msg-b", "bravo's reply"), turnEnd("msg-b")), true},
		{"piko has none", append(append([]any{}, first...), userItem("msg-a", "alpha"), turnEnd("msg-a"), userItem("msg-b", "bravo"), lostItemText("msg-b", "bravo's reply"), turnEnd("msg-b")), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fakePW{detail: idleDetail(sent.Add(3*time.Minute), c.history...)}
			m, _ := pwModule(t, f, nil)
			conv := catchUpChat(m, sent, true)
			piko := "piko · m1"
			m.Conv.RecordUserTurn(conv, "u3", "bravo", sp("u2"), "")
			m.Conv.MarkPikoTurn(conv, "u3", conversations.PikoMark{Message: "msg-b"})
			m.Conv.RecordReply(conv, conversations.Message{ID: "a3", Role: "assistant", Content: sp("bravo's reply"), ParentID: sp("u3"), Model: &piko, HasModel: true, Timestamp: nowISO()})
			m.Conv.UpdatePWCode(conv, "s1", func(l *conversations.PWCodeLink) { l.MarkFilled("a3") })
			if c := m.Conv.Get(conv); !c.PikoFilled() || !c.LacksPikoReply() {
				t.Fatal("set up")
			}
			m.fillOnTranscript(m.Conv.Get(conv), pwSites().Daemon.Local())
			settle(m)
			want := "first | an answer | alpha | bravo | bravo's reply"
			if c.kept {
				want = "first | an answer | alpha | alpha's reply | bravo | bravo's reply"
			}
			if got, beside := thread(m, conv); got != want || beside != 0 {
				t.Fatalf("chat %q (%d beside), want %q", got, beside, want)
			}
			after := m.Conv.Get(conv)
			if after.LacksPikoReply() || !after.PikoFilled() {
				t.Errorf("lacks %v, filled %v", after.LacksPikoReply(), after.PikoFilled())
			}
			// Opened again, it is not read.
			m.pw.mu.Lock()
			m.pw.filled = nil
			m.pw.mu.Unlock()
			n, _ := f.took()
			m.fillOnTranscript(after, pwSites().Daemon.Local())
			settle(m)
			if again, paths := f.took(); again != n {
				t.Errorf("read again: %v", paths[n:])
			}
		})
	}
}

// Nothing is kept where piko's ids do not join the two: a chat of before
// them, whose words are the same as the session's; a reply that names a
// message the session's history does not hold (a turn piko compacted, a
// session continued in another); a session not read. Nor while the Studio
// follows a turn of the chat's.
func TestNoReplyIsKeptWithoutPikosIDs(t *testing.T) {
	sent := time.Now().Add(-10 * time.Minute)
	first := []any{userItem("msg-f", "first"), lostItemText("msg-f", "an answer"), turnEnd("msg-f")}
	with := func(more ...any) map[string]any {
		return idleDetail(sent.Add(time.Minute), append(append([]any{}, first...), more...)...)
	}
	for _, c := range []struct {
		name   string
		detail map[string]any
		ids    bool
		fail   bool
		follow bool
	}{
		{"a chat of before piko's ids", with(userItem("msg-a", "alpha"), lostItemText("msg-a", "a reply"), turnEnd("msg-a")), false, false, false},
		{"a turn piko compacted", with(map[string]any{"kind": "compaction", "text": "summary"}, lostItemText("msg-a", "a reply"), turnEnd("msg-a")), true, false, false},
		{"compacted, after a message of its own", with(userItem("msg-c", "go on"), map[string]any{"kind": "compaction", "text": "summary"}, lostItemText("msg-a", "a reply"), turnEnd("msg-a")), true, false, false},
		{"a session continued from another", idleDetail(sent, userItem("msg-n", "in the new session"), lostItemText("msg-a", "the old session's reply"), turnEnd("msg-a")), true, false, false},
		{"the session not read", with(userItem("msg-a", "alpha"), lostItemText("msg-a", "a reply"), turnEnd("msg-a")), true, true, false},
		{"a turn the Studio follows", with(userItem("msg-a", "alpha"), lostItemText("msg-a", "a reply"), turnEnd("msg-a")), true, false, true},
		{"the session running the turn", map[string]any{"status": "running", "turnId": "tn-5", "history": append(append([]any{}, first...), userItem("msg-a", "alpha"), map[string]any{"kind": "assistant", "text": "writing", "turnId": "tn-5", "replyId": "msg-a"})}, true, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fakePW{detail: c.detail}
			if c.fail {
				f.routes = map[string]http.HandlerFunc{"GET /v1/sessions/s1": func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }}
			}
			m, _ := pwModule(t, f, nil)
			conv := catchUpChat(m, sent, c.ids)
			if c.follow {
				m.pw.mu.Lock()
				m.pw.turns = map[string][]*pwTurn{conv: {{convID: conv}}}
				m.pw.mu.Unlock()
			}
			m.fillOnTranscript(m.Conv.Get(conv), pwSites().Daemon.Local())
			settle(m)
			if got := repliesOf(m, conv, "u2"); len(got) != 0 {
				t.Fatalf("kept %+v", got)
			}
			if c.fail && !m.Conv.Get(conv).LacksPikoReply() {
				t.Error("a session not read marked the chat read")
			}
		})
	}
}

// As the server starts, without sign-in, a chat that lacks a reply is read
// and kept whole; with sign-in, piko runs as each person, and nothing is
// read before they open the chat.
func TestAReplyIsKeptAsTheServerStarts(t *testing.T) {
	sent := time.Now().Add(-10 * time.Minute)
	history := []any{userItem("msg-f", "first"), lostItemText("msg-f", "an answer"), turnEnd("msg-f"), userItem("msg-a", "alpha"), lostItemText("msg-a", "kept at start"), turnEnd("msg-a")}
	for _, signIn := range []bool{false, true} {
		t.Run(fmt.Sprint("sign-in ", signIn), func(t *testing.T) {
			f := &fakePW{detail: idleDetail(sent.Add(time.Minute), history...)}
			m, _ := pwModule(t, f, nil)
			conv := catchUpChat(m, sent, true)
			other := m.Conv.CreateWith(nil, "", nil, nil).ID
			if signIn {
				m.A.Cfg.Auth.JWKSURL = "http://127.0.0.1:1/jwks"
			}
			n, _ := f.took()
			m.catchUpAtStart(context.Background())
			got := repliesOf(m, conv, "u2")
			if signIn {
				if again, paths := f.took(); len(got) != 0 || again != n {
					t.Errorf("with sign-in: kept %d, asked %v", len(got), paths[n:])
				}
				return
			}
			if len(got) != 1 || got[0].Text() != "kept at start" {
				t.Fatalf("kept %+v", got)
			}
			if m.Conv.Get(other) == nil {
				t.Error("another chat went")
			}
			// Started again, the chat lacks nothing and is not read.
			m.pw.mu.Lock()
			m.pw.filled = nil
			m.pw.mu.Unlock()
			n, _ = f.took()
			m.catchUpAtStart(context.Background())
			if again, paths := f.took(); again != n {
				t.Errorf("read again: %v", paths[n:])
			}
		})
	}
}

// The turn ending as the chat is sent to keeps the replies of the turns
// before it, and not its own, which its end keeps.
func TestATurnsEndKeepsTheRepliesBeforeIt(t *testing.T) {
	sent := time.Now().Add(-10 * time.Minute)
	history := []any{userItem("msg-f", "first"), lostItemText("msg-f", "an answer"), turnEnd("msg-f"),
		userItem("msg-a", "alpha"), lostItemText("msg-a", "alpha's reply"), turnEnd("msg-a"),
		userItem("msg-b", "bravo"), lostItemText("msg-b", "bravo's reply"), turnEnd("msg-b")}
	f := &fakePW{}
	m, _ := pwModule(t, f, nil)
	conv := catchUpChat(m, sent, true)
	m.Conv.RecordUserTurn(conv, "u3", "bravo", sp("u2"), "")
	m.Conv.MarkPikoTurn(conv, "u3", conversations.PikoMark{Message: "msg-b"})
	d := idleDetail(sent.Add(time.Minute), history...)
	v, _ := jsonv.Decode([]byte(mustJSON(d)))
	if n := m.catchUp(conv, "s1", v, &ownTurn{first: "u3", piko: "msg-b"}, "u3"); n != 1 {
		t.Fatalf("kept %d", n)
	}
	if got := repliesOf(m, conv, "u3"); len(got) != 0 {
		t.Errorf("its own reply kept: %+v", got)
	}
	if got := repliesOf(m, conv, "u2"); len(got) != 1 || got[0].Text() != "alpha's reply" {
		t.Errorf("the earlier reply: %+v", got)
	}
	// Its id not heard: the turn is its first message's still.
	conv2 := catchUpChat(m, sent, true)
	m.Conv.RecordUserTurn(conv2, "u3", "bravo", sp("u2"), "")
	m.Conv.MarkPikoTurn(conv2, "u3", conversations.PikoMark{Message: "msg-b"})
	m.catchUp(conv2, "s1", v, &ownTurn{first: "u3"}, "u3")
	if got := repliesOf(m, conv2, "u3"); len(got) != 0 {
		t.Errorf("its own reply kept, its id not heard: %+v", got)
	}
}

// A long session costs one pass over its history: 20,000 items.
func TestALongSessionIsReadInOnePass(t *testing.T) {
	var items []map[string]any
	for n := 0; len(items) < 20000; n++ {
		id := fmt.Sprintf("msg-%d", n)
		items = append(items, userItem(id, "question "+id), lostItemText(id, strings.Repeat("an answer ", 20)), turnEnd(id))
	}
	history := historyOf(t, items...)
	f := &fakePW{}
	m, _ := pwModule(t, f, nil)
	var msgs []conversations.Message
	var parent *string
	for n := 0; n*3 < len(items); n++ {
		id := fmt.Sprintf("u%d", n)
		msgs = append(msgs, conversations.Message{ID: id, Role: "user", Content: sp("q"), ParentID: parent, Timestamp: nowISO(), PikoMessage: fmt.Sprintf("msg-%d", n)})
		parent = sp(id)
		if n%2 == 0 {
			msgs = append(msgs, conversations.Message{ID: "a" + id, Role: "assistant", Content: sp("a"), ParentID: parent, Timestamp: nowISO()})
			parent = sp("a" + id)
		}
	}
	conv := m.Conv.CreateWith(nil, "", msgs, &conversations.PWCodeLink{Site: "local", Session: "s1"}).ID
	d := map[string]any{"status": "idle", "history": history}
	v, _ := jsonv.Decode([]byte(mustJSON(d)))
	began := time.Now()
	turns := pikoEndedTurns(jsonv.Arr(jsonv.Path(v, "history")), "")
	parsed := time.Since(began)
	began = time.Now()
	kept := m.catchUp(conv, "s1", v, nil, "")
	all := time.Since(began)
	began = time.Now()
	again := m.catchUp(conv, "s1", v, nil, "")
	none := time.Since(began)
	t.Logf("%d items, %d turns: read in %v; matched and %d kept in %v; read again, %d kept in %v", len(items), len(turns), parsed, kept, all, again, none)
	if again != 0 {
		t.Errorf("kept %d again", again)
	}
	if kept != len(turns)/2 {
		t.Errorf("kept %d of %d", kept, len(turns)/2)
	}
	if parsed > 2*time.Second {
		t.Errorf("read in %v", parsed)
	}
}

// As the server starts, a daemon that takes a read and never answers is
// asked once: its other chats catch up as they are opened. One that
// answers with an error is asked for each chat.
func TestASilentDaemonIsAskedOnceAsTheServerStarts(t *testing.T) {
	was := startRead
	startRead = 300 * time.Millisecond
	t.Cleanup(func() { startRead = was })
	sent := time.Now().Add(-10 * time.Minute)
	for _, c := range []struct {
		name   string
		answer func(w http.ResponseWriter, r *http.Request)
		asked  int
	}{
		{"silent", func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, 1},
		{"an error", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fakePW{routes: map[string]http.HandlerFunc{"GET /v1/sessions/s1": c.answer, "GET /v1/sessions/s2": c.answer}}
			m, _ := pwModule(t, f, nil)
			one := catchUpChat(m, sent, true)
			two := catchUpChat(m, sent, true)
			m.Conv.UpdatePWCode(two, "s1", func(l *conversations.PWCodeLink) { l.Session = "s2" })
			n, _ := f.took()
			m.catchUpAtStart(context.Background())
			_, paths := f.took()
			asked := 0
			for _, p := range paths[n:] {
				if p == "GET /v1/sessions/s1" || p == "GET /v1/sessions/s2" {
					asked++
				}
			}
			if asked != c.asked {
				t.Errorf("asked %d times, want %d: %v", asked, c.asked, paths[n:])
			}
			for _, conv := range []string{one, two} {
				if !m.Conv.Get(conv).LacksPikoReply() {
					t.Errorf("%s marked read", conv)
				}
			}
		})
	}
}
