package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// The daemon's stages of a new chat's first message once the Studio has
// it: before the target (its second status: the first is the engine's
// check, before the message is recorded), as its session is made, after
// it, and as the message is handed.
var startStages = []string{"GET /v1/status#2", "POST /v1/sessions", "GET /v1/sessions/s1", "POST /v1/sessions/s1/messages"}

// holdAt holds the daemon at a request to stage ("#n" for its nth) until
// release closes; reached closes as it comes.
func holdAt(f *fakePW, stage string) (reached, release chan struct{}) {
	reached, release = make(chan struct{}), make(chan struct{})
	route, nth := stage, 1
	if i := strings.Index(stage, "#"); i > 0 {
		route, nth = stage[:i], int(stage[i+1]-'0')
	}
	var once sync.Once
	seen := 0
	f.mu.Lock()
	f.before = func(r string) {
		if r != route {
			return
		}
		f.mu.Lock()
		seen++
		at := seen == nth
		f.mu.Unlock()
		if at {
			once.Do(func() { close(reached); <-release })
		}
	}
	f.mu.Unlock()
	return reached, release
}

// streamFor posts a new chat's first message as the page does, and
// returns the cancel of the page's request and its end.
func streamFor(t *testing.T, base, convID, text string, more ...any) (context.CancelFunc, chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	b, _ := json.Marshal(first(convID, text, true, more...))
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/chat/stream", bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		if res, err := http.DefaultClient.Do(req); err == nil {
			_, _ = io.Copy(io.Discard, res.Body)
			res.Body.Close()
		}
	}()
	return cancel, ended
}

func userMessage(c *conversations.Conversation, id string) *conversations.Message {
	for i := range c.Messages {
		if c.Messages[i].ID == id {
			return &c.Messages[i]
		}
	}
	return nil
}

func awaitClose(t *testing.T, ch chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(15 * time.Second):
		t.Fatalf("no %s", what)
	}
}

// A page that lets go of its request as a new piko chat's first message
// starts leaves the message going to piko: it reaches the session once, at
// whichever stage the page went, and is not marked unsent; the reply is
// stored for the page that comes back.
func TestAFirstMessageReachesPikoOnceWhenThePageLetsGo(t *testing.T) {
	for _, stage := range startStages {
		t.Run(stage, func(t *testing.T) {
			f := &fakePW{script: helloTurn}
			m, base := pwModule(t, f, nil)
			c := m.Conv.Create(nil, "")
			reached, release := holdAt(f, stage)
			cancel, ended := streamFor(t, base, c.ID, "take the tide")
			awaitClose(t, reached, "request at "+stage)
			cancel()
			awaitClose(t, ended, "end of the page's request")
			time.Sleep(50 * time.Millisecond)
			close(release)
			until(t, "the turn to be followed to its end", func() bool {
				f.mu.Lock()
				n := len(f.messages)
				f.mu.Unlock()
				return n > 0 && !m.following(c.ID)
			})
			time.Sleep(100 * time.Millisecond)
			f.mu.Lock()
			sent := append([]string(nil), f.messages...)
			f.mu.Unlock()
			if len(sent) != 1 || sent[0] != "take the tide" {
				t.Fatalf("sent %q", sent)
			}
			now := m.Conv.Get(c.ID)
			u := userMessage(now, "u1")
			if u == nil || u.Unsent || u.UnsentIn != "" {
				t.Fatalf("the message: %+v", u)
			}
			if last := now.Messages[len(now.Messages)-1]; last.Role != "assistant" || last.Text() != "Hello" {
				t.Errorf("the reply: %q %q", last.Role, last.Text())
			}
		})
	}
}

