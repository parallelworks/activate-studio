package chat

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// feedBed is a chat whose session s1 is on f, with the Studio's clock
// under the test's hand.
type feedBed struct {
	m    *Module
	base string
	f    *fakePW
	mu   sync.Mutex
	now  time.Time
}

func newFeedBed(t *testing.T, f *fakePW) *feedBed {
	t.Helper()
	m, base := pwModule(t, f, nil)
	b := &feedBed{m: m, base: base, f: f, now: time.Now()}
	m.pw.mu.Lock()
	m.pw.now = func() time.Time { b.mu.Lock(); defer b.mu.Unlock(); return b.now }
	m.pw.mu.Unlock()
	m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s1", Model: "m1", CreatedAt: m.Conv.Now()})
	return b
}

func (b *feedBed) wait(d time.Duration) {
	b.mu.Lock()
	b.now = b.now.Add(d)
	b.mu.Unlock()
}

// open is the page's feed of s1 from after, as page: the frames it gets
// within a moment, without the heartbeats.
func (b *feedBed) open(t *testing.T, page string, after string) []string {
	t.Helper()
	got, _ := b.openFor(t, page, after, 150*time.Millisecond)
	return got
}

// openFor is open, the frames read until none comes for quiet; firstAt is
// how long after the feed opened its first frame came.
func (b *feedBed) openFor(t *testing.T, page string, after string, quiet time.Duration) (got []string, firstAt time.Duration) {
	t.Helper()
	u := "ws" + strings.TrimPrefix(b.base, "http") + "/api/pwcode-feed/machines/" + directMachine + "/sessions/s1/events?after=" + after + "&heartbeat=10"
	if page != "" {
		u += "&page=" + page
	}
	cfg, err := websocket.NewConfig(u, b.base)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := websocket.DialConfig(cfg)
	if err != nil {
		t.Fatalf("feed from %s: %v", after, err)
	}
	defer ws.Close()
	began := time.Now()
	for {
		_ = ws.SetReadDeadline(time.Now().Add(quiet))
		var s string
		if websocket.Message.Receive(ws, &s) != nil {
			return got, firstAt
		}
		if !strings.Contains(s, `"heartbeat"`) {
			if got == nil {
				firstAt = time.Since(began)
			}
			got = append(got, s)
		}
	}
}

// reads is how many times the daemon was asked for s1.
func (b *feedBed) reads() int {
	_, paths := b.f.took()
	n := 0
	for _, p := range paths {
		if p == "GET /v1/sessions/s1" {
			n++
		}
	}
	return n
}

const toldFrom42 = `{"type":"replay_truncated","seq":42}`

// A page that kept a session's transcript opens its feed again from the
// last frame it had, after piko's daemon ended mid-reply and another took
// its place, or after the daemon let the idle session go: the daemon does
// not hold the session, sends nothing on the feed, and the page went on
// showing the turn running. It is told at once that the feed cannot be
// replayed from there, as piko tells a cursor from before once it holds
// the session, so it reads the session again. Over a minute of the page
// coming back from the same cursor to a daemon that never takes the
// session up, it is told once and reads the session once: no loop.
func TestAFeedFromACursorNoDaemonHoldsIsToldOnce(t *testing.T) {
	f := &fakePW{detail: map[string]any{"lastSeq": nil, "history": []any{}}}
	b := newFeedBed(t, f)
	told, reread := 0, 0
	for i := 0; i < 30; i++ {
		for _, s := range b.open(t, "p1", "42") {
			if s != toldFrom42 {
				t.Fatalf("frame %q: only the one telling the cursor is sent", s)
			}
			told++
			// The page reads the session again, as piko's page does.
			if code, _, _ := send(t, http.MethodGet, b.base+"/api/code/machines/"+directMachine+"/sessions/s1", ""); code != 200 {
				t.Fatalf("the page's read of the session: %d", code)
			}
			reread++
		}
		b.wait(2 * time.Second)
	}
	if told != 1 || reread != 1 {
		t.Fatalf("over a minute of reconnects from one cursor: told %d times, read %d times; want 1 and 1", told, reread)
	}
	// Each opening asks the daemon once whether it holds the session; the
	// page's one read is the only other.
	if n := b.reads(); n != 30+1 {
		t.Fatalf("the daemon was asked for the session %d times; want %d", n, 31)
	}
	// Another page with the same cursor (a second window of the chat) is
	// told too, once.
	if got := b.open(t, "p2", "42"); len(got) != 1 || got[0] != toldFrom42 {
		t.Fatalf("a second page: %v", got)
	}
	if got := b.open(t, "p2", "42"); len(got) != 0 {
		t.Fatalf("the second page again: %v", got)
	}
	// Long after, the same page and cursor are told again, once.
	b.wait(feedToldFor)
	if got := b.open(t, "p1", "42"); len(got) != 1 {
		t.Fatalf("after %s: %v", feedToldFor, got)
	}
	if got := b.open(t, "p1", "42"); len(got) != 0 {
		t.Fatalf("after %s, again: %v", feedToldFor, got)
	}
}

