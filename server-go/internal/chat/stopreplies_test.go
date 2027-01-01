package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// startReplyAs is startReply for a message id of its own.
func startReplyAs(t *testing.T, base, conv, msgID, words string) (leave func(), gone <-chan struct{}) {
	ctx, cancel := context.WithCancel(context.Background())
	b, _ := json.Marshal(map[string]any{"model": "test-model", "conversationId": conv, "userMessageId": msgID,
		"messages": []any{map[string]any{"role": "user", "content": words}}})
	req, _ := http.NewRequestWithContext(ctx, "POST", base+"/api/chat/stream", bytes.NewReader(b))
	done := make(chan struct{})
	go func() {
		defer close(done)
		if res, err := http.DefaultClient.Do(req); err == nil {
			io.Copy(io.Discard, res.Body)
			res.Body.Close()
		}
	}()
	return cancel, done
}

// stopWaits sets the replies' waits at the stop for one test.
func stopWaits(t *testing.T, closed, restart time.Duration) {
	c, r := replyClosedWait, replyRestartWait
	replyClosedWait, replyRestartWait = closed, restart
	t.Cleanup(func() { replyClosedWait, replyRestartWait = c, r })
}

// stored is the conversation's messages as a fresh store reads them from
// the folder: what the next start finds.
func stored(t *testing.T, m *Module, conv string) []conversations.Message {
	t.Helper()
	s := conversations.New(m.A.Cfg.IndexBase, m.A.Cfg.KBRoot, conversations.Hooks{})
	c := s.Get(conv)
	if c == nil {
		t.Fatalf("the next start finds no conversation %s", conv)
	}
	return c.Messages
}

func replyIn(ms []conversations.Message, parent string) *conversations.Message {
	for i := range ms {
		if ms[i].Role == "assistant" && ms[i].ParentID != nil && *ms[i].ParentID == parent {
			return &ms[i]
		}
	}
	return nil
}

func messageOf(ms []conversations.Message, id string) *conversations.Message {
	for i := range ms {
		if ms[i].ID == id {
			return &ms[i]
		}
	}
	return nil
}

// A reply under way when the person's own Studio is closed is ended after
// a moment and stored with what it had, its notice under it, and the next
// start reads it so; nothing waits the 20 s.
func TestAReplyUnderWayWhenTheStudioIsClosedIsStoredWithWhatItHad(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	stopWaits(t, 300*time.Millisecond, 20*time.Second)
	never := make(chan struct{})
	r := text("Part one.", " Part two.")
	r.wait = never
	gw.load([]reply{r})
	leave, gone := startReplyAs(t, srv.URL, "c-close", "u1", "Write the long report.")
	until(t, "the first words", func() bool {
		g := generatingOf(t, srv.URL, "c-close")
		return g != nil && strings.Contains(asString(g["content"]), "Part one.")
	})
	// The window closes: its page goes, then the server is stopped.
	leave()
	<-gone
	start := time.Now()
	m.A.Drain("SIGTERM", 20*time.Second)
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("the stop took %v", d)
	}
	ms := stored(t, m, "c-close")
	got := replyIn(ms, "u1")
	if got == nil {
		t.Fatalf("no reply stored: %+v", ms)
	}
	want := "Part one.\n\n" + replyClosedNotice
	if got.Content == nil || *got.Content != want || got.FinishReason != "closed" {
		t.Fatalf("stored reply = %q (%s), want %q (closed)", deref(got.Content), got.FinishReason, want)
	}
	if u := messageOf(ms, "u1"); u == nil || u.Unsent {
		t.Fatalf("the person's message = %+v, want it kept as sent", u)
	}
}

