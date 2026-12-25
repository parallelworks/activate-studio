package chat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/harness"
)

// alsoAs has f answer for session id as it does for s1, with url as its
// address; the next session it makes is id.
func alsoAs(f *fakePW, id, url string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.routes == nil {
		f.routes = map[string]http.HandlerFunc{}
	}
	f.routes["POST /v1/sessions"] = serveAs("application/json", `{"id":"`+id+`","status":"idle"}`)
	f.routes["GET /v1/sessions/"+id+"/state"] = serveAs("application/json", `{"remoteUrl":"`+url+`","model":"m1"}`)
	for _, route := range []string{"GET ", "GET /events", "GET /mcp", "POST /messages"} {
		method, rest, _ := strings.Cut(route, " ")
		f.routes[method+" /v1/sessions/"+id+rest] = func(w http.ResponseWriter, r *http.Request) {
			r.URL.Path = "/v1/sessions/s1" + rest
			f.ServeHTTP(w, r)
		}
	}
}

func sayIn(t *testing.T, base, machine, session, text string) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"text": text})
	if code, out, _ := send(t, http.MethodPost, base+"/api/code/machines/"+machine+"/sessions/"+session+"/messages", string(b)); code != 200 {
		t.Fatalf("%q: %d %v", text, code, out)
	}
}

func lastSent(f *fakePW) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.messages) == 0 {
		return ""
	}
	return f.messages[len(f.messages)-1]
}

// A new session on the chat's machine has seen none of the chat, whatever
// the one before it was still owed, and the next message brings it all,
// from the session's view too.
func TestANewSessionIsGivenTheWholeChat(t *testing.T) {
	for _, c := range []struct {
		name       string
		owed, view bool
	}{
		{"through the Studio", false, false},
		{"through the Studio, the last one owed turns", true, false},
		{"from the view", false, true},
		{"from the view, the last one owed turns", true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			remote := &fakePW{script: helloTurn, detail: map[string]any{"history": earlierTurns, "workspace": "/home/me/solver"}}
			m, base, _, _ := relayModule(t, &fakePW{}, remote)
			id := relayedChat(t, base)
			was := m.Conv.Get(id).PWCode
			m.Conv.RecordUserTurn(id, "u8", "What is the budget?", sp(was.LastMessage), "")
			m.Conv.RecordAssistantTurn(id, conversations.Message{ID: "a8", Role: "assistant", Content: sp("Nine."), ParentID: sp("u8")})
			if c.owed {
				relink(m, id, func(l *conversations.PWCodeLink) {
					l.Owed = &conversations.PWCodeOwed{After: was.LastMessage, Upto: "a8"}
				})
			}
			alsoAs(remote, "s2", "")
			if code, out, _ := send(t, http.MethodPost, base+"/api/chat/pwcode/"+id+"/new-session", `{}`); code != 200 || out["session"] != "s2" {
				t.Fatalf("new session: %d %v", code, out)
			}
			if c.view {
				sayIn(t, base, "m2", "s2", "go on")
			} else {
				post(t, base, map[string]any{"conversationId": id, "userMessageId": "u9", "parentMessageId": "a8",
					"messages": []any{map[string]any{"role": "user", "content": "go on"}}})
			}
			const earlier = "why does the build fail?"
			got := lastSent(remote)
			if !strings.Contains(got, earlier) || !strings.Contains(got, "What is the budget?") || !strings.Contains(got, "before you joined it") || !strings.Contains(got, "go on") {
				t.Errorf("sent %q, want the chat from %q on", got, earlier)
			}
			until(t, "the turn to end", func() bool { return !m.following(id) })
			if l := m.Conv.Get(id).PWCode; l.Owed != nil {
				t.Errorf("still owed: %+v", l.Owed)
			}
		})
	}
}

