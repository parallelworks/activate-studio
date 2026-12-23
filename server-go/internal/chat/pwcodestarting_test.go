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
func streamFor(t *testing.T, base, convID, text string) (context.CancelFunc, chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	b, _ := json.Marshal(first(convID, text, true))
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
