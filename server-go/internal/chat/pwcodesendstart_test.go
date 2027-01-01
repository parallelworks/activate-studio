package chat

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// stoppedPiko is a Studio of one whose piko daemon is not running: its
// socket is not there, and pw's start command is written down (starts).
// With come, the daemon comes up on the socket as pw starts it; once,
// it stops again after its first answer.
type stoppedPiko struct {
	m        *Module
	base     string
	f        *fakePW
	conv     string
	dir      string
	sock     string
	mu       sync.Mutex
	bodies   []map[string]any
	steers   int
	pictures int
}

func newStoppedPiko(t *testing.T, come, once bool) *stoppedPiko {
	t.Helper()
	dir, err := os.MkdirTemp("", "pws")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	p := &stoppedPiko{dir: dir, sock: filepath.Join(dir, "code.sock")}
	cli := startsPW(t, dir, 0)
	p.f = &fakePW{status: map[string]any{"machineId": "d1", "sendIds": true}, detail: map[string]any{"status": "idle"}}
	p.f.routes = map[string]http.HandlerFunc{
		"POST /v1/sessions/s1/messages": func(w http.ResponseWriter, r *http.Request) {
			var b map[string]any
			_ = json.NewDecoder(r.Body).Decode(&b)
			p.mu.Lock()
			p.bodies = append(p.bodies, b)
			n := len(p.bodies)
			p.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"turnId": "tn" + string(rune('0'+n)), "queued": false})
		},
		"POST /v1/sessions/s1/images": func(w http.ResponseWriter, r *http.Request) {
			p.mu.Lock()
			p.pictures++
			p.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"path": "/tmp/s1-1.png"})
		},
		"POST /v1/sessions/s1/direction": func(w http.ResponseWriter, r *http.Request) {
			p.mu.Lock()
			p.steers++
			p.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"delivered": true, "id": "note-1"})
		},
	}
	p.m, p.base, _ = pwModuleOn(t, p.f, map[string]string{"PW_CODE_SOCKET": p.sock, "PW_CLI": cli})
	p.conv = p.m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s1", Workspace: dir}).ID
	if come {
		stop := make(chan struct{})
		t.Cleanup(func() { close(stop) })
		go p.comeWhenStarted(stop, once)
	} else {
		t.Cleanup(func() { p.endStart() })
	}
	return p
}

// endStart ends a start the test left going before the next test:
// pwcode's start goes on after the sends that asked for it are answered,
// asking the socket for its status every 250 ms for 10 s, and the
// socket's path is read from the environment, the next test's by then.
// The daemon comes, and the start is joined (one start for every caller)
// and waited for, as #1437 does for its own; with the daemon answering,
// none is begun here. One whose pw has not run yet is waited for too: it
// would run the next test's pw, which counts its starts.
func (p *stoppedPiko) endStart() {
	// The daemon answers first (a daemon of the test may still be going
	// away), so the call below joins a start and never begins one.
	var l net.Listener
	for i := 0; i < 100 && l == nil; i++ {
		if l, _ = net.Listen("unix", p.sock); l == nil {
			time.Sleep(20 * time.Millisecond)
		}
	}
	if l == nil {
		return
	}
	srv := &http.Server{Handler: p.f}
	go srv.Serve(l)
	defer srv.Close()
	joinStart()
}

// joinStart waits for the start under way, one for every caller, to end.
func joinStart() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, _ = pwSites().Daemon.EnsureDaemon(ctx)
}

// newGatedPiko is a stoppedPiko whose daemon comes, once pw's start ran,
// only when come is called.
func newGatedPiko(t *testing.T) (*stoppedPiko, func()) {
	t.Helper()
	p := newStoppedPiko(t, false, false)
	gate, stop := make(chan struct{}), make(chan struct{})
	var o sync.Once
	t.Cleanup(func() { close(stop) })
	go func() {
		select {
		case <-gate:
		case <-stop:
			return
		}
		p.comeWhenStarted(stop, false)
	}()
	return p, func() { o.Do(func() { close(gate) }) }
}

