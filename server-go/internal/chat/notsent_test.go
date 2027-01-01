package chat

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// failing is a model's failure, as a provider's 500.
func failing() reply {
	return reply{status: 500, body: map[string]any{"error": map[string]any{"message": "the provider failed this one"}}}
}

// asked is the person's messages of the model's last request.
func asked(t *testing.T, gw *fakeGateway) []string {
	t.Helper()
	gw.mu.Lock()
	defer gw.mu.Unlock()
	if len(gw.requests) == 0 {
		t.Fatal("the model was not asked")
	}
	var req struct {
		Messages []struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		} `json:"messages"`
	}
	json.Unmarshal(gw.requests[len(gw.requests)-1], &req)
	var out []string
	for _, m := range req.Messages {
		if m.Role == "user" {
			s, ok := m.Content.(string)
			if !ok {
				b, _ := json.Marshal(m.Content)
				s = string(b)
			}
			out = append(out, s)
		}
	}
	return out
}

// theirs is the person's messages of the chat as a page reads it: words,
// error and the NotSent mark.
func theirs(t *testing.T, base, conv string) []string {
	t.Helper()
	var out []string
	for _, mm := range reloaded(t, base, conv) {
		if mm["role"] != "user" {
			continue
		}
		s := fmt.Sprint(mm["content"])
		if e, _ := mm["error"].(string); e != "" {
			s += " [error: " + e + "]"
		}
		if mm["notSent"] == true {
			s += " [not sent]"
		}
		out = append(out, s)
	}
	return out
}

func userMsg(s string) map[string]any  { return map[string]any{"role": "user", "content": s} }
func replyMsg(s string) map[string]any { return map[string]any{"role": "assistant", "content": s} }

// A message the model failed on stays in the chat as history: the turns
// after it do not tell the model of it, and its Retry, sent at the end of
// the chat, is told once. It reads back as not sent, with Retry, until it
// is sent again; then the chat shows only its copy.
func TestAFailedMessageIsToldToTheModelOnlyByItsRetry(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	gw.load([]reply{failing(), text("bravo answered"), text("retry answered")})
	if sse := post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u1", "messages": []any{userMsg("fail-me alpha")}}); !strings.Contains(sse, "event: error") {
		t.Fatalf("the failure: %s", sse)
	}
	post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u2", "parentMessageId": "u1",
		"messages": []any{userMsg("fail-me alpha"), userMsg("bravo after it")}})
	if got := asked(t, gw); strings.Join(got, "|") != "bravo after it" {
		t.Fatalf("the model was told, with bravo: %q", got)
	}
	if got := theirs(t, srv.URL, "c1"); len(got) != 2 || got[0] != "fail-me alpha [error: "+conversations.NotSentNote+"]" {
		t.Fatalf("before the Retry, read back: %q", got)
	}
	reply := lastReplyID(t, m, "c1")
	post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u3", "parentMessageId": reply,
		"messages": []any{userMsg("fail-me alpha"), userMsg("bravo after it"), replyMsg("bravo answered"), userMsg("fail-me alpha")}})
	if got := asked(t, gw); strings.Join(got, "|") != "bravo after it|fail-me alpha" {
		t.Fatalf("the model was told, with the Retry: %q", got)
	}
	if got := theirs(t, srv.URL, "c1"); strings.Join(got, "|") != "bravo after it|fail-me alpha" {
		t.Fatalf("after the Retry, read back: %q", got)
	}
}