// Several replies under way at once are each stored.
func TestSeveralRepliesUnderWayAreEachStored(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	stopWaits(t, 300*time.Millisecond, 20*time.Second)
	never := make(chan struct{})
	var rs []reply
	for _, w := range []string{"First chat.", "Second chat.", "Third chat."} {
		r := text(w, " More.")
		r.wait = never
		rs = append(rs, r)
	}
	gw.load(rs)
	convs := []string{"c-a", "c-b", "c-c"}
	for i, c := range convs {
		startReplyAs(t, srv.URL, c, "u1", "Question "+c)
		want := []string{"First chat.", "Second chat.", "Third chat."}[i]
		until(t, "the words of "+c, func() bool {
			g := generatingOf(t, srv.URL, c)
			return g != nil && asString(g["content"]) == want
		})
	}
	m.A.Drain("SIGTERM", 20*time.Second)
	for i, c := range convs {
		got := replyIn(stored(t, m, c), "u1")
		want := []string{"First chat.", "Second chat.", "Third chat."}[i] + "\n\n" + replyClosedNotice
		if got == nil || deref(got.Content) != want || got.FinishReason != "closed" {
			t.Fatalf("%s: stored reply = %+v, want %q", c, got, want)
		}
	}
}

// A reply whose provider has sent nothing yet: the person's message stays,
// kept as not sent, with the line that the Studio was closed before it
// answered; no empty reply is stored.
func TestAReplyWithNothingYetKeepsTheMessageAsNotAnswered(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	stopWaits(t, 300*time.Millisecond, 20*time.Second)
	never := make(chan struct{})
	gw.load([]reply{{frames: []any{delta(map[string]any{"role": "assistant"}), finish("stop")}, wait: never}})
	startReplyAs(t, srv.URL, "c-none", "u1", "Are you there?")
	until(t, "the reply to begin", func() bool { return generatingOf(t, srv.URL, "c-none") != nil })
	m.A.Drain("SIGTERM", 20*time.Second)
	ms := stored(t, m, "c-none")
	if got := replyIn(ms, "u1"); got != nil {
		t.Fatalf("a reply was stored: %+v", got)
	}
	u := messageOf(ms, "u1")
	if u == nil || !u.Unsent || u.Refused != (&studioStop{}).unanswered() {
		t.Fatalf("the person's message = %+v, want it kept as not sent with why", u)
	}
}

// Who is left decides the wait: a restart, and a Studio the platform runs,
// keep the long one, and the reply is stored after it as restarted (or
// closed), where before it was lost.
func TestARestartOrADeploymentWaitsLongerAndStoresTheReply(t *testing.T) {
	cases := []struct {
		name, reason, reasonStored string
		env                        map[string]string
	}{
		{"a restart", "restart", "restarted", nil},
		{"a deployment's stop", "SIGTERM", "closed", map[string]string{"PW_PLATFORM_HOST": "platform.example.com"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, srv, gw, _ := newTestModule(t, c.env)
			stopWaits(t, 100*time.Millisecond, 1500*time.Millisecond)
			never := make(chan struct{})
			r := text("Half of it.", " The rest.")
			r.wait = never
			gw.load([]reply{r})
			startReplyAs(t, srv.URL, "c-long", "u1", "Go on.")
			until(t, "the first words", func() bool {
				g := generatingOf(t, srv.URL, "c-long")
				return g != nil && asString(g["content"]) == "Half of it."
			})
			start := time.Now()
			m.A.Drain(c.reason, 20*time.Second)
			if d := time.Since(start); d < 1400*time.Millisecond || d > 5*time.Second {
				t.Fatalf("the stop took %v, want the long wait", d)
			}
			got := replyIn(stored(t, m, "c-long"), "u1")
			if got == nil || got.FinishReason != c.reasonStored || !strings.HasPrefix(deref(got.Content), "Half of it.\n\n*The Studio ") {
				t.Fatalf("stored reply = %+v", got)
			}
		})
	}
}

