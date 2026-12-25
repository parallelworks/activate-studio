//go:build !windows

package chat

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// A stall is piko's daemon not answering for a while (a loaded computer,
// one waking up, a slow disk), as a daemon stopped by SIGSTOP: its socket
// takes each request and nothing answers it. A chat of piko's stays with
// piko through one: each message gets Retry on piko and goes once, the
// Studio assistant answers nothing, and piko is offered again within a few
// seconds of answering.

// stallWaits makes the Studio's waits on piko short, as a test's frozen
// stand-in would otherwise hold each request for half a minute.
func stallWaits(t *testing.T) {
	t.Cleanup(pwcode.TestWaits(300*time.Millisecond, 700*time.Millisecond))
}

// freeze holds each request f gets from now (or, with after, from the
// first request after that route) until thaw, as SIGSTOP holds a daemon.
func freeze(t *testing.T, f *fakePW, after string) (thaw func()) {
	held := make(chan struct{})
	var once sync.Once
	var mu sync.Mutex
	on := after == ""
	f.mu.Lock()
	f.before = func(route string) {
		mu.Lock()
		hold := on
		if route == after {
			on = true
		}
		mu.Unlock()
		if hold {
			<-held
		}
	}
	f.mu.Unlock()
	thaw = func() {
		once.Do(func() {
			f.mu.Lock()
			f.before = nil
			f.mu.Unlock()
			close(held)
		})
	}
	t.Cleanup(thaw)
	return thaw
}

// saysStallPlainly fails t where sse is not piko's failure in the words a
// person who runs their own Studio is told, with Retry, or says what the
// socket or pw said.
func saysStallPlainly(t *testing.T, sse, what string) {
	t.Helper()
	if !strings.Contains(sse, `"message":"`+pikoNotAnsweringHere+`","kind":"pwcode"`) {
		t.Errorf("%s: not said plainly:\n%s", what, sse)
	}
	for _, raw := range []string{`Get \"`, "context deadline", "i/o timeout", ".sock", "unreachable", "administrator", "piko daemon"} {
		if strings.Contains(sse, raw) {
			t.Errorf("%s: says %q:\n%s", what, raw, sse)
		}
	}
	if strings.Contains(sse, "engine_fallback") || strings.Contains(sse, "pwcode_fallback") {
		t.Errorf("%s: the Studio took it:\n%s", what, sse)
	}
}

// unsent says whether the chat keeps message id as not sent, which Retry
// sends.
func unsent(m *Module, conv, id string) bool {
	for _, msg := range m.Conv.Get(conv).Messages {
		if msg.ID == id {
			return msg.Unsent
		}
	}
	// Refused before it was kept: the page keeps it, with Retry.
	return true
}

// checkedDaemon turns on the Studio's check of each connection to piko on
// this computer, as it runs outside tests: the daemon's status is asked on
// the connection before a request goes, so a frozen daemon is found out
// before anything of a message is written to it (pwcode dialCheckedOnce).
func checkedDaemon(t *testing.T, m *Module, f *fakePW) {
	pwcode.TestPlatformCheck(true)
	t.Cleanup(func() { pwcode.TestPlatformCheck(false) })
	f.mu.Lock()
	f.status = map[string]any{"platformHost": m.pf.StudioHost(), "pid": 7}
	f.mu.Unlock()
}

// offeredWithin reads GET /api/chat/engine as the page does by itself
// (never a press) until piko is offered, up to d.
func offeredWithin(t *testing.T, u string, d time.Duration) map[string]any {
	t.Helper()
	var out map[string]any
	for until := time.Now().Add(d); time.Now().Before(until); time.Sleep(200 * time.Millisecond) {
		if out = get(t, u); out["pwcode"] == true {
			return out
		}
	}
	return out
}