// The session a clear made is another one: the chat's link to it is at its
// own address, and it has been told of neither the chat's scope nor, on
// another machine, the Studio.
func TestAClearedSessionIsTheNewOne(t *testing.T) {
	t.Run("the Studio's own machine", func(t *testing.T) {
		f := &fakePW{script: helloTurn}
		m, base := pwModule(t, f, nil)
		id := owing(t, m, base)
		say(t, base, directMachine, "spend it")
		until(t, "the turn to end", func() bool { return !m.following(id) })
		f.mu.Lock()
		f.detail = map[string]any{"workspace": "/w"}
		f.mu.Unlock()
		alsoAs(f, "s2", "https://platform.example/code?session=s2")
		if l := m.Conv.Get(id).PWCode; l.ScopeNote == "" || !strings.HasSuffix(l.URL, "s1") {
			t.Fatalf("before: %+v", l)
		}
		if code, out, _ := send(t, http.MethodPost, base+"/api/chat/pwcode/"+id+"/follow", `{"session":"s2"}`); code != 200 {
			t.Fatalf("follow: %d %v", code, out)
		}
		if l := m.Conv.Get(id).PWCode; l.URL != "https://platform.example/code?session=s2" {
			t.Errorf("the chat's session is at %q", l.URL)
		}
		sayIn(t, base, directMachine, "s2", "and more")
		if got := lastSent(f); !strings.Contains(got, "tides") || strings.Contains(got, "What is the budget?") {
			t.Errorf("sent %q, want the scope, and not the chat it was cleared of", got)
		}
	})
	t.Run("another machine", func(t *testing.T) {
		remote := &fakePW{script: helloTurn, detail: map[string]any{"history": earlierTurns, "workspace": "/home/me/solver"}}
		m, base, _, origin := relayModule(t, &fakePW{}, remote)
		id := relayedChat(t, base)
		relink(m, id, func(l *conversations.PWCodeLink) { l.HasTools, l.URL = true, origin+"/code/m2/s1" })
		alsoAs(remote, "s2", "")
		if code, out, _ := send(t, http.MethodPost, base+"/api/chat/pwcode/"+id+"/follow", `{"session":"s2"}`); code != 200 {
			t.Fatalf("follow: %d %v", code, out)
		}
		if l := m.Conv.Get(id).PWCode; l.URL != origin+"/code/m2/s2" {
			t.Errorf("the chat's session is at %q", l.URL)
		}
		sayIn(t, base, "m2", "s2", "go on")
		if got := lastSent(remote); !strings.Contains(got, strings.TrimSpace(relayInstructionsHead)) {
			t.Errorf("not told of the Studio: %q", got)
		}
	})
}

// Two pages of a chat may each send an outside harness a message. The end
// of the first turn put back the scope and the agent it started with, and
// the second, still running, had its tools search the first's libraries.
func TestAHarnessTurnsEndKeepsWhatTheNextChanged(t *testing.T) {
	f := &fakeHarness{}
	m, base, _ := withHarness(t, f)
	started, end := make(chan string, 2), map[string]chan struct{}{"first": make(chan struct{}), "second": make(chan struct{})}
	f.run = func(_ context.Context, _ *fakeSession, on func(harness.Event)) error {
		f.mu.Lock()
		name := "first"
		if len(f.sent) > 1 {
			name = "second"
		}
		f.mu.Unlock()
		started <- name
		<-end[name]
		on(harness.Event{Kind: harness.Text, Text: "Done " + name + "."})
		return nil
	}
	id := m.Conv.Create(nil, "").ID
	done := map[string]chan struct{}{"first": make(chan struct{}), "second": make(chan struct{})}
	ask := func(name, scope, agent string) {
		go func() {
			defer close(done[name])
			askIt(t, base, id, "u-"+name, "say "+name, map[string]any{"labelScope": []string{scope}, "harnessAgent": agent})
		}()
		if got := <-started; got != name {
			t.Errorf("started %s", got)
		}
	}
	ask("first", "tides", "chat")
	ask("second", "winds", "execute")
	close(end["first"])
	<-done["first"]
	l := m.Conv.Get(id).Harness
	if len(l.LabelScope) != 1 || l.LabelScope[0] != "winds" || l.Agent != "execute" || !strings.Contains(l.ScopeNote, "winds") {
		t.Errorf("while the second runs: %+v", l)
	}
	if !strings.HasPrefix(l.LastMessage, harnessReplyPrefix) {
		t.Errorf("the first reply is not kept: %+v", l)
	}
	close(end["second"])
	<-done["second"]
}

// queues has f take messages as pw code does: one sent while a turn runs
// waits its turn, under an id of its own, and the session is busy until
// all are answered (answerTurn).
func queues(f *fakePW) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.detail = map[string]any{"status": "idle"}
	f.routes = map[string]http.HandlerFunc{
		"POST /v1/sessions/s1/messages": func(w http.ResponseWriter, r *http.Request) {
			var req struct{ Text string }
			_ = json.NewDecoder(r.Body).Decode(&req)
			f.mu.Lock()
			f.messages = append(f.messages, req.Text)
			f.turn++
			tid, queued := "tn"+strconv.Itoa(f.turn), f.detail["status"] == "running"
			f.detail["status"] = "running"
			if !queued {
				f.add(map[string]any{"type": "user_message", "content": req.Text, "turnId": tid})
			}
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"queued": queued, "turnId": tid})
		},
	}
}

