package chat

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/harness"
)

// lastEvent is the name and data of a stream's last event.
func lastEvent(t *testing.T, sse string) (string, map[string]any) {
	t.Helper()
	all := regexp.MustCompile(`(?m)^event: (\S+)\ndata: (.*)$`).FindAllStringSubmatch(sse, -1)
	if len(all) == 0 {
		t.Fatalf("no events in %q", sse)
	}
	last := all[len(all)-1]
	var data map[string]any
	_ = json.Unmarshal([]byte(last[2]), &data)
	return last[1], data
}

// streamOf posts a message to the chat's stream and reads it to its end.
func streamOf(t *testing.T, base, conv, msg, text string) string {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"model": "test-model", "conversationId": conv, "userMessageId": msg,
		"messages": []any{map[string]any{"role": "user", "content": text}}})
	res, err := http.Post(base+"/api/chat/stream", "application/json", strings.NewReader(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return string(out)
}

// The page takes a stream that ends without done or error as cut (web
// adapter.ts): each way a turn ends says done or error as its stream's
// last event.
func TestEveryWayATurnEndsSaysSoInItsStream(t *testing.T) {
	ends := func(t *testing.T, sse, want string) map[string]any {
		t.Helper()
		name, data := lastEvent(t, sse)
		if name != want {
			t.Fatalf("the stream ends with %s, want %s:\n%s", name, want, sse)
		}
		return data
	}

	t.Run("the Studio assistant's reply", func(t *testing.T) {
		_, srv, gw, _ := newTestModule(t, nil)
		gw.load([]reply{text("Hello.")})
		ends(t, streamOf(t, srv.URL, "c1", "u1", "hi"), "done")
	})

	t.Run("the Studio assistant's reply failing", func(t *testing.T) {
		_, srv, gw, _ := newTestModule(t, nil)
		gw.load([]reply{{status: 401, body: map[string]any{"error": map[string]any{"message": "bad key"}}}})
		ends(t, streamOf(t, srv.URL, "c1", "u1", "hi"), "error")
	})

	// Stopped from another page than the one that reads the stream: the
	// words so far are the reply, under the id it is stored with.
	t.Run("the Studio assistant's reply stopped from another page", func(t *testing.T) {
		m, srv, gw, _ := newTestModule(t, nil)
		release := make(chan struct{})
		defer close(release)
		r := text("Part one.", " Part two.")
		r.wait = release
		gw.load([]reply{r})
		got := make(chan string, 1)
		go func() { got <- streamOf(t, srv.URL, "c1", "u1", "hi") }()
		until(t, "the first words", func() bool { g := generatingOf(t, srv.URL, "c1"); return g != nil && g["content"] == "Part one." })
		if st, out, _ := send(t, http.MethodPost, srv.URL+"/api/chat/conversations/c1/stop", ""); st != 200 {
			t.Fatalf("stop: %d %v", st, out)
		}
		data := ends(t, <-got, "done")
		msgs := m.Conv.Get("c1").Messages
		last := msgs[len(msgs)-1]
		if data["finishReason"] != "stopped" || data["content"] != "Part one." || data["messageId"] != last.ID || last.FinishReason != "stopped" {
			t.Errorf("done %v, stored %s %q %q", data, last.ID, last.Text(), last.FinishReason)
		}
	})

	t.Run("the Studio assistant's reply stopped before its first words", func(t *testing.T) {
		m, srv, gw, _ := newTestModule(t, nil)
		started, hold := make(chan struct{}), make(chan struct{})
		t.Cleanup(func() { close(hold) })
		gw.load([]reply{{fn: func([]byte) reply { close(started); <-hold; return text("never") }}})
		got := make(chan string, 1)
		go func() { got <- streamOf(t, srv.URL, "c1", "u1", "hi") }()
		<-started
		if st, out, _ := send(t, http.MethodPost, srv.URL+"/api/chat/conversations/c1/stop", ""); st != 200 {
			t.Fatalf("stop: %d %v", st, out)
		}
		data := ends(t, <-got, "done")
		if data["finishReason"] != "stopped" || data["content"] != "" || data["messageId"] != nil {
			t.Errorf("done %v", data)
		}
		if msgs := m.Conv.Get("c1").Messages; msgs[len(msgs)-1].Role != "user" {
			t.Errorf("a reply was stored: %+v", msgs[len(msgs)-1])
		}
	})

	t.Run("an outside harness's reply", func(t *testing.T) {
		f := &fakeHarness{run: func(_ context.Context, _ *fakeSession, on func(harness.Event)) error {
			on(harness.Event{Kind: harness.Text, Text: "Done."})
			return nil
		}}
		m, base, _ := withHarness(t, f)
		c := m.Conv.Create(nil, "")
		ends(t, askIt(t, base, c.ID, "u1", "q", nil), "done")
	})

	t.Run("an outside harness's reply stopped", func(t *testing.T) {
		running := make(chan struct{})
		f := &fakeHarness{run: func(ctx context.Context, _ *fakeSession, _ func(harness.Event)) error {
			close(running)
			<-ctx.Done()
			return ctx.Err()
		}}
		m, base, _ := withHarness(t, f)
		c := m.Conv.Create(nil, "")
		got := make(chan string, 1)
		go func() { got <- askIt(t, base, c.ID, "u1", "q", nil) }()
		<-running
		if st, out, _ := send(t, http.MethodPost, base+"/api/chat/conversations/"+c.ID+"/stop", ""); st != 200 {
			t.Fatalf("stop: %d %v", st, out)
		}
		if data := ends(t, <-got, "done"); data["finishReason"] != "stopped" {
			t.Errorf("done %v", data)
		}
	})

	t.Run("piko's reply", func(t *testing.T) {
		f := &fakePW{script: helloTurn}
		m, base := pwModule(t, f, nil)
		c := m.Conv.Create(nil, "")
		ends(t, post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1",
			"messages": []any{map[string]any{"role": "user", "content": "hello"}}}), "done")
	})

	// A Retry of a message whose reply runs on: refused, so the reply is
	// not written twice, and that refusal is the stream's error.
	t.Run("a second reply to the message the running one answers", func(t *testing.T) {
		_, srv, gw, _ := newTestModule(t, nil)
		release := make(chan struct{})
		var once sync.Once
		free := func() { once.Do(func() { close(release) }) }
		defer free()
		r := text("First. ", "First end.")
		r.wait = release
		gw.load([]reply{r, text("Second.")})
		leave, gone := startReply(t, srv.URL, "c1", release)
		until(t, "the first words", func() bool { g := generatingOf(t, srv.URL, "c1"); return g != nil && g["content"] == "First. " })
		leave()
		<-gone
		if data := ends(t, streamOf(t, srv.URL, "c1", "u1", "Write the long report."), "error"); data["message"] != answeringAlready {
			t.Errorf("error %v", data)
		}
		// The first reply ends and is stored before the test's folder is removed.
		free()
		until(t, "the first reply to end", func() bool { return generatingOf(t, srv.URL, "c1") == nil })
		var replies []any
		for _, m := range reloaded(t, srv.URL, "c1") {
			if m["role"] == "assistant" {
				replies = append(replies, m["content"])
			}
		}
		if len(replies) != 1 || replies[0] != "First. First end." {
			t.Errorf("the chat's replies: %q", replies)
		}
	})

	// An error the route returns once the stream is open is said in it,
	// not written after it as the route's JSON.
	t.Run("an error after the stream opened", func(t *testing.T) {
		w := httptest.NewRecorder()
		res := &sseWriter{w: w}
		res.event("content", map[string]any{"text": "Part"})
		if err := sayError(res, pwErr(409, "the chat went on elsewhere")); err != nil {
			t.Fatalf("returned %v", err)
		}
		if name, data := lastEvent(t, w.Body.String()); name != "error" || !strings.Contains(data["message"].(string), "the chat went on elsewhere") {
			t.Errorf("%s %v", name, data)
		}
		w = httptest.NewRecorder()
		res = &sseWriter{w: w}
		res.event("done", map[string]any{"finishReason": "stop"})
		if err := sayError(res, errors.New("late")); err != nil || strings.Count(w.Body.String(), "event: ") != 1 {
			t.Errorf("after done: %v %q", err, w.Body.String())
		}
	})
}

// Two replies stored in one millisecond do not share an id.
func TestRepliesInOneMillisecondHaveTheirOwnIDs(t *testing.T) {
	seen := map[string]bool{}
	for range 1000 {
		id := srvID()
		if seen[id] || !regexp.MustCompile(`^srv-\d+$`).MatchString(id) {
			t.Fatalf("id %q (seen %v)", id, seen[id])
		}
		seen[id] = true
	}
}
