package conversations

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func httpGet(mux *http.ServeMux, path string) string {
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w.Body.String()
}

func listed(t *testing.T, s *Store) []string {
	t.Helper()
	var ids []string
	for _, c := range Sorted(s.List()) {
		ids = append(ids, c.ID)
	}
	return ids
}

// The list is by each chat's last turn, newest first. A chat kept before
// the last turn was is listed by its last message's time, else by when it
// changed, else by when it was made; a note is no turn.
func TestTheListIsByTheLastTurn(t *testing.T) {
	chat := func(id, created, updated, extra, msgs string) string {
		return `{"id":"` + id + `","title":"` + id + `","owner":"me","createdAt":"` + created + `","updatedAt":"` + updated + `"` + extra + `,"activeBranchId":null,"messages":[` + msgs + `]}`
	}
	msg := func(id, at string) string {
		return `{"id":"` + id + `","role":"user","content":"x","parentId":null,"timestamp":"` + at + `"}`
	}
	convs := "[" + strings.Join([]string{
		// Made in October, used yesterday.
		chat("october", "2026-10-01T00:00:00.000Z", "2026-12-26T11:00:00.000Z", "", msg("o1", "2026-10-01T00:00:00.000Z")+","+msg("o2", "2026-12-26T11:00:00.000Z")),
		// Made two days ago, never used.
		chat("empty", "2026-12-25T00:00:00.000Z", "2026-12-25T00:00:00.000Z", "", ""),
		// Used in November, renamed this morning and given a note since.
		chat("renamed", "2026-11-01T00:00:00.000Z", "2026-12-27T08:00:00.000Z", "", msg("r1", "2026-11-02T00:00:00.000Z")+","+msg("note-1", "2026-12-27T07:00:00.000Z")),
		// Made after the others, its last turn kept as such.
		chat("kept", "2026-12-27T06:00:00.000Z", "2026-12-27T09:30:00.000Z", `,"lastTurnAt":"2026-12-27T06:30:00.000Z"`, msg("k1", "2026-12-27T06:30:00.000Z")),
		// No message times and no change: by when it was made.
		chat("made", "2026-12-24T00:00:00.000Z", "", "", ""),
		// A time with an offset is read as the time it is (10:00 UTC), so
		// before October's chat though its text sorts after it.
		chat("offset", "2026-12-20T00:00:00.000Z", "2026-12-20T00:00:00.000Z", `,"lastTurnAt":"2026-12-26T12:00:00+02:00"`, ""),
	}, ",") + "]"
	s, mux := serve(t, convs, false)
	want := "kept,october,offset,empty,made,renamed"
	if got := strings.Join(listed(t, s), ","); got != want {
		t.Errorf("listed %s, want %s", got, want)
	}
	var ids []string
	for _, part := range strings.Split(httpGet(mux, "/api/chat/conversations"), `"id":"`)[1:] {
		ids = append(ids, part[:strings.Index(part, `"`)])
	}
	if got := strings.Join(ids, ","); got != want {
		t.Errorf("listing %s, want %s", got, want)
	}
}

// The listing says each chat's last turn, the same time it is listed by.
func TestTheListingSaysTheLastTurn(t *testing.T) {
	convs := `[{"id":"a","title":"a","owner":"me","createdAt":"2026-10-01T00:00:00.000Z","updatedAt":"2026-12-27T08:00:00.000Z","activeBranchId":null,"messages":[{"id":"m","role":"user","content":"x","parentId":null,"timestamp":"2026-12-26T09:00:00.000Z"}]}]`
	_, mux := serve(t, convs, false)
	r := httpGet(mux, "/api/chat/conversations")
	if !strings.Contains(r, `"lastTurnAt":"2026-12-26T09:00:00.000Z"`) {
		t.Errorf("listing %s", r)
	}
}