// A Retry with the failed message's own id takes its place: the record
// holds it once, the model is told it once, through a second failure, an
// edit of its words, and with its attachment.
func TestARetryInItsPlaceKeepsOneCopy(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	att := attach(t, m, "notes.txt", []byte("the budget is in notes"))
	gw.load([]reply{text("hello answered"), failing(), failing(), failing(), text("answered at last")})
	post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u1", "messages": []any{userMsg("hello first")}})
	reply := lastReplyID(t, m, "c1")
	f := map[string]any{"role": "user", "content": "fail-me alpha", "attachment_ids": []string{att}}
	turn := func(f map[string]any, history ...any) string {
		msgs := append([]any{userMsg("hello first"), replyMsg("hello answered")}, history...)
		return post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u2", "parentMessageId": reply, "messages": append(msgs, f)})
	}
	if sse := turn(f); !strings.Contains(sse, "event: error") {
		t.Fatalf("the failure: %s", sse)
	}
	// Retry, failing again: an older page also sends the failed one before it.
	turn(f, f)
	// An edit of it, failing again.
	edited := map[string]any{"role": "user", "content": "fail-me beta", "attachment_ids": []string{att}}
	turn(edited)
	// Read back with what the page was told of the last failure.
	if got := theirs(t, srv.URL, "c1"); len(got) != 2 || got[0] != "hello first" || !strings.HasPrefix(got[1], "fail-me beta [error: ") || !strings.Contains(got[1], "Provider said: the provider failed this one]") {
		t.Fatalf("after two failures and an edit: %q", got)
	}
	// Retry, answered.
	turn(edited, edited)
	if got := theirs(t, srv.URL, "c1"); strings.Join(got, "|") != "hello first|fail-me beta" {
		t.Fatalf("answered: %q", got)
	}
	n := 0
	for _, s := range asked(t, gw) {
		if strings.Contains(s, "fail-me") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("the model was told it %d times: %q", n, asked(t, gw))
	}
	c := m.Conv.Get("c1")
	var held int
	for _, cm := range c.Messages {
		if cm.ID == "u2" {
			held++
			var as []map[string]any
			json.Unmarshal(cm.Attachments, &as)
			if len(as) != 1 || cm.Unsent {
				t.Errorf("its attachments: %s, unsent %v", cm.Attachments, cm.Unsent)
			}
		}
	}
	if held != 1 {
		t.Fatalf("the record holds it %d times", held)
	}
	gw.mu.Lock()
	last := string(gw.requests[len(gw.requests)-1])
	gw.mu.Unlock()
	if strings.Count(last, "the budget is in notes") > 1 {
		t.Errorf("the attachment went more than once: %s", last)
	}
}

// hist is a message of the chat's history as the page sends it: with the
// chat's id for it.
func hist(s, id string) map[string]any {
	return map[string]any{"role": "user", "content": s, "history_id": id}
}

// A message the person sends again in their own words is a new message,
// told to the model in its place, whether the page sends the failed one
// with it or not: what is left out goes by id, not by words. A page that
// sends no ids has no more left out than the chat holds unsent.
func TestTheSameWordsSentAgainAreNotTakenForTheFailedOne(t *testing.T) {
	for _, tc := range []struct {
		name    string
		history []any
	}{
		{"by id, the failed one sent", []any{hist("x", "u1"), replyMsg("x answered"), hist("hello", "u2"), hist("hello", "u3"), replyMsg("hello answered")}},
		{"by id, the failed one not sent", []any{hist("x", "u1"), replyMsg("x answered"), hist("hello", "u3"), replyMsg("hello answered")}},
		{"no ids", []any{userMsg("x"), replyMsg("x answered"), userMsg("hello"), replyMsg("hello answered")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, srv, gw, _ := newTestModule(t, nil)
			gw.load([]reply{text("x answered"), failing(), text("hello answered"), text("new answered")})
			post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u1", "messages": []any{userMsg("x")}})
			r1 := lastReplyID(t, m, "c1")
			post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u2", "parentMessageId": r1,
				"messages": []any{hist("x", "u1"), replyMsg("x answered"), userMsg("hello")}})
			// Typed again, not Retry: a new message after the failed one.
			post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u3", "parentMessageId": "u2",
				"messages": []any{hist("x", "u1"), replyMsg("x answered"), userMsg("hello")}})
			if got := asked(t, gw); strings.Join(got, "|") != "x|hello" {
				t.Fatalf("hello again, the model was told: %q", got)
			}
			r3 := lastReplyID(t, m, "c1")
			post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u4", "parentMessageId": r3,
				"messages": append(append([]any{}, tc.history...), userMsg("new"))})
			if got := asked(t, gw); strings.Join(got, "|") != "x|hello|new" {
				t.Fatalf("the turn after, the model was told: %q", got)
			}
		})
	}
}

