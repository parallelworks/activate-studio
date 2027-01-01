//go:build !windows

package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/pwstand"
)

// standBed is a chat whose session is on the platform stand-in's pw code
// daemon (internal/pwstand), which steers as pw code does; its model
// answers "Answer to: " and what it was asked.
type standBed struct {
	m             *Module
	base, session string
	conv          string
	pw            pwcode.Client
}

func newStandBed(t *testing.T) *standBed { t.Helper(); return newStandBedOn(t, nil) }

// newStandBedOn is newStandBed with wrap in front of the daemon.
func newStandBedOn(t *testing.T, wrap func(http.Handler) http.Handler) *standBed {
	t.Helper()
	home := t.TempDir()
	env := map[string]string{"HOME": home, "PWSTAND_RETRY_SCALE": "0"}
	getenv := func(k string) string { return env[k] }
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		json.NewDecoder(r.Body).Decode(&q)
		asked := ""
		if n := len(q.Messages); n > 0 {
			asked = q.Messages[n-1].Content
		}
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": "Answer to: " + asked}}}})
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", b)
	}))
	t.Cleanup(model.Close)
	if err := pwstand.WriteIdentity(getenv, "stand", pwstand.Identity{Server: model.URL, APIKey: "key-stand"}); err != nil {
		t.Fatal(err)
	}
	var daemon http.Handler = pwstand.Handler(getenv)
	if wrap != nil {
		daemon = wrap(daemon)
	}
	m, base, _ := pwModuleOn(t, daemon, map[string]string{"PWCODE_MODEL": "stand/model-a"})
	// The Studio's tools, which the session reaches, are this test's.
	u, _ := url.Parse(base)
	m.A.Cfg.Port, _ = strconv.Atoi(u.Port())
	m.A.Cfg.Host = "127.0.0.1"
	b := &standBed{m: m, base: base, pw: pwSites().Daemon.Local()}
	v, err := b.pw.Call(context.Background(), http.MethodPost, "/v1/sessions", map[string]any{"workspace": "~", "model": "stand/model-a"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	b.session = jsonv.String(jsonv.Path(v, "id"))
	b.conv = m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: b.session, Workspace: home, Model: "stand/model-a"}).ID
	return b
}

// view is a request from the session's view in the chat.
func (b *standBed) view(t *testing.T, method, rest string, body any) map[string]any {
	t.Helper()
	s := ""
	if body != nil {
		j, _ := json.Marshal(body)
		s = string(j)
	}
	code, out, _ := send(t, method, b.base+"/api/code/machines/"+directMachine+"/sessions/"+b.session+rest, s)
	if code >= 300 {
		t.Fatalf("%s %s: %d %v", method, rest, code, out)
	}
	return out
}

// direct is a request to the session not through the Studio, as a terminal
// on the machine makes it.
func (b *standBed) direct(t *testing.T, method, rest string, body any) any {
	t.Helper()
	v, err := b.pw.Call(context.Background(), method, "/v1/sessions/"+b.session+rest, body, 0)
	if err != nil {
		t.Fatalf("%s %s: %v", method, rest, err)
	}
	return v
}

func (b *standBed) status(t *testing.T) string {
	d, err := pwcode.GetSession(context.Background(), b.pw, b.session)
	if err != nil {
		t.Fatal(err)
	}
	return jsonv.String(jsonv.Path(d, "status"))
}

func (b *standBed) running(t *testing.T) {
	t.Helper()
	until(t, "the turn to run", func() bool { return b.status(t) == "running" })
}

// ended waits for the session to be idle and the chat to have every reply.
func (b *standBed) ended(t *testing.T) {
	t.Helper()
	until(t, "the turns to end", func() bool { return b.status(t) == "idle" && !b.m.following(b.conv) })
}

func (b *standBed) steer(t *testing.T, text string) string {
	t.Helper()
	out := b.view(t, http.MethodPost, "/direction", map[string]any{"text": text})
	if out["delivered"] != true {
		t.Fatalf("%q not delivered: %v", text, out)
	}
	id, _ := out["id"].(string)
	return id
}

func (b *standBed) history(t *testing.T) []any {
	d, err := pwcode.GetSession(context.Background(), b.pw, b.session)
	if err != nil {
		t.Fatal(err)
	}
	return jsonv.Arr(jsonv.Path(d, "history"))
}

