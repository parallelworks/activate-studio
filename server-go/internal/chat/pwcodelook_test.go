package chat

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// lookBed is a chat on session s1 whose daemon lists s1 as saved at saved,
// and whose transcript's tail says its last turn ended at ended. reads
// counts the reads of the transcript, asked the addresses read; told is
// each time the pages were told a read moved a chat.
type lookBed struct {
	*feedBed
	mu           sync.Mutex
	saved, ended time.Time
	status       string
	reads        int
	asked        []string
	hold         chan struct{}
	// fail is the statuses the next reads of the transcript answer.
	fail []int
	told []string
}

func newLookBed(t *testing.T) *lookBed {
	t.Helper()
	slack := lookSlack
	lookSlack = 10 * time.Millisecond
	t.Cleanup(func() { lookSlack = slack; SetTurned(nil) })
	f := &fakePW{}
	l := &lookBed{feedBed: newFeedBed(t, f)}
	SetTurned(func(username string) { l.mu.Lock(); l.told = append(l.told, username); l.mu.Unlock() })
	f.mu.Lock()
	f.routes = map[string]http.HandlerFunc{
		"GET /v1/sessions": func(w http.ResponseWriter, r *http.Request) {
			l.mu.Lock()
			saved, status := l.saved, l.status
			l.mu.Unlock()
			if status == "" {
				status = "idle"
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode([]any{map[string]any{"id": "s1", "status": status, "updatedAt": saved.Format(time.RFC3339Nano)}})
		},
		"GET /v1/sessions/s1/transcript": func(w http.ResponseWriter, r *http.Request) {
			l.mu.Lock()
			l.reads++
			l.asked = append(l.asked, r.URL.RawQuery)
			ended, hold := l.ended, l.hold
			fail := 0
			if len(l.fail) > 0 {
				fail, l.fail = l.fail[0], l.fail[1:]
			}
			l.mu.Unlock()
			if fail != 0 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(fail)
				w.Write([]byte(`{"detail":"no"}`))
				return
			}
			if hold != nil {
				<-hold
			}
			w.Header().Set("Content-Type", "application/json")
			tail, _ := json.Marshal(map[string]any{"id": "s1", "history": historyEnded(ended), "lastSeq": 9})
			w.Write([]byte(`{"tail":` + string(tail) + `,"older":[]}`))
		},
	}
	f.mu.Unlock()
	return l
}

func (l *lookBed) set(saved, ended time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.saved, l.ended = saved, ended
}

func (l *lookBed) count() (reads, told int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.reads, len(l.told)
}

// names is the page's read of its chats' names, which reads piko's list
// of sessions: the turned it answers.
func (l *lookBed) names(t *testing.T) float64 {
	t.Helper()
	code, out, _ := send(t, http.MethodGet, l.base+"/api/chat/pwcode/names", "")
	if code != 200 {
		t.Fatalf("names: %d %v", code, out)
	}
	n, _ := out["turned"].(float64)
	return n
}

// The Studio was closed while the chat went on in a terminal. As the page
// reads its chats' names, which reads piko's list of sessions, the session
// saved since the chat's last turn has the end of its transcript read, in
// the background: the chat's last turn becomes when that turn ended, and
// the pages are told. The session is not read again until it is saved
// again; saved again for a change of its settings alone, it has no later
// turn, and nothing moves.
func TestAChatThatWentOnElsewhereTakesItsPlaceWhenTheListIsRead(t *testing.T) {
	l := newLookBed(t)
	made := l.lastTurnOf(t)
	time.Sleep(60 * time.Millisecond)
	ended := time.Now().Add(-20 * time.Millisecond).UTC().Truncate(time.Millisecond)
	l.set(ended.Add(3*time.Millisecond), ended)
	// The read is held until names has answered: names starts the look
	// and then answers, so an unheld read could end first.
	hold := make(chan struct{})
	l.mu.Lock()
	l.hold = hold
	l.mu.Unlock()
	if n := l.names(t); n != 0 {
		t.Errorf("turned %v before any read moved a chat", n)
	}
	l.mu.Lock()
	l.hold = nil
	l.mu.Unlock()
	close(hold)
	if !eventually(func() bool { return l.lastTurnOf(t).Equal(ended) }) {
		t.Fatalf("last turn %s; want the end of the session's last turn %s (made %s)", l.lastTurnOf(t), ended, made)
	}
	l.mu.Lock()
	asked := strings.Join(l.asked, "|")
	l.mu.Unlock()
	if !strings.Contains(asked, "tail=") || !strings.Contains(asked, "older=omit") {
		t.Errorf("read the transcript as %q; want its tail alone", asked)
	}
	if !eventually(func() bool { _, told := l.count(); return told == 1 }) {
		t.Fatal("the pages were not told")
	}
	if n := l.names(t); n != 1 {
		t.Errorf("turned %v; want 1", n)
	}
	time.Sleep(100 * time.Millisecond)
	if reads, _ := l.count(); reads != 1 {
		t.Errorf("read %d times; want once", reads)
	}
	// Its settings changed: saved later, with no later turn.
	l.set(ended.Add(time.Second), ended)
	l.names(t)
	if !eventually(func() bool { reads, _ := l.count(); return reads == 2 }) {
		t.Fatal("a session saved again was not looked at")
	}
	time.Sleep(100 * time.Millisecond)
	if at := l.lastTurnOf(t); !at.Equal(ended) {
		t.Errorf("a change of settings moved the last turn to %s", at)
	}
	if _, told := l.count(); told != 1 || l.names(t) != 1 {
		t.Errorf("told %d times for a change of settings", told)
	}
}