// A failed message whose content is not words alone (parts, as a list) is
// left out by its id like any other, and its attachment does not go.
func TestAFailedMessageWithAnAttachmentIsLeftOutByItsID(t *testing.T) {
	for _, tc := range []struct {
		name string
		f    map[string]any
	}{
		{"words", hist("fail-me alpha", "u1")},
		{"parts", map[string]any{"role": "user", "history_id": "u1", "content": []any{map[string]any{"type": "text", "text": "fail-me alpha"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, srv, gw, _ := newTestModule(t, nil)
			att := attach(t, m, "notes.txt", []byte("the budget is in notes"))
			gw.load([]reply{failing(), text("bravo answered")})
			post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u1",
				"messages": []any{map[string]any{"role": "user", "content": "fail-me alpha", "attachment_ids": []string{att}}}})
			post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u2", "parentMessageId": "u1",
				"messages": []any{tc.f, userMsg("bravo after it")}})
			if got := asked(t, gw); strings.Join(got, "|") != "bravo after it" {
				t.Fatalf("the model was told: %q", got)
			}
			gw.mu.Lock()
			last := string(gw.requests[len(gw.requests)-1])
			gw.mu.Unlock()
			if strings.Contains(last, "the budget is in notes") {
				t.Errorf("its attachment went: %s", last)
			}
		})
	}
}

// A turn cut before its first word, by the person's Stop or by the Studio
// going down, is not a failure: its message is not kept as unsent, reads
// back as "No reply was saved", and the turns after it tell the model of
// it as they did.
func TestATurnCutBeforeItsFirstWordIsNotUnsent(t *testing.T) {
	for _, cut := range []string{"stop", "restart"} {
		t.Run(cut, func(t *testing.T) {
			m, srv, gw, _ := newTestModule(t, nil)
			hold := make(chan struct{})
			gw.load([]reply{{frames: []any{delta(map[string]any{"role": "assistant"}), delta(map[string]any{"content": "too late"}), finish("stop")}, wait: hold}, text("bravo answered")})
			done := make(chan struct{})
			go func() {
				defer close(done)
				post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u1", "messages": []any{userMsg("cut-me alpha")}})
			}()
			for i := 0; ; i++ {
				gw.mu.Lock()
				n := len(gw.requests)
				gw.mu.Unlock()
				if n > 0 {
					break
				}
				if i > 500 {
					t.Fatal("the model was not asked")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if cut == "restart" {
				// What a Studio started again finds: the turn's message,
				// not kept as unsent.
				again := conversations.New(m.A.Cfg.IndexBase, m.A.Cfg.KBRoot, conversations.Hooks{})
				c := again.Get("c1")
				if c == nil || len(c.Messages) != 1 || c.Messages[0].Unsent {
					t.Fatalf("after a restart: %+v", c)
				}
				if got := again.WithUnanswered(c).Messages[0].Error; got != conversations.NoReplyNote {
					t.Fatalf("after a restart it reads back with %q", got)
				}
				close(hold)
				<-done
				return
			}
			res, err := http.Post(srv.URL+"/api/chat/conversations/c1/stop", "application/json", nil)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			<-done
			for i := 0; m.live.get("c1") != nil && i < 500; i++ {
				time.Sleep(10 * time.Millisecond)
			}
			if c := m.Conv.Get("c1"); c == nil || c.Messages[0].Unsent {
				t.Fatalf("after Stop: %+v", c)
			}
			if got := theirs(t, srv.URL, "c1"); strings.Join(got, "|") != "cut-me alpha [error: "+conversations.NoReplyNote+"]" {
				t.Fatalf("after Stop it reads back: %q", got)
			}
			post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u2", "parentMessageId": "u1",
				"messages": []any{hist("cut-me alpha", "u1"), userMsg("bravo after it")}})
			if got := asked(t, gw); strings.Join(got, "|") != "cut-me alpha|bravo after it" {
				t.Fatalf("the turn after the Stop told the model: %q", got)
			}
		})
	}
}