// Three messages in one turn, the last two steered into it from the
// session's view and handed to it at once: the chat had only the first.
func TestEveryMessageOfATurnIsInTheChat(t *testing.T) {
	b := newStandBed(t)
	b.view(t, http.MethodPost, "/messages", map[string]any{"text": "take 3s alpha one"})
	b.running(t)
	b.steer(t, "bravo two")
	b.steer(t, "charlie three")
	b.view(t, http.MethodPost, "/direction/now", map[string]any{})
	b.ended(t)
	want := "take 3s alpha one | bravo two | charlie three | Answer to: bravo two\ncharlie three"
	if got, beside := thread(b.m, b.conv); got != want || beside != 0 {
		t.Fatalf("chat: %q (%d beside it), want %q", got, beside, want)
	}
	c := b.m.Conv.Get(b.conv)
	turn := c.Messages[0].PikoTurn
	for _, msg := range c.Messages {
		if msg.Role == "user" && (turn == "" || msg.PikoTurn != turn) {
			t.Errorf("%q is marked with turn %q, the first with %q", msg.Text(), msg.PikoTurn, turn)
		}
	}
	if last := c.Messages[len(c.Messages)-1]; last.Role != "assistant" || c.PWCode.LastMessage != last.ID {
		t.Errorf("the reply is not last: %+v, last heard %q", last, c.PWCode.LastMessage)
	}
}

// One steered while the model writes is read at its next step, after the
// reply it was writing; it is named in the chat as it was written, its
// pictures by their placeholders as a message sent from the view is.
func TestAMessageReadAtTheNextStepIsInTheChat(t *testing.T) {
	b := newStandBed(t)
	b.view(t, http.MethodPost, "/messages", map[string]any{"text": "take 2s look"})
	b.running(t)
	b.steer(t, "and at [Image #1]")
	b.ended(t)
	got, beside := thread(b.m, b.conv)
	if !strings.HasPrefix(got, "take 2s look | and at [Image #1] | Answer to: ") || strings.Count(got, " | ") != 2 || beside != 0 {
		t.Fatalf("chat: %q (%d beside it)", got, beside)
	}
}

// Text taken back before the model read it is not in the chat.
func TestWithdrawnTextIsNotInTheChat(t *testing.T) {
	b := newStandBed(t)
	b.view(t, http.MethodPost, "/messages", map[string]any{"text": "take 3s one"})
	b.running(t)
	id := b.steer(t, "two")
	if out := b.view(t, http.MethodPost, "/direction/withdraw", map[string]any{"ids": []string{id}}); fmt.Sprint(out["withdrawn"]) != "["+id+"]" {
		t.Fatalf("withdrawn: %v", out)
	}
	b.steer(t, "three")
	b.view(t, http.MethodPost, "/direction/now", map[string]any{})
	b.ended(t)
	if got, beside := thread(b.m, b.conv); got != "take 3s one | three | Answer to: three" || beside != 0 {
		t.Fatalf("chat: %q (%d beside it)", got, beside)
	}
}

// The history read again (the chat opened again, in two windows, after a
// restart) adds nothing twice; two messages that say the same are two.
func TestTheHistoryReadAgainAddsNothingTwice(t *testing.T) {
	b := newStandBed(t)
	b.view(t, http.MethodPost, "/messages", map[string]any{"text": "take 3s go"})
	b.running(t)
	b.steer(t, "continue")
	b.steer(t, "continue")
	b.view(t, http.MethodPost, "/direction/now", map[string]any{})
	b.ended(t)
	want := "take 3s go | continue | continue | Answer to: continue\ncontinue"
	if got, _ := thread(b.m, b.conv); got != want {
		t.Fatalf("chat: %q, want %q", got, want)
	}
	// The chat as the Studio reads it again at a restart, its turns marked.
	b.m.Conv = conversations.New(b.m.A.Cfg.IndexBase, b.m.A.Cfg.KBRoot, conversations.Hooks{})
	if c := b.m.Conv.Get(b.conv); c == nil || len(c.Messages) != 4 || c.Messages[2].PikoTurn == "" || c.Messages[2].PikoTurn != c.Messages[0].PikoTurn {
		t.Fatalf("read again: %+v", c)
	}
	for range 3 {
		b.m.fillFromHistory(b.conv, b.session, b.history(t), "", nil)
	}
	// Opened as the page opens it, and read by the session's own route.
	for _, rest := range []string{"/transcript", ""} {
		b.m.pw.mu.Lock()
		b.m.pw.filled = nil
		b.m.pw.mu.Unlock()
		b.view(t, http.MethodGet, rest, nil)
		b.m.pw.bg.Wait()
	}
	if got, beside := thread(b.m, b.conv); got != want || beside != 0 {
		t.Fatalf("chat: %q (%d beside it), want %q", got, beside, want)
	}
}

