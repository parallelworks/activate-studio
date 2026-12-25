package chat

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// namedDaemon is a daemon that takes names (sendIds): a message or steer
// sent again under a name it has is answered as the first was, and not
// taken again. hold, where set, holds the first POST of a message until
// it is closed.
func namedDaemon(f *fakePW, hold chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = map[string]any{"machineId": "d1", "sendIds": true}
	f.detail = map[string]any{"status": "idle"}
	turns, notes := map[string]string{}, map[string]string{}
	held := false
	f.routes = map[string]http.HandlerFunc{
		"POST /v1/sessions/s1/messages": func(w http.ResponseWriter, r *http.Request) {
			var req struct{ Text, SendID string }
			_ = json.NewDecoder(r.Body).Decode(&req)
			f.mu.Lock()
			f.posts = append(f.posts, req.Text)
			first := hold != nil && !held
			held = held || first
			f.mu.Unlock()
			if first {
				<-hold
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			tid, again := turns[req.SendID]
			if !again {
				f.messages = append(f.messages, req.Text)
				f.turn++
				tid = "tn" + strconv.Itoa(f.turn)
				turns[req.SendID] = tid
				f.detail["status"] = "running"
				f.add(map[string]any{"type": "user_message", "content": req.Text, "turnId": tid})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"turnId": tid, "queued": false})
		},
		"POST /v1/sessions/s1/direction": func(w http.ResponseWriter, r *http.Request) {
			var req struct{ Text, SendID string }
			_ = json.NewDecoder(r.Body).Decode(&req)
			f.mu.Lock()
			defer f.mu.Unlock()
			id, again := notes[req.SendID]
			if !again {
				id = "n" + strconv.Itoa(len(notes)+1)
				notes[req.SendID] = id
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"delivered": true, "id": id})
		},
	}
}

func sayNamed(t *testing.T, base, text, sendID string) map[string]any {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"text": text, "sendId": sendID})
	code, out, _ := send(t, http.MethodPost, base+"/api/code/machines/"+directMachine+"/sessions/s1/messages", string(b))
	if code != 200 {
		t.Errorf("%q: %d %v", text, code, out)
	}
	return out
}

// keptAs is how many of the chat's messages are the person's with these
// words.
func keptAs(m *Module, conv, text string) int {
	n := 0
	for _, mm := range m.Conv.Get(conv).Messages {
		if mm.Role == "user" && mm.Text() == text {
			n++
		}
	}
	return n
}

// piko sends a message again under its name where no answer came back
// (the page lost it): the daemon answers the repeat as it did the first,
// and the chat keeps the message once, with one reply. What the first took
// to the session (the turns it was owed) is not changed by the repeat.
func TestAMessageSentAgainUnderItsNameIsKeptOnce(t *testing.T) {
	f := &fakePW{script: openTurn}
	m, base := pwModule(t, f, nil)
	id := owing(t, m, base)
	namedDaemon(f, nil)
	one := sayNamed(t, base, "spend it", "1766600000000-0.25")
	if l := m.Conv.Get(id).PWCode; l.Owed != nil {
		t.Fatalf("the first send did not take the owed turns: %+v", l)
	}
	two := sayNamed(t, base, "spend it", "1766600000000-0.25")
	if one["turnId"] != two["turnId"] || one["turnId"] == "" {
		t.Errorf("answers %v and %v", one, two)
	}
	f.mu.Lock()
	posts, taken := f.posts, f.messages
	f.mu.Unlock()
	if len(posts) != 2 || len(taken) != 1 || !strings.Contains(taken[0], "What is the budget?") || posts[1] != "spend it" {
		t.Errorf("the daemon got %q and took %q", posts, taken)
	}
	if n := keptAs(m, id, "spend it"); n != 1 {
		t.Errorf("kept %d times", n)
	}
	answerTurn(f, "tn1", "Done.", "")
	until(t, "one reply", func() bool { got, _ := thread(m, id); return strings.HasSuffix(got, "spend it | Done.") })
	until(t, "the turn to end", func() bool { return !m.following(id) })
	if got, _ := thread(m, id); strings.Count(got, "Done.") != 1 {
		t.Errorf("chat %q", got)
	}
	// A new message has a name of its own, and is kept.
	sayNamed(t, base, "and again", "1766600000001-0.5")
	if n := keptAs(m, id, "and again"); n != 1 {
		t.Errorf("a second message kept %d times", n)
	}
	answerTurn(f, "tn2", "Fine.", "")
	until(t, "the second turn to end", func() bool { return !m.following(id) })
}

// The page gave up on a send that the Studio still waits on, and piko sent
// it again: the repeat waits for the first, and the message is kept once.
func TestARepeatThatComesWhileTheFirstIsOnItsWayWaitsForIt(t *testing.T) {
	f := &fakePW{}
	m, base := pwModule(t, f, nil)
	c := m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s1", Workspace: "/w"})
	hold := make(chan struct{})
	namedDaemon(f, hold)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); sayNamed(t, base, "slow one", "1766600000002-0.75") }()
	until(t, "the first to reach the daemon", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return len(f.posts) == 1 })
	wg.Add(1)
	go func() { defer wg.Done(); sayNamed(t, base, "slow one", "1766600000002-0.75") }()
	time.Sleep(300 * time.Millisecond)
	f.mu.Lock()
	early := len(f.posts)
	f.mu.Unlock()
	if early != 1 {
		t.Errorf("the repeat reached the daemon while the first was on its way (%d posts)", early)
	}
	close(hold)
	wg.Wait()
	if n := keptAs(m, c.ID, "slow one"); n != 1 {
		t.Errorf("kept %d times", n)
	}
	answerTurn(f, "tn1", "Done.", "")
	until(t, "the turn to end", func() bool { return !m.following(c.ID) })
}

// A steer sent again under its name is kept once.
func TestASteerSentAgainUnderItsNameIsKeptOnce(t *testing.T) {
	f := &fakePW{}
	m, base := pwModule(t, f, nil)
	c := m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s1", Workspace: "/w"})
	namedDaemon(f, nil)
	for i := range 2 {
		if i > 0 {
			time.Sleep(20 * time.Millisecond) // piko repeats a second later at the soonest
		}
		b, _ := json.Marshal(map[string]any{"text": "use the winter data", "sendId": "1766600000003-0.1"})
		if code, out, _ := send(t, http.MethodPost, base+"/api/code/machines/"+directMachine+"/sessions/s1/direction", string(b)); code != 200 {
			t.Fatalf("%d %v", code, out)
		}
	}
	if got := m.Conv.PikoSteers(c.ID); len(got) != 1 {
		t.Errorf("kept %d steers: %+v", len(got), got)
	}
}

// The Studio's own machine says it takes names where its daemon does, so
// the session view sends again under a name a message no answer came for.
func TestTheStudiosMachineSaysItTakesNamesAsItsDaemonDoes(t *testing.T) {
	for _, takes := range []bool{true, false} {
		f := &fakePW{status: map[string]any{"machineId": "d1", "hostname": "gpu-box.example"}}
		if takes {
			f.status["sendIds"] = true
		}
		_, base, _ := continueModule(t, f, "d1")
		if d := directMachineOf(t, base); (d["sendIds"] == true) != takes {
			t.Errorf("daemon takes names %v: machine %v", takes, d)
		}
	}
}