// A daemon that holds the session replays from the cursor as ever, and a
// page that opens the feed from the start (a session read just now) is
// told nothing, nor is the daemon asked for the session for it.
func TestAFeedTheDaemonCanReplayIsAsItWas(t *testing.T) {
	f := &fakePW{}
	f.mu.Lock()
	f.add(map[string]any{"type": "user_message", "content": "hello", "turnId": "tn1"})
	f.add(map[string]any{"type": "done", "content": "hi", "turnId": "tn1"})
	f.mu.Unlock()
	b := newFeedBed(t, f)
	got := b.open(t, "p1", "1")
	if len(got) != 1 || !strings.Contains(got[0], `"type":"done"`) {
		t.Fatalf("from 1, with the session held: %v; want the turn's end only", got)
	}
	before := b.reads()
	if got := b.open(t, "p1", "0"); len(got) != 2 || strings.Contains(strings.Join(got, ""), "replay_truncated") {
		t.Fatalf("from the start: %v", got)
	}
	if b.reads() != before {
		t.Fatal("a feed from the start asked the daemon for the session")
	}
}

// A page that gives no id of its own is told once for its cursor.
func TestAFeedOfAPageWithoutItsIdIsToldOnce(t *testing.T) {
	b := newFeedBed(t, &fakePW{detail: map[string]any{"lastSeq": nil}})
	if got := b.open(t, "", "42"); len(got) != 1 || got[0] != toldFrom42 {
		t.Fatalf("first: %v", got)
	}
	if got := b.open(t, "", "42"); len(got) != 0 {
		t.Fatalf("again: %v", got)
	}
}

// The session is read beside the feed's opening, never before it: a slow
// read does not hold up the frames the daemon replays, and where they came
// first (the daemon holds the session after all), the read's word that it
// cannot replay is dropped.
func TestAFeedIsNotHeldByItsReadAndItsFramesGoFirst(t *testing.T) {
	f := &fakePW{detail: map[string]any{"lastSeq": nil}}
	f.mu.Lock()
	f.add(map[string]any{"type": "user_message", "content": "hello", "turnId": "tn1"})
	f.add(map[string]any{"type": "done", "content": "hi", "turnId": "tn1"})
	f.before = func(route string) {
		if route == "GET /v1/sessions/s1" {
			time.Sleep(600 * time.Millisecond)
		}
	}
	f.mu.Unlock()
	b := newFeedBed(t, f)
	got, firstAt := b.openFor(t, "p1", "1", time.Second)
	if len(got) != 1 || !strings.Contains(got[0], `"type":"done"`) {
		t.Fatalf("frames: %v; want the daemon's replay only", got)
	}
	if firstAt > 400*time.Millisecond {
		t.Fatalf("the daemon's first frame came %s after the feed opened, behind the session's read", firstAt)
	}
}