// A message sent while a turn runs waits for its own turn, after what was
// steered into the one running and that turn's reply.
func TestAMessageBehindATurnFollowsWhatWasSteeredIntoIt(t *testing.T) {
	b := newStandBed(t)
	b.view(t, http.MethodPost, "/messages", map[string]any{"text": "take 3s one"})
	b.running(t)
	b.view(t, http.MethodPost, "/messages", map[string]any{"text": "two"})
	b.steer(t, "three")
	b.view(t, http.MethodPost, "/direction/now", map[string]any{})
	b.ended(t)
	if got, beside := thread(b.m, b.conv); got != "take 3s one | three | Answer to: three | two | Answer to: two" || beside != 0 {
		t.Fatalf("chat: %q (%d beside it)", got, beside)
	}
}

// A message steered from the view into a turn the chat's page began.
func TestAMessageSteeredIntoAPageTurnIsInTheChat(t *testing.T) {
	b := newStandBed(t)
	// The page's first message makes the chat's session, with the Studio's
	// tools.
	post(t, b.base, map[string]any{"conversationId": b.conv, "userMessageId": "u0",
		"messages": []any{map[string]any{"role": "user", "content": "hello first"}}})
	c := b.m.Conv.Get(b.conv)
	b.session = c.PWCode.Session
	last := c.Messages[len(c.Messages)-1].ID
	done := make(chan string, 1)
	go func() {
		done <- post(t, b.base, map[string]any{"conversationId": b.conv, "userMessageId": "u1", "parentMessageId": last,
			"messages": []any{map[string]any{"role": "user", "content": "hello first"}, map[string]any{"role": "assistant", "content": "Answer to: hello first"},
				map[string]any{"role": "user", "content": "take 3s from the page"}}})
	}()
	b.running(t)
	b.steer(t, "and this")
	b.view(t, http.MethodPost, "/direction/now", map[string]any{})
	<-done
	b.ended(t)
	if got, beside := thread(b.m, b.conv); got != "hello first | Answer to: hello first | take 3s from the page | and this | Answer to: and this" || beside != 0 {
		t.Fatalf("chat: %q (%d beside it)", got, beside)
	}
}

// A chat written before turns were marked, with only the first message of
// a turn that took more, has the rest when it is opened. A turn begun in a
// terminal is not the chat's, as before.
func TestAChatOfBeforeIsFilledWhenOpened(t *testing.T) {
	b := newStandBed(t)
	b.direct(t, http.MethodPost, "/messages", map[string]any{"text": "take 3s alpha one"})
	b.running(t)
	b.direct(t, http.MethodPost, "/direction", map[string]any{"text": "bravo two"})
	b.direct(t, http.MethodPost, "/direction/now", map[string]any{})
	until(t, "the turn to end", func() bool { return b.status(t) == "idle" })
	b.direct(t, http.MethodPost, "/messages", map[string]any{"text": "from a terminal"})
	until(t, "the terminal's turn to end", func() bool { return b.status(t) == "idle" })
	// As the Studio wrote it then.
	b.m.Conv.RecordUserTurn(b.conv, "pwu-1", "take 3s alpha one", nil, "")
	b.m.Conv.RecordReply(b.conv, conversations.Message{ID: "pwc-1", Role: "assistant", Content: sp("Answer to: bravo two"), ParentID: sp("pwu-1"), Timestamp: nowISO()})
	b.view(t, http.MethodGet, "/transcript", nil)
	want := "take 3s alpha one | bravo two | Answer to: bravo two"
	until(t, "the chat to be filled", func() bool { got, beside := thread(b.m, b.conv); return got == want && beside == 0 })
	b.m.pw.bg.Wait()
	if c := b.m.Conv.Get(b.conv); len(c.Messages) != 3 {
		t.Errorf("%d messages", len(c.Messages))
	}
}