// answerTurn ends turn tid of f with reply; next is the turn that starts
// then, "" for none.
func answerTurn(f *fakePW, tid, reply, next string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.add(map[string]any{"type": "chunk", "content": reply, "turnId": tid})
	f.add(map[string]any{"type": "done", "content": reply, "turn": map[string]any{"model": "m1"}, "turnId": tid})
	if next == "" {
		f.detail["status"] = "idle"
		return
	}
	f.add(map[string]any{"type": "user_message", "content": "", "turnId": next})
}

// thread is the chat as it reads: its open branch, and how many messages
// are not on it.
func thread(m *Module, conv string) (string, int) {
	c := m.Conv.Get(conv)
	by := map[string]conversations.Message{}
	for _, mm := range c.Messages {
		by[mm.ID] = mm
	}
	var out []string
	for at := c.ActiveBranchID; at != nil && *at != ""; at = by[*at].ParentID {
		mm := by[*at]
		out = append([]string{mm.Text()}, out...)
	}
	return strings.Join(out, " | "), len(c.Messages) - len(out)
}

// A message sent while a turn runs had no reply in the Studio's copy of
// the chat, which read "no reply" under it, and hid the first one's.
func TestAMessageSentDuringATurnHasItsReply(t *testing.T) {
	f := &fakePW{}
	m, base := pwModule(t, f, nil)
	queues(f)
	c := m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s1", Workspace: "/w"})
	for _, text := range []string{"one", "two", "three"} {
		say(t, base, directMachine, text)
	}
	for i, want := range []string{"one | First. | two | three", "one | First. | two | Second. | three | four",
		"one | First. | two | Second. | three | Third. | four", "one | First. | two | Second. | three | Third. | four | Fourth."} {
		next := "tn" + strconv.Itoa(i+2)
		if i == 1 {
			say(t, base, directMachine, "four")
		}
		if i == 3 {
			next = ""
		}
		answerTurn(f, "tn"+strconv.Itoa(i+1), []string{"First.", "Second.", "Third.", "Fourth."}[i], next)
		until(t, want, func() bool { got, beside := thread(m, c.ID); return got == want && beside == 0 })
		if i < 3 && !m.following(c.ID) {
			t.Errorf("not working after reply %d", i+1)
		}
	}
	until(t, "the turns to end", func() bool { return !m.following(c.ID) })
	now := m.Conv.Get(c.ID)
	// In the order the session had them too, which a later session is told.
	var order []string
	for _, mm := range now.Messages {
		order = append(order, mm.Text())
	}
	if got, _ := thread(m, c.ID); strings.Join(order, " | ") != got || now.PWCode.LastMessage != now.Messages[len(order)-1].ID {
		t.Errorf("kept as %q, last heard %q", order, now.PWCode.LastMessage)
	}
	for _, mm := range m.Conv.WithUnanswered(now).Messages {
		if mm.Error != "" {
			t.Errorf("%q: %s", mm.Text(), mm.Error)
		}
	}
}

// The reply to a turn begun elsewhere is not the reply to a message that
// waits for it.
func TestAMessageBehindATurnFromElsewhereHasItsOwnReply(t *testing.T) {
	f := &fakePW{}
	m, base := pwModule(t, f, nil)
	queues(f)
	f.mu.Lock()
	f.turn, f.detail["status"] = 1, "running"
	f.mu.Unlock()
	c := m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s1", Workspace: "/w"})
	say(t, base, directMachine, "two")
	answerTurn(f, "tn1", "Not yours.", "tn2")
	answerTurn(f, "tn2", "Yours.", "")
	until(t, "the turn to end", func() bool { return !m.following(c.ID) })
	if got, _ := thread(m, c.ID); got != "two | Yours." {
		t.Errorf("chat: %s", got)
	}
}

// A message taken back before its turn is out of the chat, and what was
// sent after it still has its reply.
func TestAWithdrawnMessageLeavesTheChat(t *testing.T) {
	f := &fakePW{}
	m, base := pwModule(t, f, nil)
	queues(f)
	f.routes["DELETE /v1/sessions/s1/queued/tn2"] = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }
	f.routes["DELETE /v1/sessions/s1/queued/tn1"] = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(409) }
	c := m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s1", Workspace: "/w"})
	for _, text := range []string{"one", "two", "three"} {
		say(t, base, directMachine, text)
	}
	if code, _, _ := send(t, http.MethodDelete, base+"/api/code/machines/"+directMachine+"/sessions/s1/queued/tn2", ""); code != 204 {
		t.Fatalf("withdraw: %d", code)
	}
	// One whose turn has started stays.
	if code, _, _ := send(t, http.MethodDelete, base+"/api/code/machines/"+directMachine+"/sessions/s1/queued/tn1", ""); code != 409 {
		t.Errorf("withdraw a started one: %d", code)
	}
	answerTurn(f, "tn1", "First.", "tn3")
	answerTurn(f, "tn3", "Third.", "")
	until(t, "the turns to end", func() bool { return !m.following(c.ID) })
	if got, beside := thread(m, c.ID); got != "one | First. | three | Third." || beside != 0 {
		t.Errorf("chat: %s, and %d beside", got, beside)
	}
}

