package chat

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/harness"
)

// refusal is a daemon route that answers status with a problem saying detail.
func refusal(status int, detail string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"title":"x","status":` + strconv.Itoa(status) + `,"detail":"` + detail + `"}`))
	}
}

// A Stop piko does not take says that the reply was not stopped and may
// still run, to press Stop again, then what piko said; the reply that had
// just ended needed none, and that is no error.
func TestAStopPikoDoesNotTakeSaysSo(t *testing.T) {
	cases := []struct {
		name, route string
		status      int
		said        string
		idle        bool
		want        string
	}{
		{"no such route", "/stop", 404, "no such route", false, "The reply was not stopped and may still be running. Press Stop again. piko said: no such route."},
		{"its own error", "/stop", 500, "the turn would not end", false, "The reply was not stopped and may still be running. Press Stop again. piko said: the turn would not end."},
		{"a subagent", "/subagents/a1/stop", 404, "no such route", false, "The subagent was not stopped and may still be running. Press its Stop again. piko said: no such route."},
		{"all subagents", "/subagents/stop-all", 500, "busy", false, "The subagents were not stopped and may still be running. Press Stop all again. piko said: busy."},
		{"the reply had ended", "/stop", 409, "no turn is running", true, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			local, remote := &fakePW{}, &fakePW{}
			_, base, _, _ := relayModule(t, local, remote)
			relayedChat(t, base)
			status := "running"
			if c.idle {
				status = "idle"
			}
			remote.mu.Lock()
			remote.routes = map[string]http.HandlerFunc{
				"POST /v1/sessions/s1" + c.route: refusal(c.status, c.said),
				"GET /v1/sessions/s1":            serveAs("application/json", `{"id":"s1","status":"`+status+`","workspace":"/home/me/solver"}`),
			}
			remote.mu.Unlock()
			code, out, _ := send(t, http.MethodPost, base+"/api/code/machines/m2/sessions/s1"+c.route, `{}`)
			if c.want == "" {
				if code >= 400 {
					t.Fatalf("an error for a reply that had ended: %d %v", code, out)
				}
				return
			}
			if code < 400 || out["detail"] != c.want {
				t.Fatalf("%d %v\nwant %q", code, out, c.want)
			}
		})
	}
}

// A Stop that does not reach piko says so in plain words, not the
// connection's own.
func TestAStopThatDoesNotReachPikoSaysSoPlainly(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "messages": []any{map[string]any{"role": "user", "content": "hello"}}})
	f.mu.Lock()
	f.routes = map[string]http.HandlerFunc{
		"POST /v1/sessions/s1/stop": func(w http.ResponseWriter, r *http.Request) {
			hj, ok := w.(http.Hijacker)
			if !ok {
				t.Error("no hijack")
				return
			}
			conn, _, _ := hj.Hijack()
			conn.Close()
		},
		"GET /v1/sessions/s1": serveAs("application/json", `{"id":"s1","status":"running"}`),
	}
	f.mu.Unlock()
	code, out, _ := send(t, http.MethodPost, base+"/api/code/machines/"+directMachine+"/sessions/s1/stop", `{}`)
	d, _ := out["detail"].(string)
	if code < 400 || !strings.HasPrefix(d, "The reply was not stopped and may still be running. Press Stop again. piko") || strings.Contains(d, "EOF") || strings.Contains(d, "connection") {
		t.Fatalf("%d %v", code, out)
	}
}

// A Stop an outside harness refuses leaves its reply running, with its
// Stop, and says so with what the harness said; a second Stop it takes
// ends the turn. A Stop as the turn ends is no error.
func TestAStopAHarnessRefusesSaysSoAndCanBePressedAgain(t *testing.T) {
	running := make(chan struct{})
	f := &fakeHarness{refuse: []error{errors.New("turn is busy")}, run: func(ctx context.Context, _ *fakeSession, _ func(harness.Event)) error {
		close(running)
		<-ctx.Done()
		return ctx.Err()
	}}
	m, base, _ := withHarness(t, f)
	c := m.Conv.Create(nil, "")
	done := make(chan string, 1)
	go func() { done <- askIt(t, base, c.ID, "u1", "q", nil) }()
	<-running
	stop := base + "/api/chat/conversations/" + c.ID + "/stop"
	st, out, _ := send(t, "POST", stop, "")
	if want := "The reply was not stopped and may still be running. Press Stop again. URSA said: turn is busy."; st != 502 || out["error"] != want && out["message"] != want && out["detail"] != want {
		t.Fatalf("first stop: %d %v", st, out)
	}
	if g := get(t, base+"/api/chat/conversations/"+c.ID+"/generating"); g == nil {
		t.Fatalf("the reply is no longer followed")
	}
	select {
	case <-done:
		t.Fatal("the turn ended on a refused Stop")
	case <-time.After(100 * time.Millisecond):
	}
	if st, out, _ := send(t, "POST", stop, ""); st != 200 || out["stopped"] != true {
		t.Fatalf("second stop: %d %v", st, out)
	}
	<-done
}

func TestAStopAsAHarnesssTurnEndsIsNoError(t *testing.T) {
	running, end := make(chan struct{}), make(chan struct{})
	f := &fakeHarness{refuse: []error{errors.New("no such turn")}, run: func(ctx context.Context, _ *fakeSession, _ func(harness.Event)) error {
		close(running)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-end:
			return nil
		}
	}}
	f.onCancel = func() { close(end) }
	m, base, _ := withHarness(t, f)
	c := m.Conv.Create(nil, "")
	done := make(chan string, 1)
	go func() { done <- askIt(t, base, c.ID, "u1", "q", nil) }()
	<-running
	if st, out, _ := send(t, "POST", base+"/api/chat/conversations/"+c.ID+"/stop", ""); st != 200 {
		t.Fatalf("stop: %d %v", st, out)
	}
	<-done
}

// A Stop as a new chat's first message is handed to piko, whose interrupt
// piko refuses, says the reply was not stopped, as any Stop that fails does.
func TestStopAsAFirstMessageIsSentThatFailsSaysSo(t *testing.T) {
	f := &fakePW{script: helloTurn, refuseInterrupt: true}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	reached, release := holdAt(f, "POST /v1/sessions/s1/messages")
	cancel, ended := streamFor(t, base, c.ID, "take the tide")
	defer cancel()
	awaitClose(t, reached, "the message being handed")
	type answer struct {
		code int
		out  map[string]any
	}
	stopped := make(chan answer, 1)
	go func() {
		code, out, _ := send(t, http.MethodPost, base+"/api/chat/conversations/"+c.ID+"/stop", "")
		stopped <- answer{code, out}
	}()
	time.Sleep(50 * time.Millisecond)
	close(release)
	var a answer
	select {
	case a = <-stopped:
	case <-time.After(30 * time.Second):
		t.Fatal("Stop did not answer")
	}
	if a.code != http.StatusBadGateway || !strings.Contains(fmt.Sprint(a.out), stopFailed) {
		t.Fatalf("stop: %d %v", a.code, a.out)
	}
	cancel()
	awaitClose(t, ended, "end of the page's request")
	until(t, "the start to end", func() bool { return !m.following(c.ID) })
}