// Case 1 and 2, on a Studio with piko on its endpoint and no ACTIVATE
// sign-in, the daemon frozen before the chat's first message: the first
// message, and the next, fail on piko with Retry, in plain words; the
// Studio assistant answers neither; the chat and new chats stay piko's;
// piko is offered again within a few seconds of answering; and Retry then
// sends the first to piko, once.
func TestAStallBeforeTheFirstMessageKeepsTheChatWithPiko(t *testing.T) {
	stallWaits(t)
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base, gw, _ := endpointOnlyBed(t, f, e, "", true)
	thaw := freeze(t, e, "")
	c := m.Conv.Create(nil, "")
	sse := post(t, base, hello(c.ID, map[string]any{"newChatEngine": "pwcode", "model": "m"}))
	saysStallPlainly(t, sse, "first")
	if studioAsked(gw) != 0 || !unsent(m, c.ID, "u1") {
		t.Fatalf("first: Studio asked %d, unsent %v\n%s", studioAsked(gw), unsent(m, c.ID, "u1"), sse)
	}
	// The next message, during the same stall, the chat having said
	// nothing more of what answers it.
	sse = post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u2", "newChatEngine": "pwcode", "model": "m", "messages": []any{map[string]any{"role": "user", "content": "And?"}}})
	saysStallPlainly(t, sse, "next")
	if studioAsked(gw) != 0 || conversationEngine(m.Conv.Get(c.ID)) == engineStudio {
		t.Fatalf("next: Studio asked %d, chat kept as %q", studioAsked(gw), conversationEngine(m.Conv.Get(c.ID)))
	}
	// The menu: piko is what answers, not offered for now, and why.
	out := get(t, base+"/api/chat/engine?conversation="+c.ID+"&last=pwcode")
	if out["current"] != "pwcode" || out["pwcode"] != false || out["stalled"] != true || out["reason"] != pikoNotAnsweringHere {
		t.Fatalf("menu during the stall: %v", out)
	}
	if out := get(t, base+"/api/chat/engine?last=pwcode"); out["current"] != "pwcode" {
		t.Fatalf("a new chat during the stall: %v", out)
	}
	// Nor does piko take a new chat of one who never chose it.
	if out := get(t, base+"/api/chat/engine"); out["default"] != "studio" || out["current"] != "studio" {
		t.Fatalf("a new chat with no choice during the stall: %v", out)
	}
	thaw()
	if out := offeredWithin(t, base+"/api/chat/engine?conversation="+c.ID+"&last=pwcode", 4*time.Second); out["pwcode"] != true || out["current"] != "pwcode" {
		t.Fatalf("not offered again within 4 s of answering: %v", out)
	}
	// Retry sends the first message again.
	sse = post(t, base, hello(c.ID, map[string]any{"newChatEngine": "pwcode", "model": "m"}))
	if len(e.created) != 1 || studioAsked(gw) != 0 || f.calls != 0 || !strings.Contains(sse, "event: pwcode") {
		t.Fatalf("Retry: endpoint's made %d; Studio asked %d; account's asked %d\n%s", len(e.created), studioAsked(gw), f.calls, sse)
	}
	if n := strings.Count(strings.Join(e.messages, "\n")+"\n"+promptsOf(e), "Hello"); n != 1 {
		t.Errorf("piko got the message %d times: %q %q", n, e.messages, promptsOf(e))
	}
}

// promptsOf is what each session f made was started with.
func promptsOf(f *fakePW) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.created {
		if p, _ := c["prompt"].(string); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "\n")
}

// Case 1 on a Studio signed in to ACTIVATE, where piko answers new chats
// by default: a new chat's first message, sent during a stall with nothing
// chosen, waits for piko with Retry, and new chats still start with piko.
func TestAStallBeforeTheFirstMessageByDefaultKeepsTheChatWithPiko(t *testing.T) {
	stallWaits(t)
	f := &fakePW{script: helloTurn}
	m, base, gw := pwModuleGW(t, f, nil)
	if out := get(t, base+"/api/chat/engine"); out["default"] != "pwcode" {
		t.Fatalf("engine: %v", out)
	}
	thaw := freeze(t, f, "")
	c := m.Conv.Create(nil, "")
	sse := post(t, base, hello(c.ID, map[string]any{"model": "m"}))
	saysStallPlainly(t, sse, "first")
	if studioAsked(gw) != 0 || conversationEngine(m.Conv.Get(c.ID)) == engineStudio || !unsent(m, c.ID, "u1") {
		t.Fatalf("Studio asked %d; chat kept as %q; unsent %v\n%s", studioAsked(gw), conversationEngine(m.Conv.Get(c.ID)), unsent(m, c.ID, "u1"), sse)
	}
	if out := get(t, base+"/api/chat/engine"); out["default"] != "pwcode" || out["stalled"] != true {
		t.Fatalf("new chats during the stall: %v", out)
	}
	thaw()
	if out := offeredWithin(t, base+"/api/chat/engine?conversation="+c.ID, 4*time.Second); out["pwcode"] != true || out["current"] != "pwcode" {
		t.Fatalf("not offered again within 4 s of answering: %v", out)
	}
	post(t, base, hello(c.ID, map[string]any{"model": "m"}))
	if len(f.messages)+strings.Count(promptsOf(f), "Hello") != 1 || studioAsked(gw) != 0 {
		t.Fatalf("Retry: sent %q, made with %q; Studio asked %d", f.messages, promptsOf(f), studioAsked(gw))
	}
}