// Two messages sent before a new chat's session is there wait for it in
// their order (the second behind the first's start), and one is steered
// into the first's turn: the steered one follows the first, the first's
// reply follows it, and the second, a turn of its own, comes after.
func TestASteeredMessageAndOneSentBeforeTheSession(t *testing.T) {
	reached, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var armed atomic.Bool
	b := newStandBedOn(t, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if armed.Load() && r.Method == http.MethodPost && r.URL.Path == "/v1/sessions" {
				once.Do(func() { close(reached); <-release })
			}
			h.ServeHTTP(w, r)
		})
	})
	// A new chat's session works in the library's folder.
	if err := os.MkdirAll(b.m.A.Cfg.KBRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	armed.Store(true)
	conv := b.m.Conv.Create(nil, "").ID
	_, ended1 := streamFor(t, b.base, conv, "take 3s tide one")
	awaitClose(t, reached, "the session being made")
	_, ended2 := streamFor(t, b.base, conv, "and two", "userMessageId", "u2", "parentMessageId", "u1",
		"messages", []any{map[string]any{"role": "user", "content": "take 3s tide one"}, map[string]any{"role": "user", "content": "and two"}})
	time.Sleep(200 * time.Millisecond)
	close(release)
	until(t, "the chat's session", func() bool { c := b.m.Conv.Get(conv); return c.PWCode != nil && c.PWCode.Session != "" })
	b.conv, b.session = conv, b.m.Conv.Get(conv).PWCode.Session
	b.running(t)
	b.steer(t, "steered three")
	b.view(t, http.MethodPost, "/direction/now", map[string]any{})
	awaitClose(t, ended1, "end of the first request")
	awaitClose(t, ended2, "end of the second request")
	b.ended(t)
	want := "take 3s tide one | steered three | Answer to: steered three | and two | Answer to: and two"
	if got, beside := thread(b.m, conv); got != want || beside != 0 {
		t.Fatalf("chat: %q (%d beside it), want %q", got, beside, want)
	}
}

// A message sent before the session was made, and so held until the
// session's first turn ends, tells piko nothing it has already taken: not
// a steer piko took into that turn (which its history gave the chat), and
// not the turn's reply. The message works out what it tells piko just
// after the first turn's end put the steer in the chat ("filled"), or
// recorded the reply ("recorded"), before the chat notes piko has seen them.
func TestAMessageHeldForTheFirstTurnRecapsNothingPikoTook(t *testing.T) {
	for _, stage := range []string{"filled", "recorded"} {
		t.Run(stage, func(t *testing.T) {
			reached, release := make(chan struct{}), make(chan struct{})
			held, letGo := make(chan struct{}), make(chan struct{})
			var once, holdOnce, goOnce sync.Once
			var armed atomic.Bool
			var checks atomic.Int32
			var told atomic.Value
			b := newStandBedOn(t, func(h http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if armed.Load() && r.Method == http.MethodPost && r.URL.Path == "/v1/sessions" {
						once.Do(func() { close(reached); <-release })
					}
					// The second message's check of the session, which comes
					// before it works out what to tell piko, waits.
					if armed.Load() && r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/mcp") && checks.Add(1) == 2 {
						holdOnce.Do(func() { close(held) })
						<-letGo
					}
					if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/messages") {
						body, _ := io.ReadAll(r.Body)
						r.Body = io.NopCloser(bytes.NewReader(body))
						if text := jsonv.String(jsonv.Path(mustDecode(body), "text")); strings.HasSuffix(text, "and two") {
							told.Store(text)
						}
					}
					h.ServeHTTP(w, r)
				})
			})
			if err := os.MkdirAll(b.m.A.Cfg.KBRoot, 0o755); err != nil {
				t.Fatal(err)
			}
			conv := b.m.Conv.Create(nil, "").ID
			// As the first turn's end reaches the stage, the second message
			// goes on, and is sent, before the end goes further.
			turnSettling = func(convID, at string) {
				if convID != conv || at != stage {
					return
				}
				goOnce.Do(func() {
					close(letGo)
					for end := time.Now().Add(5 * time.Second); told.Load() == nil && time.Now().Before(end); {
						time.Sleep(10 * time.Millisecond)
					}
				})
			}
			t.Cleanup(func() { turnSettling = nil })
			armed.Store(true)
			_, ended1 := streamFor(t, b.base, conv, "take 3s tide one")
			awaitClose(t, reached, "the session being made")
			_, ended2 := streamFor(t, b.base, conv, "and two", "userMessageId", "u2", "parentMessageId", "u1",
				"messages", []any{map[string]any{"role": "user", "content": "take 3s tide one"}, map[string]any{"role": "user", "content": "and two"}})
			time.Sleep(200 * time.Millisecond)
			close(release)
			until(t, "the chat's session", func() bool { c := b.m.Conv.Get(conv); return c.PWCode != nil && c.PWCode.Session != "" })
			b.conv, b.session = conv, b.m.Conv.Get(conv).PWCode.Session
			awaitClose(t, held, "the second message held at its check of the session")
			b.running(t)
			b.steer(t, "steered three")
			b.view(t, http.MethodPost, "/direction/now", map[string]any{})
			awaitClose(t, ended1, "end of the first request")
			awaitClose(t, ended2, "end of the second request")
			b.ended(t)
			if got, _ := told.Load().(string); got != "and two" {
				t.Fatalf("piko was told %q, want only the new message", got)
			}
			want := "take 3s tide one | steered three | Answer to: steered three | and two | Answer to: and two"
			if got, beside := thread(b.m, conv); got != want || beside != 0 {
				t.Fatalf("chat: %q (%d beside it), want %q", got, beside, want)
			}
		})
	}
}

