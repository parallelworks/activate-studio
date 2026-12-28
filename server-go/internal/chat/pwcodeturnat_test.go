package chat

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// historyEnded is a session's history as piko v8.6.0 gives it, with its
// last turn ended at ended: a message of the person's, the reply, and the
// turn's end, which is the only item that says a time.
func historyEnded(ended time.Time) []any {
	return []any{
		map[string]any{"kind": "user", "text": "alpha one", "messageId": "msg_1", "replyId": "msg_1"},
		map[string]any{"kind": "assistant", "text": "echo: alpha one", "replyId": "msg_1"},
		map[string]any{"kind": "turn_end", "turnEnd": map[string]any{"durationMs": 15, "endedAt": ended.Add(-time.Hour).Format(time.RFC3339Nano)}, "replyId": "msg_1"},
		map[string]any{"kind": "user", "text": "typed in a terminal", "messageId": "msg_2", "replyId": "msg_2"},
		map[string]any{"kind": "assistant", "text": "echo: typed in a terminal", "replyId": "msg_2"},
		map[string]any{"kind": "turn_end", "turnEnd": map[string]any{"durationMs": 19, "endedAt": ended.Format(time.RFC3339Nano)}, "replyId": "msg_2"},
	}
}

// A turn typed into the chat's session in a terminal while the Studio was
// closed: no feed passed it. As the chat is opened, the page's read of the
// session moves the chat's last turn to when that turn ended, not to when
// it was opened; a session whose last turn ended earlier moves nothing.
func TestOpeningAChatTakesItsSessionsLastTurnEnd(t *testing.T) {
	f := &fakePW{}
	b := newFeedBed(t, f)
	made := b.lastTurnOf(t)
	time.Sleep(60 * time.Millisecond)
	ended := time.Now().Add(-20 * time.Millisecond).UTC().Truncate(time.Millisecond)
	f.mu.Lock()
	f.detail = map[string]any{"history": historyEnded(ended)}
	f.mu.Unlock()
	time.Sleep(30 * time.Millisecond)
	if code, _, _ := send(t, http.MethodGet, b.base+"/api/code/machines/"+directMachine+"/sessions/s1", ""); code != 200 {
		t.Fatalf("the page's read of the session: %d", code)
	}
	if at := b.lastTurnOf(t); !at.Equal(ended) {
		t.Fatalf("last turn %s; want the end of the session's last turn %s (made %s)", at, ended, made)
	}
	f.mu.Lock()
	f.detail = map[string]any{"history": historyEnded(made.Add(-time.Hour))}
	f.mu.Unlock()
	send(t, http.MethodGet, b.base+"/api/code/machines/"+directMachine+"/sessions/s1", "")
	if at := b.lastTurnOf(t); !at.Equal(ended) {
		t.Errorf("an earlier end moved the last turn to %s", at)
	}
}

// eventually is f true within two seconds.
func eventually(f func() bool) bool {
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if f() {
			return true
		}
	}
	return f()
}

// The Studio was closed while the chat went on in a terminal, and the page
// opens it fresh: by its transcript, which passes through the Studio, and
// a feed from the transcript's last frame, which replays nothing. The
// chat's last turn becomes the end of the session's last turn, as the
// transcript's tail says it, read on its way to the page.
func TestOpeningAChatByItsTranscriptTakesItsLastTurnEnd(t *testing.T) {
	f := &fakePW{}
	b := newFeedBed(t, f)
	time.Sleep(60 * time.Millisecond)
	ended := time.Now().Add(-20 * time.Millisecond).UTC().Truncate(time.Millisecond)
	time.Sleep(30 * time.Millisecond)
	f.mu.Lock()
	f.routes = map[string]http.HandlerFunc{"GET /v1/sessions/s1/transcript": func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// The tail first, as piko writes it (writeTailFirst).
		tail, _ := json.Marshal(map[string]any{"id": "s1", "history": historyEnded(ended), "lastSeq": 9})
		w.Write([]byte(`{"tail":` + string(tail) + `,"older":[]}`))
	}}
	f.mu.Unlock()
	code, body, _ := send(t, http.MethodGet, b.base+"/api/code/machines/"+directMachine+"/sessions/s1/transcript", "")
	if b, _ := json.Marshal(body); code != 200 || !strings.Contains(string(b), "typed in a terminal") {
		t.Fatalf("the transcript: %d %s", code, body)
	}
	if !eventually(func() bool { return b.lastTurnOf(t).Equal(ended) }) {
		t.Fatalf("last turn %s; want the end of the session's last turn %s", b.lastTurnOf(t), ended)
	}
}

// A page comes back to the chat and opens the feed from the last frame it
// had: the daemon replays the turn typed in the terminal meanwhile, its
// message and its end. The chat's last turn is when that turn ended, not
// when the chat was opened.
func TestAReplayedTurnMovesTheChatToItsEndNotToItsOpening(t *testing.T) {
	was := replaySlack
	replaySlack = 100 * time.Millisecond
	t.Cleanup(func() { replaySlack = was })
	f := &fakePW{}
	b := newFeedBed(t, f)
	time.Sleep(60 * time.Millisecond)
	ended := time.Now().UTC().Truncate(time.Millisecond)
	f.mu.Lock()
	f.add(map[string]any{"type": "user_message", "content": "typed in a terminal", "messageId": "msg_2", "turnId": "tn2"})
	f.add(map[string]any{"type": "done", "content": "echo: typed in a terminal", "turnId": "tn2", "turnEnd": map[string]any{"durationMs": 19, "endedAt": ended.Format(time.RFC3339Nano)}})
	f.mu.Unlock()
	time.Sleep(400 * time.Millisecond)
	if got := b.open(t, "p1", "0"); len(got) != 2 {
		t.Fatalf("frames %v", got)
	}
	if at := b.lastTurnOf(t); !at.Equal(ended) {
		t.Fatalf("last turn %s; want when the replayed turn ended, %s", at, ended)
	}
}