// One taken back where the session runs has no event: the chat does not
// stay at work for it.
func TestAMessageWithdrawnElsewhereIsNotWaitedFor(t *testing.T) {
	f := &fakePW{}
	m, base := pwModule(t, f, nil)
	m.pw.waitCheck = 30 * time.Millisecond
	queues(f)
	c := m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s1", Workspace: "/w"})
	say(t, base, directMachine, "one")
	say(t, base, directMachine, "two")
	time.Sleep(5 * m.pw.waitCheck)
	m.pw.mu.Lock()
	n := len(m.pw.turns[c.ID])
	m.pw.mu.Unlock()
	if n != 2 {
		t.Fatalf("%d turns followed while the first runs", n)
	}
	answerTurn(f, "tn1", "First.", "")
	until(t, "the waiting to end", func() bool { return !m.following(c.ID) })
	if got, _ := thread(m, c.ID); got != "one | First. | two" {
		t.Errorf("chat: %s", got)
	}
}

// Stop ends the turn that runs, and the message behind it is answered.
func TestStopIsForTheTurnThatRuns(t *testing.T) {
	f := &fakePW{}
	m, base := pwModule(t, f, nil)
	queues(f)
	c := m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s1", Workspace: "/w"})
	say(t, base, directMachine, "one")
	say(t, base, directMachine, "two")
	f.onInterrupt = func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.add(map[string]any{"type": "error", "content": "the model call ended", "turnId": "tn1"})
		f.add(map[string]any{"type": "user_message", "content": "two", "turnId": "tn2"})
	}
	if code, out, _ := send(t, http.MethodPost, base+"/api/chat/pwcode/"+c.ID+"/interrupt", `{}`); code != 200 {
		t.Fatalf("stop: %d %v", code, out)
	}
	answerTurn(f, "tn2", "Second.", "")
	until(t, "the turns to end", func() bool { return !m.following(c.ID) })
	if got, _ := thread(m, c.ID); got != "one | Stopped. | two | Second." {
		t.Errorf("chat: %s", got)
	}
}

// A message that waits for its turn is watched by its session's status
// alone: read from the end of the session's transcript (its last item,
// pictures by reference), or where piko has no transcript, from the
// session with its pictures by reference; never the whole session, every
// picture's data with it, each time it is looked at.
func TestAWaitingMessageIsWatchedByItsSessionsStatusAlone(t *testing.T) {
	for _, transcript := range []bool{true, false} {
		f := &fakePW{}
		m, base := pwModule(t, f, nil)
		m.pw.waitCheck = 30 * time.Millisecond
		queues(f)
		var reads []string
		status := func() string {
			s, _ := f.detail["status"].(string)
			return s
		}
		answer := func(w http.ResponseWriter, v any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		}
		f.mu.Lock()
		f.routes["GET /v1/sessions/s1"] = func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			reads = append(reads, "session?"+r.URL.RawQuery)
			d := map[string]any{"id": "s1", "lastSeq": f.seq, "status": status(), "history": []any{}}
			f.mu.Unlock()
			answer(w, d)
		}
		if transcript {
			f.routes["GET /v1/sessions/s1/transcript"] = func(w http.ResponseWriter, r *http.Request) {
				f.mu.Lock()
				reads = append(reads, "transcript?"+r.URL.RawQuery)
				d := map[string]any{"tail": map[string]any{"id": "s1", "status": status(), "history": []any{}}, "older": []any{}}
				f.mu.Unlock()
				answer(w, d)
			}
		}
		f.mu.Unlock()
		c := m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s1", Workspace: "/w"})
		say(t, base, directMachine, "one")
		say(t, base, directMachine, "two")
		// What a send reads is its own; what follows, while the second
		// waits, is the watch's.
		f.mu.Lock()
		sent := len(reads)
		f.mu.Unlock()
		time.Sleep(5 * m.pw.waitCheck)
		f.mu.Lock()
		waited := slices.Clone(reads[sent:])
		f.mu.Unlock()
		answerTurn(f, "tn1", "First.", "")
		until(t, "the waiting to end", func() bool { return !m.following(c.ID) })
		if got, _ := thread(m, c.ID); got != "one | First. | two" {
			t.Errorf("transcript %v: chat: %s", transcript, got)
		}
		if len(waited) == 0 {
			t.Errorf("transcript %v: the waiting message was not looked at", transcript)
		}
		for _, read := range waited {
			what, query, _ := strings.Cut(read, "?")
			q, _ := url.ParseQuery(query)
			switch {
			case what == "transcript" && transcript && q.Get("tail") == "1" && q.Get("older") == "omit" && q.Get("previews") == "refs":
			case what == "session" && !transcript && q.Get("previews") == "refs":
			default:
				t.Errorf("transcript %v: looked at by %q (all: %q)", transcript, read, waited)
			}
		}
	}
}