func mustDecode(b []byte) any {
	v, _ := jsonv.Decode(b)
	return v
}

// The chat as the Studio reads it again at a restart.
func (b *standBed) restart() {
	b.m.Conv = conversations.New(b.m.A.Cfg.IndexBase, b.m.A.Cfg.KBRoot, conversations.Hooks{})
	b.m.pw.mu.Lock()
	b.m.pw.filled = nil
	b.m.pw.mu.Unlock()
}

// opened is the chat opened as the page opens it (its session's
// transcript), and filled.
func (b *standBed) opened(t *testing.T) {
	t.Helper()
	b.m.pw.mu.Lock()
	b.m.pw.filled = nil
	b.m.pw.mu.Unlock()
	b.view(t, http.MethodGet, "/transcript", nil)
	b.m.pw.bg.Wait()
}

// asV1236 makes the bed's chat one that v1.236 wrote, for a turn begun in
// the session with text: its message marked with piko's turn id and no id
// of piko's for the message, and the turn's last reply after it.
func (b *standBed) asV1236(t *testing.T, text, turn string) {
	t.Helper()
	reply := ""
	for _, x := range b.history(t) {
		if o := jsonv.Obj(x); jsonv.String(jsonv.Path(o, "kind")) == "assistant" && jsonv.String(jsonv.Path(o, "turnId")) == "" {
			reply = jsonv.String(jsonv.Path(o, "text"))
		}
	}
	c := b.m.Conv.Get(b.conv)
	b.m.Conv.Delete(map[string]bool{b.conv: true}, func(*conversations.Conversation) bool { return true })
	b.conv = b.m.Conv.CreateWith(nil, "", []conversations.Message{
		{ID: "pwu-1", Role: "user", Content: sp(text), Timestamp: nowISO(), PikoTurn: turn},
		{ID: "pwc-1", Role: "assistant", Content: sp(reply), ParentID: sp("pwu-1"), Timestamp: nowISO()},
	}, c.PWCode).ID
}

// A first message, one steered into its reply from the chat and one sent
// as direction from the session's view, as piko's history has them (no turn
// named on a message of the person's): the Studio's copy has the three in
// order and the reply after them, and the same read again after a restart.
func TestTheThreeMessagesOfATurnAsPikosHistoryHasThem(t *testing.T) {
	b := newStandBed(t)
	b.view(t, http.MethodPost, "/messages", map[string]any{"text": "take 2s alpha one"})
	b.running(t)
	b.steer(t, "bravo two")
	b.steer(t, "charlie three")
	b.ended(t)
	check := func(when string) {
		t.Helper()
		got, beside := thread(b.m, b.conv)
		if !strings.HasPrefix(got, "take 2s alpha one | bravo two | charlie three | ") || strings.Count(got, " | ") != 3 || beside != 0 {
			t.Fatalf("%s: chat %q (%d beside it)", when, got, beside)
		}
		c := b.m.Conv.Get(b.conv)
		if last := c.Messages[len(c.Messages)-1]; last.Role != "assistant" || len(c.Messages) != 4 {
			t.Fatalf("%s: the reply is not after the three: %+v", when, c.Messages)
		}
	}
	check("as the turn ended")
	b.restart()
	b.opened(t)
	b.opened(t)
	check("after a restart, opened twice")
}