// A message sent while the reply runs, which waits in the chat's queue, is
// kept as a message not sent when the stop ends the reply: no page is left
// to send it after.
func TestAMessageWaitingForTheReplyIsKeptAsNotSent(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	stopWaits(t, 300*time.Millisecond, 20*time.Second)
	never := make(chan struct{})
	r := text("Working on it.", " Done.")
	r.wait = never
	gw.load([]reply{r})
	startReplyAs(t, srv.URL, "c-queue", "u1", "Start the report.")
	until(t, "the first words", func() bool {
		g := generatingOf(t, srv.URL, "c-queue")
		return g != nil && asString(g["content"]) == "Working on it."
	})
	if code, out, _ := send(t, http.MethodPost, srv.URL+"/api/chat/steer", `{"conversationId":"c-queue","id":"q1","text":"Add the costs too."}`); code != 200 {
		t.Fatalf("steer: %d %v", code, out)
	}
	m.A.Drain("SIGTERM", 20*time.Second)
	ms := stored(t, m, "c-queue")
	var kept *conversations.Message
	for i := range ms {
		if ms[i].Role == "user" && deref(ms[i].Content) == "Add the costs too." {
			kept = &ms[i]
		}
	}
	if kept == nil || !kept.Unsent {
		t.Fatalf("the waiting message = %+v, want it kept as not sent: %+v", kept, ms)
	}
}