// A failed message in a branch the chat does not show takes nothing from
// the branch it shows, also where that branch holds the same words.
func TestAFailedMessageInAnotherBranchLeavesTheShownOneWhole(t *testing.T) {
	for _, tc := range []struct {
		name, words string
		ids         bool
	}{
		{"other words", "bravo instead", true},
		{"the same words", "fail-me alpha", true},
		{"the same words, no ids", "fail-me alpha", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, srv, gw, _ := newTestModule(t, nil)
			gw.load([]reply{text("x answered"), failing(), text("b answered"), text("more answered")})
			post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u1", "messages": []any{userMsg("x")}})
			r1 := lastReplyID(t, m, "c1")
			post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u2", "parentMessageId": r1,
				"messages": []any{hist("x", "u1"), replyMsg("x answered"), userMsg("fail-me alpha")}})
			// A sibling of the failed one, which the chat then shows.
			post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u3", "parentMessageId": r1,
				"messages": []any{hist("x", "u1"), replyMsg("x answered"), userMsg(tc.words)}})
			r3 := lastReplyID(t, m, "c1")
			h := func(s, id string) any {
				if tc.ids {
					return hist(s, id)
				}
				return userMsg(s)
			}
			post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u4", "parentMessageId": r3,
				"messages": []any{h("x", "u1"), replyMsg("x answered"), h(tc.words, "u3"), replyMsg("b answered"), userMsg("more")}})
			if got := asked(t, gw); strings.Join(got, "|") != "x|"+tc.words+"|more" {
				t.Fatalf("the model was told: %q", got)
			}
		})
	}
}

// After the Retry of a message the model failed on, the chat shows its
// copy at the end and not the message in place: every other message stays
// where it was, and the one kept as not sent behind it keeps its Retry.
// The record keeps both.
func TestTheChatShowsARetriedMessageOnceWhereItWasSent(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	gw.load([]reply{text("the first reply"), {status: 500, body: map[string]any{"error": "model down"}}, text("Alpha answered.")})
	post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u0", "messages": []any{userMsg("first")}})
	a0 := lastReplyID(t, m, "c1")
	post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u1", "parentMessageId": a0,
		"messages": []any{userMsg("first"), replyMsg("the first reply"), userMsg("alpha one")}})
	// bravo, sent while alpha's reply ran, kept as not sent behind it, as
	// the page asks.
	if code, out, _ := send(t, http.MethodPost, srv.URL+"/api/chat/steer", `{"conversationId":"c1","id":"q1","text":"bravo two","unsent":true,"after":"u1"}`); code != 200 || out["kept"] != true {
		t.Fatalf("keep: %d %v", code, out)
	}
	before := ids(reloaded(t, srv.URL, "c1"))
	post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u9", "parentMessageId": a0,
		"messages": []any{userMsg("first"), replyMsg("the first reply"), userMsg("alpha one")}})
	settle(m)
	if got := theirs(t, srv.URL, "c1"); strings.Join(got, "|") != "first|bravo two [error: "+conversations.NotSentNote+"]|alpha one" {
		t.Fatalf("read back: %q", got)
	}
	shown := ids(reloaded(t, srv.URL, "c1"))
	if want := append(slices.DeleteFunc(slices.Clone(before), func(id string) bool { return id == "u1" }), "u9"); !slices.Equal(shown[:len(want)], want) || len(shown) != len(want)+1 {
		t.Errorf("shown %v, want %v and the reply", shown, want)
	}
	if c := m.Conv.Get("c1"); !slices.ContainsFunc(c.Messages, func(x conversations.Message) bool { return x.ID == "u1" && x.SentAgainAs == "u9" }) {
		t.Errorf("the record lost the message in place")
	}
}

// ids is the messages' ids, in order.
func ids(l []map[string]any) []string {
	out := make([]string, len(l))
	for i, mm := range l {
		out[i], _ = mm["id"].(string)
	}
	return out
}