// Stop as the message starts: before it is sent it does not reach piko;
// as it is sent, its turn is interrupted.
func TestStopAsAFirstMessageStarts(t *testing.T) {
	for _, stage := range startStages {
		t.Run(stage, func(t *testing.T) {
			f := &fakePW{script: helloTurn}
			m, base := pwModule(t, f, nil)
			c := m.Conv.Create(nil, "")
			reached, release := holdAt(f, stage)
			cancel, ended := streamFor(t, base, c.ID, "take the tide")
			defer cancel()
			awaitClose(t, reached, "request at "+stage)
			type answer struct {
				code int
				out  map[string]any
			}
			stopped := make(chan answer, 1)
			go func() {
				code, out, _ := send(t, http.MethodPost, base+"/api/chat/conversations/"+c.ID+"/stop", "")
				stopped <- answer{code, out}
			}()
			// The page aborts its request as it sends Stop.
			time.Sleep(50 * time.Millisecond)
			cancel()
			awaitClose(t, ended, "end of the page's request")
			close(release)
			var a answer
			select {
			case a = <-stopped:
			case <-time.After(30 * time.Second):
				t.Fatal("Stop did not answer")
			}
			if a.code != 200 || a.out["stopped"] != true {
				t.Fatalf("stop: %d %v", a.code, a.out)
			}
			until(t, "the start to end", func() bool { return !m.following(c.ID) })
			f.mu.Lock()
			sent, interrupts := len(f.messages), f.interrupts
			f.mu.Unlock()
			if stage == "POST /v1/sessions/s1/messages" {
				if sent != 1 || interrupts != 1 {
					t.Fatalf("sent as it was stopped: sent %d, interrupted %d", sent, interrupts)
				}
				return
			}
			if sent != 0 {
				t.Fatalf("a stopped message reached piko: %d", sent)
			}
		})
	}
}

// A command a new chat starts with is the page's to run in the session's
// view; where the page has gone by the time the session is there, it is
// kept in the chat, unsent, with Retry, and nothing is sent.
func TestACommandWhosePageHasGoneIsKept(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	reached, release := holdAt(f, "GET /v1/sessions/s1/state")
	cancel, ended := streamFor(t, base, c.ID, "/plan say the tide")
	awaitClose(t, reached, "the session's state")
	cancel()
	awaitClose(t, ended, "end of the page's request")
	time.Sleep(50 * time.Millisecond)
	close(release)
	until(t, "the command to be kept", func() bool {
		u := userMessage(m.Conv.Get(c.ID), "u1")
		return u != nil && u.Unsent
	})
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.messages) != 0 {
		t.Errorf("sent %q", f.messages)
	}
}

// A second message sent while the first one's start runs on waits for it,
// then goes to the session it made: one session, both messages, in their
// order, once each.
func TestASecondMessageWaitsForTheFirstsStart(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	reached, release := holdAt(f, "POST /v1/sessions")
	cancel, ended := streamFor(t, base, c.ID, "take the tide")
	awaitClose(t, reached, "the session being made")
	cancel()
	awaitClose(t, ended, "end of the first page's request")
	_, ended2 := streamFor(t, base, c.ID, "and the moon", "userMessageId", "u2", "parentMessageId", "u1",
		"messages", []any{map[string]any{"role": "user", "content": "take the tide"}, map[string]any{"role": "user", "content": "and the moon"}})
	time.Sleep(200 * time.Millisecond)
	close(release)
	awaitClose(t, ended2, "end of the second request")
	until(t, "both turns to end", func() bool {
		f.mu.Lock()
		n := len(f.messages)
		f.mu.Unlock()
		return n >= 2 && !m.following(c.ID)
	})
	time.Sleep(100 * time.Millisecond)
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.created) != 1 || len(f.messages) != 2 || f.messages[0] != "take the tide" || f.messages[1] != "and the moon" {
		t.Fatalf("sessions %d, sent %q", len(f.created), f.messages)
	}
	for _, id := range []string{"u1", "u2"} {
		if u := userMessage(m.Conv.Get(c.ID), id); u == nil || u.Unsent {
			t.Errorf("%s: %+v", id, u)
		}
	}
}

// Stop on the first message as it starts, then a second: the first does
// not reach piko, and the second goes once, to the one session.
func TestASecondMessageAfterStopOnTheFirst(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	reached, release := holdAt(f, "GET /v1/status#2")
	cancel, ended := streamFor(t, base, c.ID, "take the tide")
	awaitClose(t, reached, "the target")
	cancel()
	awaitClose(t, ended, "end of the first page's request")
	stopped := make(chan int, 1)
	go func() {
		code, _, _ := send(t, http.MethodPost, base+"/api/chat/conversations/"+c.ID+"/stop", "")
		stopped <- code
	}()
	if code := <-stopped; code != 200 {
		t.Fatalf("stop: %d", code)
	}
	close(release)
	_, ended2 := streamFor(t, base, c.ID, "and the moon", "userMessageId", "u2", "parentMessageId", "u1",
		"messages", []any{map[string]any{"role": "user", "content": "take the tide"}, map[string]any{"role": "user", "content": "and the moon"}})
	awaitClose(t, ended2, "end of the second request")
	until(t, "its turn to end", func() bool { return !m.following(c.ID) })
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.created) != 1 || len(f.messages) != 1 || !strings.Contains(f.messages[0], "and the moon") {
		t.Fatalf("sessions %d, sent %q", len(f.created), f.messages)
	}
}