// Frozen between the session's making and its first event: the stall is
// not taken for piko failing to reach the Studio's tools, so the Studio
// assistant answers nothing, and new chats do not start with it for the
// next ten minutes. The message waits with Retry; the session made as
// piko stalled is archived once it answers; Retry goes to piko, once.
func TestAStallAsTheSessionIsMadeIsNotToolsDown(t *testing.T) {
	stallWaits(t)
	f := &fakePW{script: helloTurn, mcp: "ok"}
	m, base, gw := pwModuleGW(t, f, nil)
	thaw := freeze(t, f, "POST /v1/sessions")
	c := m.Conv.Create(nil, "")
	sse := post(t, base, hello(c.ID, map[string]any{"engine": "pwcode", "model": "m"}))
	saysStallPlainly(t, sse, "first")
	if studioAsked(gw) != 0 || !unsent(m, c.ID, "u1") {
		t.Fatalf("Studio asked %d; unsent %v\n%s", studioAsked(gw), unsent(m, c.ID, "u1"), sse)
	}
	if out := get(t, base+"/api/chat/engine"); out["default"] != "pwcode" || out["toolsDown"] != nil {
		t.Fatalf("new chats after the stall: %v", out)
	}
	thaw()
	if out := offeredWithin(t, base+"/api/chat/engine?conversation="+c.ID, 4*time.Second); out["pwcode"] != true || out["current"] != "pwcode" {
		t.Fatalf("not offered again within 4 s of answering: %v", out)
	}
	sse = post(t, base, hello(c.ID, map[string]any{"engine": "pwcode", "model": "m"}))
	if !strings.Contains(sse, "event: pwcode") || studioAsked(gw) != 0 {
		t.Fatalf("Retry: Studio asked %d\n%s", studioAsked(gw), sse)
	}
	if len(f.messages)+strings.Count(promptsOf(f), "Hello") != 1 {
		t.Errorf("piko got the message: sent %q, made with %q", f.messages, promptsOf(f))
	}
	for until := time.Now().Add(7 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		f.mu.Lock()
		n := f.archived
		f.mu.Unlock()
		if n >= 1 {
			break
		}
		if time.Now().After(until) {
			t.Fatal("the session made as piko stalled was not archived")
		}
	}
}

// Case 5 and 6, in a chat that has a piko session: a stall is said in
// words for people, with what a person who runs their own Studio can do,
// both to a message the chat sends and to one sent from the session's
// view; neither goes to the Studio assistant, and the message goes once
// piko answers.
func TestAStallInAChatWithASessionIsSaidPlainly(t *testing.T) {
	stallWaits(t)
	f := &fakePW{script: helloTurn, mcp: "ok"}
	m, base, gw := pwModuleGW(t, f, nil)
	checkedDaemon(t, m, f)
	c := m.Conv.Create(nil, "")
	post(t, base, hello(c.ID, map[string]any{"model": "m"}))
	if l := m.Conv.Get(c.ID).PWCode; l == nil || l.Session != "s1" {
		t.Fatalf("no session: %+v", l)
	}
	thaw := freeze(t, f, "")
	sse := post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u2", "model": "m", "messages": []any{map[string]any{"role": "user", "content": "Which note mentions the fan?"}}})
	saysStallPlainly(t, sse, "from the chat")
	if studioAsked(gw) != 0 || !unsent(m, c.ID, "u2") {
		t.Fatalf("Studio asked %d; unsent %v", studioAsked(gw), unsent(m, c.ID, "u2"))
	}
	code, out, _ := send(t, http.MethodPost, base+"/api/code/machines/studio/sessions/s1/messages", `{"text":"Which note mentions the fan?"}`)
	if code < 400 || out["detail"] != pikoNotAnsweringHere {
		t.Errorf("from the view: %d %v", code, out)
	}
	thaw()
	if out := offeredWithin(t, base+"/api/chat/engine?conversation="+c.ID, 4*time.Second); out["pwcode"] != true {
		t.Fatalf("not offered again within 4 s of answering: %v", out)
	}
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u2", "model": "m", "messages": []any{map[string]any{"role": "user", "content": "Which note mentions the fan?"}}})
	if n := strings.Count(strings.Join(f.messages, "\n"), "fan"); n != 1 || studioAsked(gw) != 0 {
		t.Fatalf("piko got it %d times; Studio asked %d", n, studioAsked(gw))
	}
}