// A message sent again shows once in every chat, whatever shows it: a chat
// whose session the Studio answers now, one whose session view draws its
// Not sent cards from the chat (one sent again, one still not sent), and
// one another person reads.
func TestEveryChatShowsARetriedMessageOnce(t *testing.T) {
	m, srv, _, _ := newTestModule(t, nil)
	piko := sp("piko/model")
	chat := func() []conversations.Message {
		return []conversations.Message{
			{ID: "u0", Role: "user", Content: sp("first")},
			{ID: "a0", Role: "assistant", Content: sp("the first reply"), ParentID: sp("u0"), Model: piko},
			// alpha did not reach piko: its turn's failure line, then it was
			// kept as not sent, and its Retry sent it again as u9.
			{ID: "u1", Role: "user", Content: sp("alpha one"), ParentID: sp("a0"), Unsent: true, SentAgainAs: "u9", PikoMessage: "pm1"},
			{ID: "n1", Role: "assistant", Content: sp("The session ended before it answered."), ParentID: sp("u1"), Model: piko},
			{ID: "q1", Role: "user", Content: sp("bravo two"), ParentID: sp("n1"), Unsent: true},
			{ID: "u9", Role: "user", Content: sp("alpha one"), ParentID: sp("q1")},
			{ID: "a9", Role: "assistant", Content: sp("Alpha answered."), ParentID: sp("u9"), Model: sp("test-model")},
		}
	}
	link := func() *conversations.PWCodeLink {
		return &conversations.PWCodeLink{Site: "local", Session: "s1", CreatedAt: m.Conv.Now()}
	}
	read := func(who, id string) []map[string]any {
		t.Helper()
		code, out := asWho(t, srv)(who, http.MethodGet, "/api/chat/conversations/"+id, "")
		var c struct {
			IsOwner  *bool            `json:"isOwner"`
			Messages []map[string]any `json:"messages"`
		}
		if err := json.Unmarshal([]byte(out), &c); code != http.StatusOK || err != nil {
			t.Fatalf("%d %s", code, out)
		}
		if who != "" && (c.IsOwner == nil || *c.IsOwner) {
			t.Fatalf("%s read it as the owner: %s", who, out)
		}
		return c.Messages
	}
	check := func(name string, got []map[string]any) {
		t.Helper()
		if want := []string{"u0", "a0", "q1", "u9", "a9"}; !slices.Equal(ids(got), want) {
			t.Errorf("%s: shown %v, want %v", name, ids(got), want)
		}
		for _, mm := range got {
			if mm["id"] == "q1" && mm["unsent"] != true {
				t.Errorf("%s: bravo is not kept as not sent: %v", name, mm)
			}
		}
	}

	// The Studio answers it now, its link kept; its last reply the Studio's.
	studio := m.Conv.CreateWith(nil, "", chat(), link()).ID
	m.Conv.SetEngine(studio, "studio")
	check("the Studio's", read("", studio))

	// piko's, its session view drawing the cards from the chat as it reads.
	pw := m.Conv.CreateWith(nil, "", chat(), link()).ID
	m.Conv.SetEngine(pw, "pwcode")
	check("piko's", read("", pw))
	for _, id := range []string{studio, pw} {
		if c := m.Conv.Get(id); len(c.Messages) != 7 || c.Messages[2].SentAgainAs != "u9" {
			t.Errorf("the record lost the message in place: %+v", c.Messages)
		}
	}

	// Another person's, with a link: read as a thread.
	m.A.Cfg.Auth.JWKSURL = "https://id.platform.example/jwks"
	m.A.Cfg.FrontAuth = true
	m.Convs.AuthEnabled = func() bool { return true }
	m.Convs.SharedHistory = func() bool { return true }
	theirsID := m.Conv.CreateWith(nil, "ada", chat(), link()).ID
	check("another's", read("bob", theirsID))
}

// A message no reply was saved for (the Studio stopped as it was answered)
// is not kept as not sent. Its Retry, with messages after it, is a copy at
// the end of the chat, which stands for it from then on: the chat, its
// saved copy and the model have the message once. A page that does not
// name the message it retries leaves the record as it was.
func TestARetryOfAMessageNoReplyWasSavedForStandsOnce(t *testing.T) {
	for _, named := range []bool{true, false} {
		t.Run(fmt.Sprintf("named %v", named), func(t *testing.T) {
			m, srv, gw, _ := newTestModule(t, nil)
			gw.load([]reply{text("hello answered"), text("bravo answered"), text("alpha answered"), text("continue answered")})
			post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u1", "messages": []any{userMsg("hello first")}})
			r1 := lastReplyID(t, m, "c1")
			// Kept, then the Studio stopped before any reply.
			m.Conv.RecordUserTurnWith("c1", "u2", "alpha one", &r1, "", nil)
			if got := theirs(t, srv.URL, "c1"); strings.Join(got, "|") != "hello first|alpha one [error: "+conversations.NoReplyNote+"]" {
				t.Fatalf("cut: %q", got)
			}
			before := []any{hist("hello first", "u1"), replyMsg("hello answered"), hist("alpha one", "u2")}
			post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u3", "parentMessageId": "u2",
				"messages": append(slices.Clone(before), userMsg("bravo two"))})
			r3 := lastReplyID(t, m, "c1")
			retry := map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u4", "parentMessageId": r3,
				"messages": append(slices.Clone(before), hist("bravo two", "u3"), replyMsg("bravo answered"), userMsg("alpha one"))}
			if named {
				retry["retryOf"] = "u2"
			}
			post(t, srv.URL, retry)
			r4 := lastReplyID(t, m, "c1")
			post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u5", "parentMessageId": r4,
				"messages": append(slices.Clone(before), hist("bravo two", "u3"), replyMsg("bravo answered"), hist("alpha one", "u4"), replyMsg("alpha answered"), userMsg("continue"))})
			want, told, saved := "hello first|bravo two|alpha one|continue", "hello first|bravo two|alpha one|continue", 1
			if !named {
				want, told, saved = "hello first|alpha one|bravo two|alpha one|continue", "hello first|alpha one|bravo two|alpha one|continue", 2
			}
			if got := theirs(t, srv.URL, "c1"); strings.Join(got, "|") != want {
				t.Errorf("read back: %q", got)
			}
			if got := asked(t, gw); strings.Join(got, "|") != told {
				t.Errorf("the model was told: %q", got)
			}
			if n := strings.Count(conversations.Transcript(m.Conv.Get("c1")), "alpha one\n"); n != saved {
				t.Errorf("the saved copy has it %d times", n)
			}
		})
	}
}