// A chat v1.236 wrote, its turn marked with piko's turn id and no id of
// piko's for its message, has the message steered into that turn when it
// is opened, once.
func TestAChatOfV1236IsFilledWhenOpened(t *testing.T) {
	b := newStandBed(t)
	out := b.direct(t, http.MethodPost, "/messages", map[string]any{"text": "take 2s alpha one"})
	b.running(t)
	b.direct(t, http.MethodPost, "/direction", map[string]any{"text": "bravo two"})
	until(t, "the turn to end", func() bool { return b.status(t) == "idle" })
	b.asV1236(t, "take 2s alpha one", jsonv.String(jsonv.Path(out, "turnId")))
	want := "take 2s alpha one | bravo two | Answer to: bravo two"
	b.opened(t)
	b.opened(t)
	if got, beside := thread(b.m, b.conv); got != want || beside != 0 {
		t.Fatalf("chat: %q (%d beside it), want %q", got, beside, want)
	}
}

// The same, the Studio started again before the chat is opened, and again
// after: it is filled once.
func TestAChatOfV1236IsFilledAfterARestart(t *testing.T) {
	b := newStandBed(t)
	out := b.direct(t, http.MethodPost, "/messages", map[string]any{"text": "take 2s alpha one"})
	b.running(t)
	b.direct(t, http.MethodPost, "/direction", map[string]any{"text": "bravo two"})
	until(t, "the turn to end", func() bool { return b.status(t) == "idle" })
	b.asV1236(t, "take 2s alpha one", jsonv.String(jsonv.Path(out, "turnId")))
	want := "take 2s alpha one | bravo two | Answer to: bravo two"
	b.restart()
	b.opened(t)
	if got, beside := thread(b.m, b.conv); got != want || beside != 0 {
		t.Fatalf("chat: %q (%d beside it), want %q", got, beside, want)
	}
	b.restart()
	b.opened(t)
	if got, beside := thread(b.m, b.conv); got != want || beside != 0 || len(b.m.Conv.Get(b.conv).Messages) != 3 {
		t.Fatalf("after another restart: %q (%d beside it)", got, beside)
	}
}

// A turn stopped after its model read a message steered into it: the
// steered message is in the chat, after the first, before the reply.
func TestAStoppedTurnsSteeredMessageIsInTheChat(t *testing.T) {
	b := newStandBed(t)
	b.view(t, http.MethodPost, "/messages", map[string]any{"text": "take 1s one"})
	b.running(t)
	b.steer(t, "take 8s two")
	until(t, "the steered message to be read", func() bool {
		for _, x := range b.history(t) {
			if jsonv.String(jsonv.Path(x, "text")) == "take 8s two" {
				return true
			}
		}
		return false
	})
	b.view(t, http.MethodPost, "/stop", map[string]any{})
	b.ended(t)
	got, beside := thread(b.m, b.conv)
	if !strings.HasPrefix(got, "take 1s one | take 8s two | ") || strings.Count(got, " | ") != 2 || beside != 0 {
		t.Fatalf("chat: %q (%d beside it)", got, beside)
	}
	b.opened(t)
	if again, _ := thread(b.m, b.conv); again != got {
		t.Fatalf("opened again: %q, was %q", again, got)
	}
}

// Two turns one after the other, only the second with a message steered
// into it: that one is the second turn's, after its first message.
func TestOnlyTheSecondTurnHadAMessageSteeredIn(t *testing.T) {
	b := newStandBed(t)
	b.view(t, http.MethodPost, "/messages", map[string]any{"text": "one"})
	b.ended(t)
	b.view(t, http.MethodPost, "/messages", map[string]any{"text": "take 2s two"})
	b.running(t)
	b.steer(t, "three")
	b.ended(t)
	got, beside := thread(b.m, b.conv)
	if !strings.HasPrefix(got, "one | Answer to: one | take 2s two | three | ") || strings.Count(got, " | ") != 4 || beside != 0 {
		t.Fatalf("chat: %q (%d beside it)", got, beside)
	}
	b.restart()
	b.opened(t)
	if again, beside := thread(b.m, b.conv); again != got || beside != 0 {
		t.Fatalf("after a restart: %q (%d beside it), was %q", again, beside, got)
	}
}

