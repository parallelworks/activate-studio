//go:build !windows

package chat

import (
	"net/http"
	"strings"
	"sync"
	"testing"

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
	var mu sync.Mutex
	var asked []string
	held := make(chan struct{})
	f.mu.Lock()
	f.before = func(route string) {
		mu.Lock()
		asked = append(asked, route)
		mu.Unlock()
		<-held
	}
	f.mu.Unlock()
	t.Cleanup(func() { close(held) })
	code, out, _ := send(t, http.MethodPost, base+"/api/code/machines/"+directMachine+"/sessions/s1/messages", `{"text":"one"}`)
	if detail, _ := out["detail"].(string); code != http.StatusBadGateway || !strings.Contains(detail, "not answering") {
		t.Errorf("the send: %d %v", code, out)
	}
	mu.Lock()
	defer mu.Unlock()
	var read, sent bool
	var routes []string
	for _, route := range asked {
		routes = append(routes, route)
		switch route {
		case "GET /v1/sessions/s1/transcript":
			read = true
		case "GET /v1/sessions/s1":
			t.Errorf("the session was read after its transcript was not answered: %q", routes)
		case "POST /v1/sessions/s1/messages":
			sent = true
		}
	}
	if !read || !sent {
		t.Fatalf("asked: %q", routes)
	}
}