// comeWhenStarted serves the daemon on the socket once pw's start command
// ran; once, it answers one request and is gone, as a daemon that dies:
// its socket is closed before that answer goes, the connection after it,
// and a message is never taken. Closing the socket after the answer, from
// a goroutine, let a busy machine bring the message in first, which the
// stand-in then took.
func (p *stoppedPiko) comeWhenStarted(stop chan struct{}, once bool) {
	for p.starts() == 0 {
		select {
		case <-stop:
			return
		case <-time.After(10 * time.Millisecond):
		}
	}
	l, err := net.Listen("unix", p.sock)
	if err != nil {
		return
	}
	var h http.Handler = p.f
	srv := &http.Server{}
	if once {
		var o sync.Once
		h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			first := false
			o.Do(func() { first = true; l.Close() })
			if !first || strings.HasSuffix(r.URL.Path, "/messages") {
				// Gone: no answer, as from a daemon that died.
				if c, _, err := http.NewResponseController(w).Hijack(); err == nil {
					c.Close()
				}
				return
			}
			w.Header().Set("Connection", "close")
			p.f.ServeHTTP(w, r)
		})
	}
	srv.Handler = h
	go srv.Serve(l)
	<-stop
	srv.Close()
}

// starts is how many times pw's start command ran.
func (p *stoppedPiko) starts() int {
	b, _ := os.ReadFile(filepath.Join(p.dir, "starts"))
	return strings.Count(string(b), "\n")
}

func (p *stoppedPiko) sent() ([]map[string]any, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]map[string]any{}, p.bodies...), p.steers
}

func (p *stoppedPiko) post(t *testing.T, ctx context.Context, route, body string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, p.base+"/api/code/machines/"+directMachine+"/sessions/s1"+route, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return res.StatusCode, out
}

// isStarting is what the page reads while it waits.
func (p *stoppedPiko) isStarting(t *testing.T) bool {
	return p.startingFor(t, "s1")
}

// startingFor is what the page of session reads.
func (p *stoppedPiko) startingFor(t *testing.T, session string) bool {
	_, out, _ := send(t, http.MethodGet, p.base+"/api/chat/pwcode/starting?machine="+directMachine+"&session="+session, "")
	return out["starting"] == true
}

// waiting is how many sends to s1 wait for piko to start.
func (p *stoppedPiko) waiting() int {
	p.m.pw.startsMu.Lock()
	defer p.m.pw.startsMu.Unlock()
	return len(p.m.pw.sendStarts[directMachine+"/s1"])
}

// postAsync posts as post does, its answer (status in "status") on the
// channel.
func (p *stoppedPiko) postAsync(t *testing.T, route, body string) chan map[string]any {
	done := make(chan map[string]any, 1)
	go func() {
		code, out := p.post(t, context.Background(), route, body)
		if out == nil {
			out = map[string]any{}
		}
		out["status"] = code
		done <- out
	}()
	return done
}

// doNotSend is the page's Do not send for s1.
func (p *stoppedPiko) doNotSend(t *testing.T) any {
	t.Helper()
	code, out, _ := send(t, http.MethodPost, p.base+"/api/chat/pwcode/starting/end", `{"machine":"`+directMachine+`","session":"s1"}`)
	if code != 200 {
		t.Fatalf("do not send: %d %v", code, out)
	}
	return out["ended"]
}

// A message sent while piko is not running starts it, waits for it and
// goes once, with its body, its name (sendId) and its pictures as sent.
func TestAMessageToPikoNotRunningStartsItAndGoesOnce(t *testing.T) {
	p := newStoppedPiko(t, true, false)
	code, out := p.post(t, context.Background(), "/messages", `{"text":"here is the pump curve","sendId":"1766700000000-0.5","images":[{"ref":"img-1"}]}`)
	if code != 200 || out["turnId"] == nil {
		t.Fatalf("the message: %d %v", code, out)
	}
	got, _ := p.sent()
	if len(got) != 1 || got[0]["sendId"] != "1766700000000-0.5" || !strings.HasSuffix(got[0]["text"].(string), "here is the pump curve") {
		t.Fatalf("the daemon got %v", got)
	}
	if img, _ := json.Marshal(got[0]["images"]); string(img) != `[{"ref":"img-1"}]` {
		t.Errorf("pictures %s", img)
	}
	if n := p.starts(); n != 1 {
		t.Errorf("pw started %d times", n)
	}
	if p.isStarting(t) {
		t.Error("still starting after the message went")
	}
}