// sessionRead is a read of a session itself (GET /v1/sessions/ID), not of
// one of its parts.
func sessionRead(r *http.Request) bool {
	rest, ok := strings.CutPrefix(r.URL.Path, "/v1/sessions/")
	return ok && r.Method == http.MethodGet && rest != "" && !strings.Contains(rest, "/")
}

// olderChat makes the bed's chat one written before turns were marked:
// its first message, and the reply of a turn that also read "bravo two".
// It gives the chat as it is once filled.
func (b *standBed) olderChat(t *testing.T) string {
	t.Helper()
	b.direct(t, http.MethodPost, "/messages", map[string]any{"text": "take 2s alpha one"})
	b.running(t)
	b.direct(t, http.MethodPost, "/direction", map[string]any{"text": "bravo two"})
	b.direct(t, http.MethodPost, "/direction/now", map[string]any{})
	until(t, "the turn to end", func() bool { return b.status(t) == "idle" })
	b.m.Conv.RecordUserTurn(b.conv, "pwu-1", "take 2s alpha one", nil, "")
	b.m.Conv.RecordReply(b.conv, conversations.Message{ID: "pwc-1", Role: "assistant", Content: sp("Answer to: bravo two"), ParentID: sp("pwu-1"), Timestamp: nowISO()})
	return "take 2s alpha one | bravo two | Answer to: bravo two"
}

// A chat opened while its session could not be read is not filled then,
// and that does not count as the minute's fill: opened again at once, it
// is filled.
func TestAChatOpenedWhileItsSessionWasNotReadIsFilledNextTime(t *testing.T) {
	var fail atomic.Int32
	b := newStandBedOn(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if sessionRead(r) && fail.Add(-1) >= 0 {
				http.Error(w, "not now", http.StatusServiceUnavailable)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	want := b.olderChat(t)
	fail.Store(1)
	b.view(t, http.MethodGet, "/transcript", nil)
	b.m.pw.bg.Wait()
	if fail.Load() > 0 {
		t.Fatal("the session was not read as the chat was opened")
	}
	if got, _ := thread(b.m, b.conv); got == want {
		t.Fatal("filled from a session that was not read")
	}
	b.view(t, http.MethodGet, "/transcript", nil)
	b.m.pw.bg.Wait()
	if got, beside := thread(b.m, b.conv); got != want || beside != 0 {
		t.Fatalf("opened again: %q (%d beside it), want %q", got, beside, want)
	}
}

// A chat saved to the library as soon as it is opened, while the read of
// its session is slow, is saved with what it lacked.
func TestAChatSavedAsSoonAsItIsOpenedHasWhatItLacked(t *testing.T) {
	var slow atomic.Bool
	b := newStandBedOn(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if sessionRead(r) && slow.Load() {
				time.Sleep(1500 * time.Millisecond)
			}
			next.ServeHTTP(w, r)
		})
	})
	// The main library, which a save goes to.
	os.MkdirAll(b.m.A.Cfg.KBRoot, 0o755)
	was := kbpkg.Default
	kbpkg.Register(http.NewServeMux(), b.m.A)
	t.Cleanup(func() { kbpkg.Default = was })
	b.olderChat(t)
	slow.Store(true)
	b.view(t, http.MethodGet, "/transcript", nil)
	code, out, _ := send(t, http.MethodPost, b.base+"/api/chat/conversations/"+b.conv+"/save", "")
	b.m.pw.bg.Wait()
	if code != http.StatusOK {
		t.Fatalf("save: %d %v", code, out)
	}
	path, _ := out["path"].(string)
	saved, err := os.ReadFile(filepath.Join(b.m.A.Cfg.KBRoot, path))
	if err != nil || !strings.Contains(string(saved), "## User\n\nbravo two\n") {
		t.Fatalf("saved %s (%v): %v\n%s", path, out, err, saved)
	}
}

// A chat on a piko without the transcript route is filled when it is
// opened from the one read of the session its transcript is built from.
func TestAChatOnAnOlderPikoIsFilledFromItsOneRead(t *testing.T) {
	var older atomic.Bool
	var reads atomic.Int32
	b := newStandBedOn(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if older.Load() && r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/transcript") {
				http.NotFound(w, r)
				return
			}
			if older.Load() && sessionRead(r) {
				reads.Add(1)
			}
			next.ServeHTTP(w, r)
		})
	})
	want := b.olderChat(t)
	older.Store(true)
	b.view(t, http.MethodGet, "/transcript", nil)
	b.m.pw.bg.Wait()
	if got, beside := thread(b.m, b.conv); got != want || beside != 0 {
		t.Fatalf("chat: %q (%d beside it), want %q", got, beside, want)
	}
	if n := reads.Load(); n != 1 {
		t.Errorf("the session was read %d times", n)
	}
}