// A Retry of a message on its way is a new message with its parent: it is
// refused, and the message goes once.
func TestARetryOfAMessageOnItsWayIsRefused(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	reached, release := holdAt(f, "POST /v1/sessions")
	cancel, ended := streamFor(t, base, c.ID, "take the tide")
	awaitClose(t, reached, "the session being made")
	cancel()
	awaitClose(t, ended, "end of the page's request")
	out := post(t, base, first(c.ID, "take the tide", true, "userMessageId", "u9"))
	close(release)
	if !strings.Contains(out, "on its way to piko already") {
		t.Fatalf("retry: %s", out)
	}
	until(t, "the turn to end", func() bool {
		f.mu.Lock()
		n := len(f.messages)
		f.mu.Unlock()
		return n > 0 && !m.following(c.ID)
	})
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.messages) != 1 {
		t.Fatalf("sent %q", f.messages)
	}
	if userMessage(m.Conv.Get(c.ID), "u9") != nil {
		t.Errorf("the retry was recorded")
	}
}

// While a piko message is on its way, and while its turn runs, the chat
// says piko is at work, for a page whose connection dropped.
func TestGeneratingSaysPikoIsAtWork(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	reached, release := holdAt(f, "POST /v1/sessions")
	cancel, ended := streamFor(t, base, c.ID, "take the tide")
	defer cancel()
	awaitClose(t, reached, "the session being made")
	var g map[string]any
	res, err := http.Get(base + "/api/chat/conversations/" + c.ID + "/generating")
	if err != nil {
		t.Fatal(err)
	}
	_ = json.NewDecoder(res.Body).Decode(&g)
	res.Body.Close()
	close(release)
	if g["piko"] != true || g["messageId"] != "piko-u1" || g["content"] != "" {
		t.Fatalf("generating: %v", g)
	}
	awaitClose(t, ended, "end of the request")
	until(t, "the turn to end", func() bool { return !m.following(c.ID) })
	if out := get(t, base+"/api/chat/conversations/"+c.ID+"/generating"); out != nil {
		t.Errorf("after: %v", out)
	}
}

// Two windows on one chat, each sending its own first message while the
// other's starts: the same parent, other words. Neither is a Retry of the
// other: both go, in their order, once each, to one session.
func TestTwoWindowsSendingAtOnce(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	reached, release := holdAt(f, "POST /v1/sessions")
	_, ended := streamFor(t, base, c.ID, "take the tide")
	awaitClose(t, reached, "the session being made")
	out := make(chan string, 1)
	go func() { out <- post(t, base, first(c.ID, "and the moon", true, "userMessageId", "u2")) }()
	time.Sleep(200 * time.Millisecond)
	close(release)
	awaitClose(t, ended, "end of the first window's request")
	if second := <-out; strings.Contains(second, "event: error") {
		t.Fatalf("the second window's message: %s", second)
	}
	until(t, "both turns to end", func() bool {
		f.mu.Lock()
		n := len(f.messages)
		f.mu.Unlock()
		return n >= 2 && !m.following(c.ID)
	})
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.created) != 1 || len(f.messages) != 2 || f.messages[0] != "take the tide" || !strings.Contains(f.messages[1], "and the moon") {
		t.Fatalf("sessions %d, sent %q", len(f.created), f.messages)
	}
}

// A message that waits for the one before it, stopped by the person, ends
// with no error: after their own Stop nothing more is to be said.
func TestAWaitingMessageStoppedSaysNothing(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	reached, release := holdAt(f, "POST /v1/sessions")
	defer close(release)
	_, _ = streamFor(t, base, c.ID, "take the tide")
	awaitClose(t, reached, "the session being made")
	out := make(chan string, 1)
	go func() {
		out <- post(t, base, first(c.ID, "and the moon", true, "userMessageId", "u2", "parentMessageId", "u1",
			"messages", []any{map[string]any{"role": "user", "content": "take the tide"}, map[string]any{"role": "user", "content": "and the moon"}}))
	}()
	until(t, "the second to wait", func() bool {
		m.pw.mu.Lock()
		defer m.pw.mu.Unlock()
		return len(m.pw.starts[c.ID]) == 2
	})
	go func() {
		if res, err := http.Post(base+"/api/chat/conversations/"+c.ID+"/stop", "application/json", nil); err == nil {
			res.Body.Close()
		}
	}()
	second := <-out
	if strings.Contains(second, "event: error") || !strings.Contains(second, `"finishReason":"stopped"`) {
		t.Fatalf("the stopped message said: %s", second)
	}
}
