package chat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// namedDaemon is a daemon that takes names (sendIds): a message or steer
// sent again under a name it has is answered as the first was, and not
// taken again. hold, where set, holds the first POST of a message until
// it is closed. What it returns forgets the names, as a restarted daemon
// has, fails the next send, and counts the steers it was sent.
func namedDaemon(f *fakePW, hold chan struct{}) *named {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = map[string]any{"machineId": "d1", "sendIds": true}
	f.detail = map[string]any{"status": "idle"}
	d := &named{f: f, turns: map[string]string{}, notes: map[string]string{}}
	held := false
	fail := func(w http.ResponseWriter) bool {
		if !d.failNext {
			return false
		}
		d.failNext = false
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]any{"detail": "the daemon failed"})
		return true
	}
	steer := func(session string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var req struct{ Text, SendID string }
			_ = json.NewDecoder(r.Body).Decode(&req)
			f.mu.Lock()
			defer f.mu.Unlock()
			d.steers++
			if fail(w) {
				return
			}
			k := session + "\x00" + req.SendID
			id, again := d.notes[k]
			if !again {
				d.noted++
				id = "n" + strconv.Itoa(d.noted)
				d.notes[k] = id
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"delivered": true, "id": id})
		}
	}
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
			if fail(w) {
				return
			}
			tid, again := d.turns[req.SendID]
			if !again {
				f.messages = append(f.messages, req.Text)
				f.turn++
				tid = "tn" + strconv.Itoa(f.turn)
				d.turns[req.SendID] = tid
				f.detail["status"] = "running"
				f.add(map[string]any{"type": "user_message", "content": req.Text, "turnId": tid})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"turnId": tid, "queued": false})
		},
		"POST /v1/sessions/s1/direction": steer("s1"),
		"POST /v1/sessions/s2/direction": steer("s2"),
	}
	return d
}

// named is namedDaemon's state, under f.mu.
type named struct {
	f             *fakePW
	turns, notes  map[string]string
	noted, steers int
	failNext      bool
}

// forget drops the names, as a daemon that restarted has.
func (d *named) forget() {
	d.f.mu.Lock()
	defer d.f.mu.Unlock()
	d.turns, d.notes = map[string]string{}, map[string]string{}
}

// failOnce has the next message or steer fail.
func (d *named) failOnce() { d.f.mu.Lock(); d.failNext = true; d.f.mu.Unlock() }

// steersSent is how many steers reached the daemon, repeats too.
func (d *named) steersSent() int { d.f.mu.Lock(); defer d.f.mu.Unlock(); return d.steers }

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
// (the page lost it), and the Studio restarted between, so it kept no
// answer for it: the daemon answers the repeat as it did the first, and
// the chat keeps the message once, with one reply. What the first took to
// the session (the turns it was owed) is not changed by the repeat.
func TestAMessageSentAgainUnderItsNameIsKeptOnce(t *testing.T) {
	f := &fakePW{script: openTurn}
	m, base := pwModule(t, f, nil)
	id := owing(t, m, base)
	namedDaemon(f, nil)
	one := sayNamed(t, base, "spend it", "1766600000000-0.25")
	if l := m.Conv.Get(id).PWCode; l.Owed != nil {
		t.Fatalf("the first send did not take the owed turns: %+v", l)
	}
	// A Studio restarted since has no answer kept for the name: the
	// repeat goes to the daemon, which answers it as it did the first.
	m.pw.mu.Lock()
	m.pw.answers = nil
	m.pw.mu.Unlock()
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

// The Studio's own machine record passes on what a real pw v8.6.0 daemon
// says it does (testdata/pw-v8.6.0-status.json, from its /v1/status, without
// this computer's names and the fields the Studio has no use for): session
// groups, so the Code page's Move to group is not greyed for a pw that has
// them, and a fork while a turn runs, which the Code page's Fork offers. A
// daemon that does not say them gets neither.
func TestTheStudiosMachinePassesOnWhatARealDaemonDoes(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "pw-v8.6.0-status.json"))
	if err != nil {
		t.Fatal(err)
	}
	var real map[string]any
	if err := json.Unmarshal(raw, &real); err != nil {
		t.Fatal(err)
	}
	for _, said := range []bool{true, false} {
		st := map[string]any{"machineId": "d1", "hostname": "gpu-box.example", "version": "v8.5.0"}
		if said {
			st = real
		}
		_, base, _ := continueModule(t, &fakePW{status: st}, "d1")
		d := directMachineOf(t, base)
		for _, k := range []string{"sessionGroups", "forkMidTurn", "sendIds"} {
			if (d[k] == true) != said {
				t.Errorf("daemon says it %v: machine %s %v", said, k, d[k])
			}
		}
	}
}