// Two messages at once start one daemon, and each goes once.
func TestTwoMessagesTogetherStartOneDaemon(t *testing.T) {
	p := newStoppedPiko(t, true, false)
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i, text := range []string{"one", "two"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i], _ = p.post(t, context.Background(), "/messages", `{"text":"`+text+`","sendId":"1766700000001-`+text+`"}`)
		}()
	}
	wg.Wait()
	got, _ := p.sent()
	if codes[0] != 200 || codes[1] != 200 || len(got) != 2 {
		t.Fatalf("codes %v, the daemon got %v", codes, got)
	}
	if n := p.starts(); n != 1 {
		t.Errorf("pw started %d times", n)
	}
}

// A steer that finds piko not running starts it, and is refused as not
// sent, saying so: the turn it was for ended with the daemon, so it is
// not given to the new one as a steer, and never said to have reached the
// agent. (piko's view then sends the text as its next message.)
func TestASteerToPikoNotRunningIsRefusedAsNotSent(t *testing.T) {
	p := newStoppedPiko(t, true, false)
	code, out := p.post(t, context.Background(), "/direction", `{"text":"use the second inlet","sendId":"1766700000002-0.5"}`)
	if code != http.StatusServiceUnavailable || out["code"] != notRunningCode || out["detail"] != steerNotSentWhy {
		t.Fatalf("the steer: %d %v", code, out)
	}
	if _, steers := p.sent(); steers != 0 {
		t.Errorf("%d steers reached the daemon", steers)
	}
	if n := p.starts(); n != 1 {
		t.Errorf("pw started %d times", n)
	}
}

// Stop while a message waits for piko to start ends the wait: the message
// is not sent, then or after.
func TestStopWhileAMessageWaitsForPikoEndsItNotSent(t *testing.T) {
	p := newStoppedPiko(t, false, false)
	done := make(chan map[string]any, 1)
	go func() {
		code, out := p.post(t, context.Background(), "/messages", `{"text":"wait for me","sendId":"1766700000003-0.5"}`)
		out["status"] = code
		done <- out
	}()
	until(t, "the page to read that piko is starting", func() bool { return p.isStarting(t) })
	if code, _ := p.post(t, context.Background(), "/stop", `{}`); code != http.StatusNoContent {
		t.Fatalf("stop: %d", code)
	}
	out := <-done
	if out["status"] != http.StatusServiceUnavailable || out["code"] != notRunningCode || out["detail"] != waitEndedWhy {
		t.Fatalf("the message: %v", out)
	}
	if got, _ := p.sent(); len(got) != 0 {
		t.Errorf("sent %v", got)
	}
}

// Do not send ends every send to the session that waits for piko (two
// windows can each have one): neither goes, then or once piko runs. The
// page of another session is not told piko is starting for it.
func TestDoNotSendEndsEveryWaitOfTheSession(t *testing.T) {
	p, come := newGatedPiko(t)
	a := p.postAsync(t, "/messages", `{"text":"from one window","sendId":"1766700000009-0.1"}`)
	b := p.postAsync(t, "/messages", `{"text":"from another","sendId":"1766700000009-0.2"}`)
	until(t, "both to wait", func() bool { return p.waiting() == 2 })
	if !p.startingFor(t, "s1") || p.startingFor(t, "s2") {
		t.Fatalf("starting: s1 %v, s2 %v", p.startingFor(t, "s1"), p.startingFor(t, "s2"))
	}
	if p.doNotSend(t) != true {
		t.Fatal("ended nothing")
	}
	for _, d := range []chan map[string]any{a, b} {
		if out := <-d; out["status"] != http.StatusServiceUnavailable || out["code"] != notRunningCode || out["detail"] != waitEndedWhy {
			t.Fatalf("a message: %v", out)
		}
	}
	come()
	// Nothing waits any more, so the page's starting is false while the
	// start they asked for goes on: join it, and count when it is over.
	joinStart()
	if got, _ := p.sent(); len(got) != 0 || p.starts() != 1 {
		t.Errorf("sent %v, pw started %d times", got, p.starts())
	}
	// With nothing waiting, it ends nothing.
	if p.doNotSend(t) != false {
		t.Fatal("ended something")
	}
}

