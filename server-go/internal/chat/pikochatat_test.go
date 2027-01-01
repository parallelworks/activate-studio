package chat

import (
	"net/http/httptest"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// Where a chat's piko runs, for the terminal: this computer, a cluster the
// Studio drives over pw ssh by its site, or a relayed chat or a host over
// plain ssh, named only. A session no chat has is not known.
func TestPikoChatAtSaysWhereAChatRuns(t *testing.T) {
	m, _ := pwModule(t, &fakePW{script: helloTurn}, nil)
	link := func(l conversations.PWCodeLink) { m.Conv.CreateWith(nil, "", nil, &l) }
	link(conversations.PWCodeLink{Site: "local", Session: "here1"})
	link(conversations.PWCodeLink{Site: "cluster-a", Session: "there1"})
	link(conversations.PWCodeLink{Site: "pw://ada/shared-hpc", Session: "there2"})
	link(conversations.PWCodeLink{Site: "ssh://ada@lab", Session: "ssh1"})
	link(conversations.PWCodeLink{Site: "relay:m1", Relay: true, Machine: "m1", MachineName: "gpu-box", Session: "relayed1"})
	r := httptest.NewRequest("GET", "/api/terminal/ready", nil)
	for id, want := range map[string]app.PikoPlace{
		"here1":    {Known: true},
		"there1":   {Known: true, Name: "cluster-a", Resource: "cluster-a"},
		"there2":   {Known: true, Name: "shared-hpc", Resource: "pw://ada/shared-hpc"},
		"ssh1":     {Known: true, Name: "ada@lab"},
		"relayed1": {Known: true, Name: "gpu-box"},
		"none1":    {},
	} {
		if got := m.pikoChatAt(r, id); got != want {
			t.Errorf("%s: %+v, want %+v", id, got, want)
		}
	}
	if m.A.Providers.PikoChatAt == nil {
		t.Error("the terminal is not told")
	}
}
