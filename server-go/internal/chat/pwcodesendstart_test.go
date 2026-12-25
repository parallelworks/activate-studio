package chat

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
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
	cli := filepath.Join(dir, "pw")
	os.WriteFile(cli, []byte("#!/bin/sh\necho \"$*\" >> "+filepath.Join(dir, "starts")+"\n"), 0o755)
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

// endStart lets a start the test left waiting end before the next test:
// pwcode's start goes on after the send that asked for it is answered,
// asking the socket for its status every 250 ms, and the socket's path is
// read from the environment, which is the next test's by then. The daemon
// comes, and the first status it is asked ends the start (none asked
// within 2s: no start was left).
func (p *stoppedPiko) endStart() {
	if p.starts() == 0 {
		return
	}
	l, err := net.Listen("unix", p.sock)
	if err != nil {
		return
	}
	asked := make(chan struct{})
	var o sync.Once
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.f.ServeHTTP(w, r)
		if r.URL.Path == "/v1/status" {
			o.Do(func() { close(asked) })
		}
	})}
	go srv.Serve(l)
	select {
	case <-asked:
		time.Sleep(50 * time.Millisecond)
	case <-time.After(2 * time.Second):
	}
	srv.Close()
}

// comeWhenStarted serves the daemon on the socket once pw's start command
// ran; once, it closes after its first answer, as a daemon that dies.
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
			p.f.ServeHTTP(w, r)
			o.Do(func() { go func() { l.Close() }() })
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
	_, out, _ := send(t, http.MethodGet, p.base+"/api/chat/pwcode/starting", "")
	return out["starting"] == true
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
// route stops no turn.
func TestDoNotSendEndsEveryWaitOfTheSession(t *testing.T) {
	p := newStoppedPiko(t, false, false)
	done := make(chan map[string]any, 2)
	for i, text := range []string{"from one window", "from another"} {
		go func() {
			code, out := p.post(t, context.Background(), "/messages", `{"text":"`+text+`","sendId":"1766700000009-0.`+strconv.Itoa(i)+`"}`)
			if out == nil {
				out = map[string]any{}
			}
			out["status"] = code
			done <- out
		}()
	}
	until(t, "both to wait", func() bool {
		p.m.pw.startsMu.Lock()
		defer p.m.pw.startsMu.Unlock()
		return len(p.m.pw.sendStarts[directMachine+"/s1"]) == 2
	})
	code, out, _ := send(t, http.MethodPost, p.base+"/api/chat/pwcode/starting/end", `{"machine":"`+directMachine+`","session":"s1"}`)
	if code != 200 || out["ended"] != true {
		t.Fatalf("do not send: %d %v", code, out)
	}
	for range 2 {
		if out := <-done; out["status"] != http.StatusServiceUnavailable || out["code"] != notRunningCode || out["detail"] != waitEndedWhy {
			t.Fatalf("a message: %v", out)
		}
	}
	// piko's view sends a steer it was refused on as a message: while the
	// same start goes on, that is not sent either, and starts nothing.
	at := time.Now()
	if code, out := p.post(t, context.Background(), "/messages", `{"text":"a steer sent on","sendId":"1766700000009-0.7"}`); code != http.StatusServiceUnavailable || out["detail"] != waitEndedWhy || time.Since(at) > 2*time.Second {
		t.Fatalf("sent on: %d %v in %v", code, out, time.Since(at))
	}
	if got, _ := p.sent(); len(got) != 0 || p.starts() != 1 {
		t.Errorf("sent %v, pw started %d times", got, p.starts())
	}
	// With nothing waiting, it ends nothing, and asks the daemon nothing.
	if code, out, _ := send(t, http.MethodPost, p.base+"/api/chat/pwcode/starting/end", `{"machine":"`+directMachine+`","session":"s1"}`); code != 200 || out["ended"] != false {
		t.Fatalf("again: %d %v", code, out)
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