// The next turn's history: a reply's notice does not go to the model, a
// reply with no words is not sent as an empty message, and no tool call
// goes on (so none without its result).
func TestHistoryLeavesOutNoticesEmptyRepliesAndToolCalls(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	// The Studio's own history, with the stand-in's gateway.
	m.Tools = goHistory{m.Tools.(fakeTools), goTools{m}}
	gw.load([]reply{text("Fine.")})
	msgs := []any{
		map[string]any{"role": "user", "content": "First question."},
		map[string]any{"role": "assistant", "content": "Half an answer.\n\n" + replyClosedNotice},
		map[string]any{"role": "user", "content": "Second question."},
		map[string]any{"role": "assistant", "content": "", "tool_calls": []any{map[string]any{"id": "call_1", "type": "function", "function": map[string]any{"name": "search_kb", "arguments": "{}"}}}},
		map[string]any{"role": "assistant", "content": "Looking.", "tool_calls": []any{map[string]any{"id": "call_2", "type": "function", "function": map[string]any{"name": "search_kb", "arguments": "{}"}}}},
		map[string]any{"role": "assistant", "content": ""},
		map[string]any{"role": "user", "content": "Go on."},
	}
	out := post(t, srv.URL, map[string]any{"model": "test-model", "messages": msgs})
	if len(gw.requests) == 0 {
		t.Fatalf("no model call: %s", out)
	}
	var req struct {
		Messages []struct {
			Role      string          `json:"role"`
			Content   json.RawMessage `json:"content"`
			ToolCalls json.RawMessage `json:"tool_calls"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(gw.requests[0], &req); err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, x := range req.Messages {
		if x.Role == "system" {
			continue
		}
		var c string
		json.Unmarshal(x.Content, &c)
		if x.Role == "assistant" && strings.TrimSpace(c) == "" {
			t.Errorf("an empty assistant message went to the model")
		}
		if len(x.ToolCalls) > 0 && string(x.ToolCalls) != "null" {
			t.Errorf("a tool call went to the model: %s", x.ToolCalls)
		}
		if strings.Contains(c, "The Studio was closed") {
			t.Errorf("the notice went to the model: %q", c)
		}
		said = append(said, x.Role+": "+c)
	}
	want := []string{"user: First question.", "assistant: Half an answer.", "user: Second question.", "assistant: Looking.", "user: Go on."}
	if strings.Join(said, "|") != strings.Join(want, "|") {
		t.Fatalf("history = %q, want %q", said, want)
	}
}

func asString(v any) string { s, _ := v.(string); return s }

// goHistory is the stand-in tool layer with the Studio's own Begin, which
// makes the history the model is sent.
type goHistory struct {
	fakeTools
	g goTools
}

func (h goHistory) Begin(r *http.Request, in map[string]any) (*Begin, error) { return h.g.Begin(r, in) }

// modelHistory is the history the model is sent for msgs, as role: words.
func modelHistory(t *testing.T, msgs []any) []string {
	t.Helper()
	m, srv, gw, _ := newTestModule(t, nil)
	m.Tools = goHistory{m.Tools.(fakeTools), goTools{m}}
	gw.load([]reply{text("Fine.")})
	if out := post(t, srv.URL, map[string]any{"model": "test-model", "messages": msgs}); len(gw.requests) == 0 {
		t.Fatalf("no model call: %s", out)
	}
	var req struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(gw.requests[0], &req); err != nil {
		t.Fatal(err)
	}
	var said []string
	for _, x := range req.Messages {
		if x.Role == "system" {
			continue
		}
		var c string
		json.Unmarshal(x.Content, &c)
		said = append(said, x.Role+": "+c)
	}
	return said
}

// A reply left out of the history (no words, or tool calls alone) does not
// leave two messages of the person's side by side: they go as one, so the
// roles alternate strictly, with both messages' words.
func TestHistoryAlternatesWhereAReplyIsLeftOut(t *testing.T) {
	cases := []struct {
		name  string
		reply map[string]any
	}{
		{"a reply of tool calls alone", map[string]any{"role": "assistant", "content": "", "tool_calls": []any{map[string]any{"id": "call_1", "type": "function", "function": map[string]any{"name": "search_kb", "arguments": "{}"}}}}},
		{"a reply with no words", map[string]any{"role": "assistant", "content": ""}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			said := modelHistory(t, []any{
				map[string]any{"role": "user", "content": "Find the plan."},
				map[string]any{"role": "assistant", "content": "Here it is."},
				map[string]any{"role": "user", "content": "Now the budget."},
				c.reply,
				map[string]any{"role": "user", "content": "And the dates."},
			})
			want := []string{"user: Find the plan.", "assistant: Here it is.", "user: Now the budget.\n\nAnd the dates."}
			if strings.Join(said, "|") != strings.Join(want, "|") {
				t.Fatalf("history = %q, want %q", said, want)
			}
			for i := 1; i < len(said); i++ {
				if strings.SplitN(said[i], ":", 2)[0] == strings.SplitN(said[i-1], ":", 2)[0] {
					t.Fatalf("roles do not alternate at %d: %q", i, said)
				}
			}
		})
	}
}

// The notice under a reply cut inside a code block comes after the block,
// closed by the fence that opened it.
func TestTheNoticeClosesAnOpenCodeBlock(t *testing.T) {
	s := &studioStop{}
	cases := []struct{ name, in, want string }{
		{"no block", "Some words.", "Some words.\n\n" + replyClosedNotice},
		{"a closed block", "```go\nx := 1\n```\nAfter.", "```go\nx := 1\n```\nAfter.\n\n" + replyClosedNotice},
		{"an open block", "Here:\n```go\nx := 1\n", "Here:\n```go\nx := 1\n```\n\n" + replyClosedNotice},
		{"an open block of tildes with backticks inside", "~~~~md\n```\ninner\n```\nmore", "~~~~md\n```\ninner\n```\nmore\n~~~~\n\n" + replyClosedNotice},
		{"an open block of four backticks", "````\n```\nshown\n```\n", "````\n```\nshown\n```\n````\n\n" + replyClosedNotice},
		{"an indented fence", "  ```sh\nls\n", "  ```sh\nls\n```\n\n" + replyClosedNotice},
		{"a shorter line does not close", "````\ncode\n```\nstill code", "````\ncode\n```\nstill code\n````\n\n" + replyClosedNotice},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := withNotice(c.in, s); got != c.want {
				t.Fatalf("withNotice(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
	if got := withoutNotice(withNotice("```\ncode", s)); got != "```\ncode\n```" {
		t.Fatalf("withoutNotice = %q", got)
	}
}