// A message sent from a session's view reads where the session's events
// stand, which its reply is followed from: from the end of the session's
// transcript (its last item, pictures by reference), or where piko has no
// transcript, from the session with its pictures by reference; never the
// whole session, every picture's data with it, for each message sent. The
// reply is followed from there: events before it, of a turn of the same
// id, are not taken for its reply.
func TestASendReadsWhereItsSessionStandsWithoutItsHistory(t *testing.T) {
	// The transcript is answered; piko has none (404); it fails (502),
	// which the session's read with pictures by reference stands in for.
	for _, way := range []string{"transcript", "none", "fails"} {
		transcript := way == "transcript"
		f := &fakePW{}
		m, base := pwModule(t, f, nil)
		queues(f)
		var reads []string
		answer := func(w http.ResponseWriter, v any) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(v)
		}
		f.mu.Lock()
		// What came before: events of a turn with the id the message's turn
		// will have.
		f.add(map[string]any{"type": "chunk", "content": "Stale.", "turnId": "tn1"})
		f.add(map[string]any{"type": "done", "content": "Stale.", "turn": map[string]any{"model": "m1"}, "turnId": "tn1"})
		sendIt := f.routes["POST /v1/sessions/s1/messages"]
		f.routes["POST /v1/sessions/s1/messages"] = func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			reads = append(reads, "sent")
			f.mu.Unlock()
			sendIt(w, r)
		}
		f.routes["GET /v1/sessions/s1"] = func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			reads = append(reads, "session?"+r.URL.RawQuery)
			d := map[string]any{"id": "s1", "lastSeq": f.seq, "status": f.detail["status"], "history": []any{}}
			f.mu.Unlock()
			answer(w, d)
		}
		switch way {
		case "fails":
			f.routes["GET /v1/sessions/s1/transcript"] = func(w http.ResponseWriter, r *http.Request) {
				f.mu.Lock()
				reads = append(reads, "failed?"+r.URL.RawQuery)
				f.mu.Unlock()
				http.Error(w, `{"error":"not now"}`, http.StatusBadGateway)
			}
		case "transcript":
			f.routes["GET /v1/sessions/s1/transcript"] = func(w http.ResponseWriter, r *http.Request) {
				f.mu.Lock()
				reads = append(reads, "transcript?"+r.URL.RawQuery)
				d := map[string]any{"tail": map[string]any{"id": "s1", "lastSeq": f.seq, "status": f.detail["status"], "history": []any{}}, "older": []any{}}
				f.mu.Unlock()
				answer(w, d)
			}
		}
		f.mu.Unlock()
		c := m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s1", Workspace: "/w"})
		say(t, base, directMachine, "one")
		answerTurn(f, "tn1", "First.", "")
		until(t, "the turn to end", func() bool { return !m.following(c.ID) })
		if got, _ := thread(m, c.ID); got != "one | First." {
			t.Errorf("%s: chat: %s", way, got)
		}
		f.mu.Lock()
		before := slices.Clone(reads[:max(0, slices.Index(reads, "sent"))])
		f.mu.Unlock()
		if len(before) == 0 {
			t.Errorf("%s: the send read nothing (all: %q)", way, reads)
		}
		for _, read := range before {
			what, query, _ := strings.Cut(read, "?")
			q, _ := url.ParseQuery(query)
			switch {
			case (what == "transcript" && transcript || what == "failed" && way == "fails") && q.Get("tail") == "1" && q.Get("older") == "omit" && q.Get("previews") == "refs":
			case what == "session" && !transcript && q.Get("previews") == "refs":
			default:
				t.Errorf("%s: the send read %q (all: %q)", way, read, before)
			}
		}
	}
}