// sessionReads counts the reads of a session itself in front of the
// stand-in daemon, with what they asked (their query); fail refuses those
// that ask pictures by reference.
type sessionReads struct {
	mu      sync.Mutex
	queries []string
	fail    atomic.Bool
}

func (s *sessionReads) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if sessionRead(r) {
			s.mu.Lock()
			s.queries = append(s.queries, r.URL.RawQuery)
			s.mu.Unlock()
			if s.fail.Load() && r.URL.Query().Get("previews") == "refs" {
				http.Error(w, "not now", http.StatusServiceUnavailable)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// since is what was asked since the count before (n), and the count now.
func (s *sessionReads) since(n int) ([]string, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.queries[n:]...), len(s.queries)
}

// A fill reads its session with the pictures in it by reference, as the
// page reads its transcript, not their data: at a turn's end and as an
// older chat is opened.
func TestAFillReadsPicturesByReference(t *testing.T) {
	reads := &sessionReads{}
	b := newStandBedOn(t, reads.wrap)
	_, n := reads.since(0)
	b.view(t, http.MethodPost, "/messages", map[string]any{"text": "hello"})
	b.ended(t)
	got, n := reads.since(n)
	if !slices.Contains(got, "previews=refs") {
		t.Errorf("as the turn ended: %q", got)
	}
	b.olderChat(t)
	_, n = reads.since(n)
	b.opened(t)
	if got, _ := reads.since(n); len(got) != 1 || got[0] != "previews=refs" {
		t.Errorf("as an older chat was opened: %q", got)
	}
}

// A chat whose every turn ended filled from its session is not read again
// as it is opened, while it has no message since: a turn begun in a
// terminal is not the chat's and adds nothing to it. One whose turn's end
// was not read is read as it is opened, and filled.
func TestAChatIsReadAsItIsOpenedOnlyWhereItMayLackSomething(t *testing.T) {
	reads := &sessionReads{}
	b := newStandBedOn(t, reads.wrap)
	b.view(t, http.MethodPost, "/messages", map[string]any{"text": "take 1s alpha one"})
	b.running(t)
	b.direct(t, http.MethodPost, "/direction", map[string]any{"text": "bravo two"})
	b.ended(t)
	want, _ := thread(b.m, b.conv)
	if !strings.HasPrefix(want, "take 1s alpha one | bravo two | ") {
		t.Fatalf("as the turn ended: %q", want)
	}
	_, n := reads.since(0)
	b.opened(t)
	if got, _ := reads.since(n); len(got) != 0 {
		t.Errorf("a chat that lacks nothing was read as it was opened: %q", got)
	}
	b.direct(t, http.MethodPost, "/messages", map[string]any{"text": "from a terminal"})
	until(t, "the terminal's turn to end", func() bool { return b.status(t) == "idle" })
	_, n = reads.since(0)
	b.opened(t)
	if got, _ := reads.since(n); len(got) != 0 {
		t.Errorf("read as it was opened after a turn begun in a terminal: %q", got)
	}
	if got, _ := thread(b.m, b.conv); got != want {
		t.Fatalf("chat: %q, want %q", got, want)
	}
	// A turn whose end is not read: the chat lacks what was steered in.
	reads.fail.Store(true)
	b.view(t, http.MethodPost, "/messages", map[string]any{"text": "take 1s charlie three"})
	b.running(t)
	b.direct(t, http.MethodPost, "/direction", map[string]any{"text": "delta four"})
	b.ended(t)
	reads.fail.Store(false)
	if got, _ := thread(b.m, b.conv); strings.Contains(got, "| delta four |") {
		t.Fatalf("filled from a read that failed: %q", got)
	}
	_, n = reads.since(0)
	b.opened(t)
	if got, _ := reads.since(n); len(got) != 1 {
		t.Errorf("reads as a chat that may lack a message was opened: %q", got)
	}
	if got, _ := thread(b.m, b.conv); !strings.Contains(got, "take 1s charlie three | delta four | ") {
		t.Fatalf("opened: %q", got)
	}
}