// A turn keeps its time as the chat's last turn; a rename and a note do
// not move it.
func TestATurnMovesAChatAndARenameDoesNot(t *testing.T) {
	s, _ := serve(t, "", false)
	at := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return at }
	a := s.Create(strp("A"), "me")
	at = at.Add(time.Minute)
	b := s.Create(strp("B"), "me")
	if got := strings.Join(listed(t, s), ","); got != b.ID+","+a.ID {
		t.Fatalf("before a turn: %s", got)
	}
	at = at.Add(time.Minute)
	s.RecordUserTurn(a.ID, "", "hello", nil, "me")
	if got := strings.Join(listed(t, s), ","); got != a.ID+","+b.ID {
		t.Errorf("after A's turn: %s", got)
	}
	if got := s.Get(a.ID).LastTurnAt; got != "2026-12-27T10:02:00.000Z" {
		t.Errorf("A's last turn %q", got)
	}
	at = at.Add(time.Minute)
	s.Rename(b.ID, strp("B2"))
	s.AppendNoteKind(b.ID, "", "a note")
	if got := strings.Join(listed(t, s), ","); got != a.ID+","+b.ID {
		t.Errorf("after B's rename and note: %s", got)
	}
	if got := s.Get(b.ID).LastTurnAt; got != "2026-12-27T10:01:00.000Z" {
		t.Errorf("B's last turn %q after a rename and a note, want when it was made", got)
	}
	at = at.Add(time.Minute)
	s.RecordAssistantTurn(b.ID, Message{ID: "r", Role: "assistant", Content: strp("hi"), Timestamp: iso(at)})
	if got := strings.Join(listed(t, s), ","); got != b.ID+","+a.ID {
		t.Errorf("after B's reply: %s", got)
	}
}

// Chats kept before the last turn was are not written again for it.
func TestOldChatsAreNotWrittenForTheLastTurn(t *testing.T) {
	convs := `[{"id":"a","title":"a","owner":"me","createdAt":"2026-10-01T00:00:00.000Z","updatedAt":"2026-10-02T00:00:00.000Z","activeBranchId":null,"messages":[]}]`
	s, mux := serve(t, convs, false)
	before, _ := os.ReadFile(s.file)
	httpGet(mux, "/api/chat/conversations")
	s.List()
	after, err := os.ReadFile(s.file)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) || strings.Contains(string(after), "lastTurnAt") {
		t.Errorf("written: %s", after)
	}
}

// A chat made from a session that has turns already is listed by its
// last one, not by when the chat was made.
func TestAChatTakenUpIsListedByItsLastTurn(t *testing.T) {
	s, _ := serve(t, "", false)
	at := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return at }
	made := s.Create(strp("made"), "me")
	at = at.Add(time.Hour)
	up := s.CreateWith(strp("up"), "me", []Message{{ID: "m1", Role: "user", Content: strp("x"), Timestamp: "2026-12-26T09:00:00.000Z"}}, &PWCodeLink{Site: "local", Session: "s1"})
	if got := s.Get(up.ID).LastTurnAt; got != "2026-12-26T09:00:00.000Z" {
		t.Errorf("last turn %q", got)
	}
	if got := strings.Join(listed(t, s), ","); got != made.ID+","+up.ID {
		t.Errorf("listed %s", got)
	}
}

// A chat used on an older version after a roll back kept its lastTurnAt
// while its messages went on: it is listed by the later of the two.
func TestAChatUsedAfterARollBackIsListedByItsLatestMessage(t *testing.T) {
	convs := `[` +
		`{"id":"rolled","title":"rolled","owner":"me","createdAt":"2026-10-01T00:00:00.000Z","updatedAt":"2026-12-27T09:00:00.000Z","lastTurnAt":"2026-12-01T00:00:00.000Z","activeBranchId":null,"messages":[` +
		`{"id":"m1","role":"user","content":"x","parentId":null,"timestamp":"2026-12-01T00:00:00.000Z"},` +
		`{"id":"m2","role":"user","content":"y","parentId":"m1","timestamp":"2026-12-27T09:00:00.000Z"},` +
		`{"id":"note-1","role":"assistant","content":"n","parentId":"m2","timestamp":"2026-12-27T11:00:00.000Z"}]},` +
		`{"id":"other","title":"other","owner":"me","createdAt":"2026-12-20T00:00:00.000Z","updatedAt":"2026-12-27T08:00:00.000Z","lastTurnAt":"2026-12-27T08:00:00.000Z","activeBranchId":null,"messages":[]}]`
	s, mux := serve(t, convs, false)
	if got := strings.Join(listed(t, s), ","); got != "rolled,other" {
		t.Errorf("listed %s", got)
	}
	if r := httpGet(mux, "/api/chat/conversations"); !strings.Contains(r, `"lastTurnAt":"2026-12-27T09:00:00.000Z"`) {
		t.Errorf("listing %s", r)
	}
}