// steerNamed steers the session under a name, and gives the answer.
func steerNamed(t *testing.T, base, session, text, sendID string) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"text": text, "sendId": sendID})
	code, out, _ := send(t, http.MethodPost, base+"/api/code/machines/"+directMachine+"/sessions/"+session+"/direction", string(b))
	return code, out
}

// A daemon that restarted between a message and its repeat has forgotten
// the name: the Studio gives the repeat the daemon's answer to the first,
// and does not ask the daemon, which would work on the message twice.
func TestAMessageRepeatedAfterTheDaemonForgotItsNameIsAnsweredByTheStudio(t *testing.T) {
	f := &fakePW{}
	m, base := pwModule(t, f, nil)
	c := m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s1", Workspace: "/w"})
	d := namedDaemon(f, nil)
	one := sayNamed(t, base, "spend it", "1766600000004-0.5")
	d.forget()
	two := sayNamed(t, base, "spend it", "1766600000004-0.5")
	f.mu.Lock()
	posts := len(f.posts)
	f.mu.Unlock()
	if posts != 1 || one["turnId"] != "tn1" || two["turnId"] != "tn1" {
		t.Errorf("the daemon got %d posts; answers %v and %v", posts, one, two)
	}
	if n := keptAs(m, c.ID, "spend it"); n != 1 {
		t.Errorf("kept %d times", n)
	}
	answerTurn(f, "tn1", "Done.", "")
	until(t, "the turn to end", func() bool { return !m.following(c.ID) })
}

// The same for a steer: the repeat gets the first one's note.
func TestASteerRepeatedAfterTheDaemonForgotItsNameIsAnsweredByTheStudio(t *testing.T) {
	f := &fakePW{}
	m, base := pwModule(t, f, nil)
	c := m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s1", Workspace: "/w"})
	d := namedDaemon(f, nil)
	_, one := steerNamed(t, base, "s1", "use the winter data", "1766600000005-0.5")
	d.forget()
	code, two := steerNamed(t, base, "s1", "use the winter data", "1766600000005-0.5")
	if code != 200 || d.steersSent() != 1 || one["id"] != "n1" || two["id"] != "n1" {
		t.Errorf("%d; the daemon got %d steers; answers %v and %v", code, d.steersSent(), one, two)
	}
	if got := m.Conv.PikoSteers(c.ID); len(got) != 1 {
		t.Errorf("kept %d steers: %+v", len(got), got)
	}
}

