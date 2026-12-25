//go:build !windows

package chat

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// A message sent while piko is stalled: where the session's transcript is
// not answered, the session is not read as well, so the person is told
// that piko is not answering no later than one read of the session took.
func TestASendToAStalledPikoReadsWhereItStandsOnce(t *testing.T) {
	stallWaits(t)
	f := &fakePW{}
	m, base := pwModule(t, f, nil)
	queues(f)
	m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s1", Workspace: "/w"})
	type ask struct {
		route string
		at    time.Time
	}
	var mu sync.Mutex
	var asked []ask
	held := make(chan struct{})
	f.mu.Lock()
	f.before = func(route string) {
		mu.Lock()
		asked = append(asked, ask{route, time.Now()})
		mu.Unlock()
		<-held
	}
	f.mu.Unlock()
	t.Cleanup(func() { close(held) })
	code, out, _ := send(t, http.MethodPost, base+"/api/code/machines/"+directMachine+"/sessions/s1/messages", `{"text":"one"}`)
	if code != http.StatusBadGateway || !strings.Contains(out["detail"].(string), "not answering") {
		t.Errorf("the send: %d %v", code, out)
	}
	mu.Lock()
	defer mu.Unlock()
	var read, sent time.Time
	var routes []string
	for _, a := range asked {
		routes = append(routes, a.route)
		switch a.route {
		case "GET /v1/sessions/s1/transcript":
			read = a.at
		case "GET /v1/sessions/s1":
			t.Errorf("the session was read after its transcript was not answered: %q", routes)
		case "POST /v1/sessions/s1/messages":
			sent = a.at
		}
	}
	if read.IsZero() || sent.IsZero() {
		t.Fatalf("asked: %q", routes)
	}
	// One read's wait (callWait, 700 ms here), not two.
	if d := sent.Sub(read); d > 1200*time.Millisecond {
		t.Errorf("the message went %v after the read began", d)
	}
}