// Do not send on a message, then another at once, while pw still starts
// piko: the other waits and goes when piko runs.
func TestAMessageAfterDoNotSendWaitsAndGoes(t *testing.T) {
	p, come := newGatedPiko(t)
	first := p.postAsync(t, "/messages", `{"text":"not this","sendId":"1766700000010-0.1"}`)
	until(t, "the first to wait", func() bool { return p.waiting() == 1 })
	p.doNotSend(t)
	if out := <-first; out["detail"] != waitEndedWhy {
		t.Fatalf("the first: %v", out)
	}
	next := p.postAsync(t, "/messages", `{"text":"this instead","sendId":"1766700000010-0.2"}`)
	until(t, "the next to wait", func() bool { return p.waiting() == 1 })
	come()
	if out := <-next; out["status"] != 200 {
		t.Fatalf("the next: %v", out)
	}
	if got, _ := p.sent(); len(got) != 1 || !strings.HasSuffix(got[0]["text"].(string), "this instead") || p.starts() != 1 {
		t.Errorf("sent %v, pw started %d times", got, p.starts())
	}
}

// Do not send on a steer: piko's view sends its text on as a message,
// which is refused once, at once; the same text sent again, and any other
// message, wait for piko as usual and go.
func TestASteerEndedByDoNotSendIsNotSentOnAsAMessage(t *testing.T) {
	p, come := newGatedPiko(t)
	steer := p.postAsync(t, "/direction", `{"text":"use the second inlet","sendId":"1766700000011-0.1"}`)
	until(t, "the steer to wait", func() bool { return p.waiting() == 1 })
	p.doNotSend(t)
	if out := <-steer; out["detail"] != waitEndedWhy {
		t.Fatalf("the steer: %v", out)
	}
	at := time.Now()
	if code, out := p.post(t, context.Background(), "/messages", `{"text":"use the second inlet","sendId":"1766700000011-0.2"}`); code != http.StatusServiceUnavailable || out["detail"] != waitEndedWhy || time.Since(at) > 2*time.Second {
		t.Fatalf("sent on: %d %v in %v", code, out, time.Since(at))
	}
	again := p.postAsync(t, "/messages", `{"text":"use the second inlet","sendId":"1766700000011-0.3"}`)
	other := p.postAsync(t, "/messages", `{"text":"and the margin?","sendId":"1766700000011-0.4"}`)
	until(t, "both to wait", func() bool { return p.waiting() == 2 })
	come()
	for _, d := range []chan map[string]any{again, other} {
		if out := <-d; out["status"] != 200 {
			t.Fatalf("a message: %v", out)
		}
	}
	if got, steers := p.sent(); len(got) != 2 || steers != 0 {
		t.Errorf("sent %v, %d steers", got, steers)
	}
}

// A held steer is forgotten after its while where piko's view never sends
// it on: the same text then waits for piko as any message does.
func TestAHeldSteerIsForgottenAfterItsWhile(t *testing.T) {
	was := steerHoldFor
	steerHoldFor = 100 * time.Millisecond
	t.Cleanup(func() { steerHoldFor = was })
	p, come := newGatedPiko(t)
	steer := p.postAsync(t, "/direction", `{"text":"use the second inlet","sendId":"1766700000012-0.1"}`)
	until(t, "the steer to wait", func() bool { return p.waiting() == 1 })
	p.doNotSend(t)
	<-steer
	time.Sleep(200 * time.Millisecond)
	later := p.postAsync(t, "/messages", `{"text":"use the second inlet","sendId":"1766700000012-0.2"}`)
	until(t, "it to wait", func() bool { return p.waiting() == 1 })
	come()
	if out := <-later; out["status"] != 200 {
		t.Fatalf("later: %v", out)
	}
}

// A picture attached while piko is not running starts it and is saved
// with the session once it runs, as a message is sent.
func TestAPictureToPikoNotRunningStartsIt(t *testing.T) {
	p := newStoppedPiko(t, true, false)
	code, out := p.post(t, context.Background(), "/images", `{"seq":1,"mime":"image/png","data":"iVBORw0KGgo="}`)
	if code != 200 || out["path"] == nil {
		t.Fatalf("the picture: %d %v", code, out)
	}
	p.mu.Lock()
	n := p.pictures
	p.mu.Unlock()
	if n != 1 || p.starts() != 1 {
		t.Errorf("saved %d times, pw started %d times", n, p.starts())
	}
}

// The wait has a bound.
func TestAWaitForPikoHasABound(t *testing.T) {
	was := sendStartWait
	sendStartWait = 300 * time.Millisecond
	t.Cleanup(func() { sendStartWait = was })
	p := newStoppedPiko(t, false, false)
	code, out := p.post(t, context.Background(), "/messages", `{"text":"anyone?","sendId":"1766700000004-0.5"}`)
	if code != http.StatusServiceUnavailable || out["code"] != notRunningCode || !strings.HasPrefix(out["detail"].(string), "piko did not start within 300ms, so this was not sent.") {
		t.Fatalf("the message: %d %v", code, out)
	}
}