// A Retry the page held while a reply was written goes with the next turn,
// before its own message, and names the message it stands for: that
// message is then shown once, at the end, as a Retry sent at once is.
func TestAHeldRetryStandsForItsMessage(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	gw.load([]reply{text("hello answered"), text("bravo answered"), text("both answered")})
	post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u1", "messages": []any{userMsg("hello first")}})
	r1 := lastReplyID(t, m, "c1")
	m.Conv.RecordUserTurnWith("c1", "u2", "alpha one", &r1, "", nil)
	before := []any{hist("hello first", "u1"), replyMsg("hello answered"), hist("alpha one", "u2")}
	post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u3", "parentMessageId": "u2",
		"messages": append(slices.Clone(before), userMsg("bravo two"))})
	r3 := lastReplyID(t, m, "c1")
	const u4 = "9d3c2b1a-0e4f-4a5b-8c6d-7e8f9a0b1c2d"
	held := map[string]any{"role": "user", "content": "alpha one", "id": u4, "parent_id": r3, "retry_of": "u2"}
	post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u5", "parentMessageId": u4,
		"messages": append(slices.Clone(before), hist("bravo two", "u3"), replyMsg("bravo answered"), held, userMsg("charlie"))})
	if got := theirs(t, srv.URL, "c1"); strings.Join(got, "|") != "hello first|bravo two|alpha one|charlie" {
		t.Errorf("read back: %q", got)
	}
}

// A message whose reply failed before anything of it was said reads back
// with what the page was told, not as cut off by a restart: nothing
// restarted. Once a message comes after it, it reads as not sent.
func TestAFailedMessageReadsBackWithWhatThePageWasTold(t *testing.T) {
	_, srv, gw, _ := newTestModule(t, nil)
	gw.load([]reply{failing(), text("bravo answered")})
	sse := post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u1", "messages": []any{userMsg("fail-me alpha")}})
	told := ""
	for _, line := range strings.Split(sse, "\n") {
		if rest, ok := strings.CutPrefix(line, "data: "); ok && strings.Contains(rest, `"message"`) {
			var ev struct {
				Message string `json:"message"`
			}
			if json.Unmarshal([]byte(rest), &ev) == nil && ev.Message != "" {
				told = ev.Message
			}
		}
	}
	if told == "" || strings.Contains(told, "restart") {
		t.Fatalf("the page was told: %q in %s", told, sse)
	}
	if got := theirs(t, srv.URL, "c1"); strings.Join(got, "|") != "fail-me alpha [error: "+told+"]" {
		t.Fatalf("read back: %q, want the failure's words %q", got, told)
	}
	post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c1", "userMessageId": "u2", "parentMessageId": "u1",
		"messages": []any{userMsg("fail-me alpha"), userMsg("bravo after it")}})
	if got := theirs(t, srv.URL, "c1"); len(got) != 2 || got[0] != "fail-me alpha [error: "+conversations.NotSentNote+"]" {
		t.Fatalf("with a message after it, read back: %q", got)
	}
}