// A send that failed keeps no answer: its repeat is asked of the daemon.
func TestARepeatOfASendThatFailedIsAskedOfTheDaemon(t *testing.T) {
	f := &fakePW{}
	m, base := pwModule(t, f, nil)
	c := m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s1", Workspace: "/w"})
	d := namedDaemon(f, nil)
	d.failOnce()
	b, _ := json.Marshal(map[string]any{"text": "spend it", "sendId": "1766600000006-0.5"})
	if code, out, _ := send(t, http.MethodPost, base+"/api/code/machines/"+directMachine+"/sessions/s1/messages", string(b)); code == 200 {
		t.Fatalf("the failed send answered %v", out)
	}
	if two := sayNamed(t, base, "spend it", "1766600000006-0.5"); two["turnId"] != "tn1" {
		t.Errorf("repeat %v", two)
	}
	f.mu.Lock()
	posts := len(f.posts)
	f.mu.Unlock()
	if posts != 2 || keptAs(m, c.ID, "spend it") != 1 {
		t.Errorf("the daemon got %d posts; kept %d times", posts, keptAs(m, c.ID, "spend it"))
	}
	answerTurn(f, "tn1", "Done.", "")
	until(t, "the turn to end", func() bool { return !m.following(c.ID) })

	d.failOnce()
	if code, _ := steerNamed(t, base, "s1", "use the winter data", "1766600000007-0.5"); code == 200 {
		t.Fatal("the failed steer answered 200")
	}
	if code, out := steerNamed(t, base, "s1", "use the winter data", "1766600000007-0.5"); code != 200 || out["id"] != "n1" {
		t.Errorf("repeat %d %v", code, out)
	}
	if d.steersSent() != 2 || len(m.Conv.PikoSteers(c.ID)) != 1 {
		t.Errorf("the daemon got %d steers; kept %d", d.steersSent(), len(m.Conv.PikoSteers(c.ID)))
	}
}

// A send of the same name in another chat is its own: it is not answered
// from the first chat's.
func TestAnotherChatsSendOfTheSameNameIsNotAnsweredFromIt(t *testing.T) {
	f := &fakePW{}
	m, base := pwModule(t, f, nil)
	m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s1", Workspace: "/w"})
	b := m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s2", Workspace: "/w"})
	d := namedDaemon(f, nil)
	_, one := steerNamed(t, base, "s1", "use the winter data", "1766600000008-0.5")
	code, two := steerNamed(t, base, "s2", "use the winter data", "1766600000008-0.5")
	if code != 200 || d.steersSent() != 2 || one["id"] != "n1" || two["id"] != "n2" {
		t.Errorf("%d; the daemon got %d steers; answers %v and %v", code, d.steersSent(), one, two)
	}
	if got := m.Conv.PikoSteers(b.ID); len(got) != 1 {
		t.Errorf("the other chat kept %d steers", len(got))
	}
}

// A repeat from someone who may not write in the chat is refused, and is
// not given the answer kept for the first.
func TestARepeatFromSomeoneWhoMayNotWriteThereIsRefused(t *testing.T) {
	f := &fakePW{}
	m, base := pwModule(t, f, nil)
	title := "Ada's"
	m.Conv.CreateWith(&title, "ada", nil, &conversations.PWCodeLink{Site: "local", Session: "s1", Workspace: "/w", CreatedAt: m.Conv.Now()})
	d := namedDaemon(f, nil)
	if code, one := steerNamed(t, base, "s1", "use the winter data", "1766600000009-0.5"); code != 200 || one["id"] != "n1" {
		t.Fatalf("the first: %d %v", code, one)
	}
	m.A.Cfg.Auth.JWKSURL = "https://id.platform.example/jwks"
	m.A.Cfg.FrontAuth = true
	m.Convs.AuthEnabled = func() bool { return true }
	body := `{"text":"use the winter data","sendId":"1766600000009-0.5"}`
	r := auth.WithUser(httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(body)), &auth.User{ID: "bob", Username: "bob"})
	r.Header.Set("Content-Type", "application/json")
	r.SetPathValue("machine", directMachine)
	r.SetPathValue("id", "s1")
	r.SetPathValue("rest", "direction")
	rec := httptest.NewRecorder()
	if err := m.codeProxy(rec, r); err != nil {
		t.Fatal(err)
	}
	if rec.Code == 200 || strings.Contains(rec.Body.String(), `"n1"`) || d.steersSent() != 1 {
		t.Errorf("bob: %d %s; the daemon got %d steers", rec.Code, rec.Body, d.steersSent())
	}
}