// pw's start command ran and no daemon came: the message is not sent, in
// the words of a piko that did not start (not the daemon's own words).
func TestADaemonThatNeverComesIsSaidNotStarted(t *testing.T) {
	p := newStoppedPiko(t, false, false)
	code, out := p.post(t, context.Background(), "/messages", `{"text":"anyone there?","sendId":"1766700000008-0.5"}`)
	if code != http.StatusServiceUnavailable || out["code"] != notRunningCode || out["detail"] != pikoNotStartedForSend {
		t.Fatalf("the message: %d %v", code, out)
	}
	if n := p.starts(); n != 1 {
		t.Errorf("pw started %d times", n)
	}
}

// A page that goes away while its message waits: the message is not sent,
// then or once piko runs, and the chat keeps it as not sent.
func TestAPageThatGoesAwayWhileWaitingKeepsItsMessageNotSent(t *testing.T) {
	p := newStoppedPiko(t, false, false)
	ctx, cancel := context.WithCancel(context.Background())
	go p.post(t, ctx, "/messages", `{"text":"keep this one","sendId":"1766700000005-0.5"}`)
	until(t, "the page to read that piko is starting", func() bool { return p.isStarting(t) })
	cancel()
	until(t, "the message kept as not sent", func() bool {
		for _, mm := range p.m.Conv.Get(p.conv).Messages {
			if mm.Role == "user" && mm.Unsent && mm.Text() == "keep this one" {
				return true
			}
		}
		return false
	})
	if got, _ := p.sent(); len(got) != 0 {
		t.Errorf("sent %v", got)
	}
}

// With the Studio told to stop using the pw CLI, nothing is started: the
// message says it was not sent, and why.
func TestNothingStartsWhereTheStudioIsNotUsingThePWCLI(t *testing.T) {
	p := newStoppedPiko(t, true, false)
	if err := p.m.pf.Stop(true); err != nil {
		t.Fatal(err)
	}
	code, out := p.post(t, context.Background(), "/messages", `{"text":"not now","sendId":"1766700000006-0.5"}`)
	// Refused before piko is asked anything, as before.
	if code != http.StatusConflict || !strings.HasPrefix(out["detail"].(string), "piko needs ACTIVATE") || p.starts() != 0 {
		t.Fatalf("the message: %d %v, pw started %d times", code, out, p.starts())
	}
	if got, _ := p.sent(); len(got) != 0 {
		t.Errorf("sent %v", got)
	}
}

// A daemon that starts and stops at once is started once for a message,
// which is then said not sent: no loop of starts.
func TestADaemonThatStopsAtOnceIsStartedOnceForAMessage(t *testing.T) {
	p := newStoppedPiko(t, true, true)
	code, out := p.post(t, context.Background(), "/messages", `{"text":"try once","sendId":"1766700000007-0.5"}`)
	if code != http.StatusServiceUnavailable || out["code"] != notRunningCode || out["detail"] != startedAndStoppedWhy {
		t.Fatalf("the message: %d %v", code, out)
	}
	if n := p.starts(); n != 1 {
		t.Errorf("pw started %d times", n)
	}
	if got, _ := p.sent(); len(got) != 0 {
		t.Errorf("sent %v", got)
	}
}

// Only this computer's piko of a Studio of one is started for a send: not
// on a Studio people sign in to, not a session on another machine, not an
// endpoint's daemon.
func TestOnlyThisComputersPikoOfAStudioOfOneIsStartedForASend(t *testing.T) {
	p := newStoppedPiko(t, false, false)
	d := pwSites().Daemon
	if !p.m.startsForSend(&pwTarget{client: d.Local()}) {
		t.Fatal("this computer's piko of a Studio of one is not started")
	}
	for name, tg := range map[string]*pwTarget{
		"another machine": {client: d.Local(), relay: true},
		"an endpoint":     {client: d.Local(), endpoint: "ep"},
		"a cluster's":     {client: d.Remote("pw://me/cluster", "key")},
	} {
		if p.m.startsForSend(tg) {
			t.Errorf("%s is started", name)
		}
	}
	p.m.A.Cfg.Auth.JWKSURL = "http://127.0.0.1:9/keys"
	if p.m.startsForSend(&pwTarget{client: d.Local()}) {
		t.Error("started on a Studio people sign in to")
	}
}