// A session saved no later than its chat's last turn (that turn's own
// save) is not read, nor one that runs a turn, saved as it runs: it is
// read once the turn has ended.
func TestASessionSavedWithItsChatsLastTurnIsNotRead(t *testing.T) {
	l := newLookBed(t)
	made := l.lastTurnOf(t)
	l.set(made, made.Add(-time.Hour))
	l.names(t)
	time.Sleep(150 * time.Millisecond)
	if reads, _ := l.count(); reads != 0 {
		t.Errorf("read %d times", reads)
	}
	time.Sleep(60 * time.Millisecond)
	ended := time.Now().Add(-20 * time.Millisecond).UTC().Truncate(time.Millisecond)
	l.mu.Lock()
	l.status = "running"
	l.mu.Unlock()
	l.set(ended, ended)
	l.names(t)
	time.Sleep(150 * time.Millisecond)
	if reads, _ := l.count(); reads != 0 {
		t.Errorf("read %d times while a turn runs", reads)
	}
	l.mu.Lock()
	l.status = "idle"
	l.mu.Unlock()
	l.names(t)
	if !eventually(func() bool { return l.lastTurnOf(t).Equal(ended) }) {
		t.Errorf("last turn %s once the turn ended; want %s", l.lastTurnOf(t), ended)
	}
}

// The list does not wait for a look, nor starts another of the same
// session while one is on its way.
func TestTheListDoesNotWaitForALook(t *testing.T) {
	l := newLookBed(t)
	hold := make(chan struct{})
	time.Sleep(60 * time.Millisecond)
	ended := time.Now().Add(-20 * time.Millisecond).UTC().Truncate(time.Millisecond)
	l.mu.Lock()
	l.hold = hold
	l.mu.Unlock()
	l.set(ended.Add(3*time.Millisecond), ended)
	t.Cleanup(func() { close(hold); l.m.pw.bg.Wait() })
	start := time.Now()
	l.names(t)
	if !eventually(func() bool { reads, _ := l.count(); return reads == 1 }) {
		t.Fatal("not looked at")
	}
	l.names(t)
	if took := time.Since(start); took > time.Second {
		t.Errorf("the reads of the names took %s", took)
	}
	time.Sleep(100 * time.Millisecond)
	if reads, _ := l.count(); reads != 1 {
		t.Errorf("read %d times", reads)
	}
}

// A chat opened by its transcript, whose last turn moves to the end the
// transcript says, tells the pages, so the open list reads its chats
// again; opened again with no later end, it tells nothing.
func TestOpeningAChatThatMovesItTellsThePages(t *testing.T) {
	l := newLookBed(t)
	made := l.lastTurnOf(t)
	time.Sleep(60 * time.Millisecond)
	ended := time.Now().Add(-20 * time.Millisecond).UTC().Truncate(time.Millisecond)
	l.set(made, ended)
	open := func() {
		code, _, _ := send(t, http.MethodGet, l.base+"/api/code/machines/"+directMachine+"/sessions/s1/transcript", "")
		if code != 200 {
			t.Fatalf("the transcript: %d", code)
		}
	}
	open()
	if !eventually(func() bool { _, told := l.count(); return told == 1 }) {
		t.Fatalf("the pages were not told; last turn %s", l.lastTurnOf(t))
	}
	if n := l.names(t); n != 1 {
		t.Errorf("turned %v; want 1", n)
	}
	open()
	time.Sleep(150 * time.Millisecond)
	if _, told := l.count(); told != 1 {
		t.Errorf("told %d times", told)
	}
}

// A look the machine failed is made once more; one it refused (a daemon
// without the route) is not, and waits for the session to be saved again.
func TestALookTheMachineFailedIsMadeOnceMore(t *testing.T) {
	l := newLookBed(t)
	time.Sleep(60 * time.Millisecond)
	ended := time.Now().Add(-20 * time.Millisecond).UTC().Truncate(time.Millisecond)
	l.mu.Lock()
	l.fail = []int{http.StatusBadGateway, http.StatusBadGateway, http.StatusBadGateway}
	l.mu.Unlock()
	l.set(ended.Add(3*time.Millisecond), ended)
	l.names(t)
	if !eventually(func() bool { reads, _ := l.count(); return reads == 2 }) {
		t.Fatal("a failed look was not made once more")
	}
	time.Sleep(150 * time.Millisecond)
	if reads, _ := l.count(); reads != 2 {
		t.Fatalf("read %d times; want twice", reads)
	}
	l.names(t)
	time.Sleep(150 * time.Millisecond)
	if reads, _ := l.count(); reads != 2 {
		t.Errorf("looked at again unsaved: %d reads", reads)
	}
	// Saved again; the daemon refuses: read once.
	l.mu.Lock()
	l.fail = []int{http.StatusNotFound, http.StatusNotFound}
	l.mu.Unlock()
	l.set(ended.Add(time.Second), ended)
	l.names(t)
	if !eventually(func() bool { reads, _ := l.count(); return reads == 3 }) {
		t.Fatal("not looked at once saved again")
	}
	time.Sleep(150 * time.Millisecond)
	if reads, _ := l.count(); reads != 3 {
		t.Errorf("a refusal was read %d times", reads-2)
	}
	// Saved again, failed once: the second read moves the chat.
	l.mu.Lock()
	l.fail = []int{http.StatusBadGateway}
	l.mu.Unlock()
	l.set(ended.Add(2*time.Second), ended)
	l.names(t)
	if !eventually(func() bool { return l.lastTurnOf(t).Equal(ended) }) {
		t.Errorf("last turn %s; want %s after the read made once more", l.lastTurnOf(t), ended)
	}
}
