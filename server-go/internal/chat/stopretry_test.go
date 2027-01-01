package chat

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// Stop, then Retry or regenerate at once: the reply being stopped can take a
// while to end (an outside harness ends its turn in its own time). The new
// reply to the same message waits for that end and is then answered, rather
// than being refused as one sent while the reply runs on.
func TestARetryRightAfterStopIsAnsweredOnceTheStoppedReplyEnds(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	release := make(chan struct{})
	defer close(release)
	r := text("First. ", "First end.")
	r.wait = release
	gw.load([]reply{r, text("Second.")})
	first := make(chan string, 1)
	go func() { first <- streamOf(t, srv.URL, "c1", "u1", "Write the long report.") }()
	until(t, "the first words", func() bool { g := generatingOf(t, srv.URL, "c1"); return g != nil && g["content"] == "First. " })
	// What writes the reply takes a second to stop it.
	m.live.get("c1").setStopper(func(context.Context) error { time.Sleep(time.Second); return nil })
	stopped := make(chan int, 1)
	go func() {
		st, _, _ := send(t, http.MethodPost, srv.URL+"/api/chat/conversations/c1/stop", "")
		stopped <- st
	}()
	until(t, "the Stop to reach the reply", func() bool { lt := m.live.get("c1"); return lt != nil && lt.isStopping() })
	data := endsIn(t, streamOf(t, srv.URL, "c1", "u1", "Write the long report."), "done")
	if data["content"] != "Second." {
		t.Errorf("the second reply: %v", data)
	}
	if st := <-stopped; st != 200 {
		t.Errorf("stop: %d", st)
	}
	if data := endsIn(t, <-first, "done"); data["finishReason"] != "stopped" {
		t.Errorf("the first reply: %v", data)
	}
	until(t, "the second reply to end", func() bool { return generatingOf(t, srv.URL, "c1") == nil })
}

func TestASecondReplyWaitsOnlyForAReplyBeingStopped(t *testing.T) {
	var l liveTurns
	old, ok := l.begin(context.Background(), "c1", "u1", "", func() {}, func(error) {})
	if !ok {
		t.Fatal("first begin refused")
	}
	// Not being stopped: refused at once.
	start := time.Now()
	if _, ok := l.begin(context.Background(), "c1", "u1", "", func() {}, func(error) {}); ok || time.Since(start) > time.Second {
		t.Fatalf("a reply that runs on: ok %v after %v", ok, time.Since(start))
	}
	// Another message: begins at once.
	if _, ok := l.begin(context.Background(), "c2", "u9", "", func() {}, func(error) {}); !ok {
		t.Fatal("another chat refused")
	}
	// Being stopped: waits for its end, then begins.
	old.setStopping(true)
	got := make(chan bool, 1)
	go func() { _, ok := l.begin(context.Background(), "c1", "u1", "", func() {}, func(error) {}); got <- ok }()
	select {
	case ok := <-got:
		t.Fatalf("did not wait: %v", ok)
	case <-time.After(200 * time.Millisecond):
	}
	l.end(old)
	close(old.done)
	if ok := <-got; !ok {
		t.Fatal("refused once the stopped reply ended")
	}
	// The page that sent it went: the wait ends, and nothing begins.
	held, _ := l.begin(context.Background(), "c3", "u3", "", func() {}, func(error) {})
	held.setStopping(true)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	if _, ok := l.begin(ctx, "c3", "u3", "", func() {}, func(error) {}); ok {
		t.Fatal("began after its page went")
	}
}

// endsIn is the stream's last event, which must be want.
func endsIn(t *testing.T, sse, want string) map[string]any {
	t.Helper()
	name, data := lastEvent(t, sse)
	if name != want {
		t.Fatalf("the stream ends with %s %v, not %s:\n%s", name, data, want, sse)
	}
	return data
}