// A message a chat's session took in a terminal, seen on the feed its page
// follows, moves the chat's last turn and nothing else; for another
// session (the chat went on in a new one) it moves nothing.
func TestATurnSeenInTheSessionMovesTheChat(t *testing.T) {
	s, _ := serve(t, "", false)
	at := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return at }
	a := s.CreateWith(strp("A"), "me", []Message{{ID: "m1", Role: "user", Content: strp("x"), Timestamp: "2026-12-27T09:00:00.000Z"}}, &PWCodeLink{Site: "local", Session: "s1"})
	at = at.Add(time.Minute)
	b := s.Create(strp("B"), "me")
	if got := strings.Join(listed(t, s), ","); got != b.ID+","+a.ID {
		t.Fatalf("before: %s", got)
	}
	at = at.Add(time.Hour)
	if _, now := s.PikoTurnSeen(a.ID, "s2"); now != "" {
		t.Error("another session moved the chat")
	}
	if was, now := s.PikoTurnSeen(a.ID, "s1"); now == "" || was == now {
		t.Fatal("the chat's session did not move it")
	}
	c := s.Get(a.ID)
	if c.LastTurnAt != "2026-12-27T11:01:00.000Z" || c.LastTurn() != c.LastTurnAt || len(c.Messages) != 1 {
		t.Errorf("last turn %q (%q), %d messages", c.LastTurnAt, c.LastTurn(), len(c.Messages))
	}
	if got := strings.Join(listed(t, s), ","); got != a.ID+","+b.ID {
		t.Errorf("after: %s", got)
	}
	at = at.Add(-time.Hour)
	if _, now := s.PikoTurnSeen(a.ID, "s1"); now != "" || s.Get(a.ID).LastTurnAt != "2026-12-27T11:01:00.000Z" {
		t.Error("an earlier time moved the last turn back")
	}
}

// A turn of a chat's session that ended while no page followed it, as a
// read of the session says it, moves the chat's last turn to when it
// ended: forward only, never past now, and only on the chat's session.
func TestATurnEndedInTheSessionMovesTheChatToItsEnd(t *testing.T) {
	s, _ := serve(t, "", false)
	at := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return at }
	a := s.CreateWith(strp("A"), "me", nil, &PWCodeLink{Site: "local", Session: "s1"})
	at = at.Add(2 * time.Hour)
	ended := time.Date(2026, 12, 27, 11, 30, 0, 0, time.UTC)
	if s.PikoTurnAt(a.ID, "s2", ended) {
		t.Error("another session moved the chat")
	}
	if !s.PikoTurnAt(a.ID, "s1", ended) || s.Get(a.ID).LastTurnAt != "2026-12-27T11:30:00.000Z" {
		t.Fatalf("last turn %q, want when the turn ended", s.Get(a.ID).LastTurnAt)
	}
	if s.PikoTurnAt(a.ID, "s1", ended.Add(-time.Minute)) || s.Get(a.ID).LastTurnAt != "2026-12-27T11:30:00.000Z" {
		t.Errorf("an earlier end moved the last turn back: %q", s.Get(a.ID).LastTurnAt)
	}
	if !s.PikoTurnAt(a.ID, "s1", at.Add(time.Hour)) || s.Get(a.ID).LastTurnAt != "2026-12-27T12:00:00.000Z" {
		t.Errorf("an end to come: %q, want now", s.Get(a.ID).LastTurnAt)
	}
}
