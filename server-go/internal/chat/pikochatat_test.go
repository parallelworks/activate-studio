package chat

import (
	"net/http/httptest"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// Where a chat's piko runs, for the terminal: this computer, a cluster the
// Studio reaches, or a machine through the platform's relay; a session no
// chat has is not known.
func TestPikoChatAtSaysWhereAChatRuns(t *testing.T) {
	m, _ := pwModule(t, &fakePW{script: helloTurn}, nil)
	m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "here1"})
	m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "cluster-a", Session: "there1"})
	m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "relay:m1", Relay: true, MachineName: "lab-box", Session: "relayed1"})
	r := httptest.NewRequest("GET", "/api/terminal/ready", nil)
	for id, want := range map[string]struct {
		where string
		known bool
	}{"here1": {"", true}, "there1": {"cluster-a", true}, "relayed1": {"lab-box", true}, "none1": {"", false}} {
		if where, known := m.pikoChatAt(r, id); where != want.where || known != want.known {
			t.Errorf("%s: %q %v", id, where, known)
		}
	}
	if m.A.Providers.PikoChatAt == nil {
		t.Error("the terminal is not told")
	}
}