// brokenPW is a pw that runs and fails to start its daemon, as one missing
// a library does, and counts its starts.
func brokenPW(t *testing.T) (cli string, starts func() int) {
	dir := t.TempDir()
	cli = filepath.Join(dir, "pw")
	count := filepath.Join(dir, "starts")
	script := "#!/bin/sh\ncase \"$*\" in *daemon*start*) echo x >> " + count + "; echo 'pw: cannot load libfoo' >&2; exit 1;; esac\necho 'pw version v8.6.0'\n"
	if err := os.WriteFile(cli, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return cli, func() int { b, _ := os.ReadFile(count); return len(b) / 2 }
}

// stepClock sets the module's clock for the keep of piko's answer, moved on
// by the func it gives.
func stepClock(m *Module) (step func(time.Duration)) {
	var mu sync.Mutex
	now := time.Now()
	m.pw.mu.Lock()
	m.pw.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	m.pw.mu.Unlock()
	return func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }
}

func TestAPWThatFailsToStartIsNoStall(t *testing.T) {
	cli, starts := brokenPW(t)
	f := &fakePW{script: helloTurn}
	m, base, gw := pwModuleGW(t, f, map[string]string{"PW_CODE_SOCKET": filepath.Join(filepath.Dir(cli), "no.sock"), "PW_CLI": cli})
	step := stepClock(m)
	out := get(t, base+"/api/chat/engine")
	if out["default"] != engineStudio || out["stalled"] != false || out["pwcode"] != false {
		t.Fatalf("a pw that fails to start: default %v, stalled %v, pwcode %v; want studio, false, false", out["default"], out["stalled"], out["pwcode"])
	}
	if out["reason"] != pikoNotStartedHere {
		t.Fatalf("reason on a Studio of one = %v, want %q", out["reason"], pikoNotStartedHere)
	}
	c := m.Conv.Create(nil, "")
	sse := post(t, base, hello(c.ID, map[string]any{"model": "m"}))
	if studioAsked(gw) == 0 {
		t.Fatalf("a new chat with nothing picked was not answered by the Studio assistant:\n%s", sse)
	}
	n := starts()
	for i := 0; i < 4; i++ {
		step(3 * time.Second)
		if out := get(t, base+"/api/chat/engine?conversation="+c.ID); out["stalled"] != false {
			t.Fatalf("stalled = %v after %d s, want false", out["stalled"], 3*(i+1))
		}
	}
	if d := starts() - n; d != 0 {
		t.Fatalf("pw was started %d times in 12 s of the page's reads, want 0 (a failed start is kept)", d)
	}
}

func TestAPWThatFailsToStartForTheEndpointIsSaidWithItsCause(t *testing.T) {
	cli, _ := brokenPW(t)
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base, gw, _ := endpointOnlyBed(t, f, e, "", true)
	t.Setenv("PW_CLI", cli)
	pwSites().Daemon.TestEndpointSocket(filepath.Join(filepath.Dir(cli), "no.sock"))
	m.forgetPWCodeAvailability("")
	out := get(t, base+"/api/chat/engine?last=pwcode")
	if out["default"] != engineStudio || out["stalled"] != false {
		t.Fatalf("endpoint pw that fails to start: default %v, stalled %v; want studio, false", out["default"], out["stalled"])
	}
	why, _ := out["reason"].(string)
	if !strings.HasPrefix(why, "piko for your endpoint did not start: ") || !strings.Contains(why, "libfoo") {
		t.Fatalf("reason = %q, want main's sentence with pw's cause", why)
	}
	c := m.Conv.Create(nil, "")
	sse := post(t, base, hello(c.ID, map[string]any{"newChatEngine": "pwcode", "model": "m"}))
	if studioAsked(gw) == 0 || !strings.Contains(sse, "libfoo") {
		t.Fatalf("piko asked for, pw failing to start: the Studio assistant should answer with the cause in its note:\n%s", sse)
	}
}
