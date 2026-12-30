package userlibs

import (
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// Libraries on one host added as host, user@host and an ssh config alias
// are on one machine, named on the first listing as ssh -G resolves each
// (me@host-a.example.org), the name the library list gives them as their
// site. Another account on the host is another machine. Each is shown by
// its host as it was added, with its port.
func TestListingNamesOneMachine(t *testing.T) {
	h := newHarness(t, nil)
	// listDefs asks every machine at once.
	var asked atomic.Int32
	h.m.Pool = remote.New(remote.Options{IndexBase: h.m.IndexBase, Getenv: func(k string) string { return h.env[k] },
		SSHLocal: func(args []string, _ time.Duration) remote.LocalResult {
			asked.Add(1)
			user := "me"
			switch args[len(args)-1] {
			case "other@host-a.example.org":
				user = "other"
			case "host-b":
				return remote.LocalResult{Code: 255}
			}
			return remote.LocalResult{Stdout: "user " + user + "\nhostname host-a.example.org\nport 22\n"}
		},
		Spawn: h.spawn})
	t.Cleanup(h.m.Pool.Close)
	for _, x := range [][2]string{{"u-a1", "host-a.example.org"}, {"u-a2", "me@host-a.example.org"}, {"u-a3", "ha"}, {"u-a4", "ha"}, {"u-o1", "other@host-a.example.org"}, {"u-b1", "host-b"}} {
		dest, root := x[1], "/search/"+x[0]
		var port *int
		if x[0] == "u-a4" {
			port = ptr(2222)
		}
		if err := h.m.appendDef("single", libraries.UserDef{ID: x[0], Label: x[0], Transport: "ssh", Site: dest, Destination: &dest, Port: port, IndexRoot: &root, State: "ready"}); err != nil {
			t.Fatal(err)
		}
	}
	got := map[string][3]any{}
	for _, l := range h.do(http.MethodGet, "/api/user-libraries", nil).Body["libraries"].([]any) {
		m := l.(map[string]any)
		got[m["id"].(string)] = [3]any{m["site"], m["machine"], m["shown"]}
	}
	eq(t, got, map[string][3]any{
		"u-a1": {"host-a.example.org", "me@host-a.example.org", "host-a.example.org"},
		"u-a2": {"me@host-a.example.org", "me@host-a.example.org", "me@host-a.example.org"},
		"u-a3": {"ha", "me@host-a.example.org", "ha"},
		"u-a4": {"ha", "me@host-a.example.org", "ha:2222"},
		"u-o1": {"other@host-a.example.org", "other@host-a.example.org", "other@host-a.example.org"},
		// ssh cannot say: the host as typed.
		"u-b1": {"host-b", "host-b", "host-b"},
	}, "site, machine and shown")
	// ssh -G once per site, kept for the next listing.
	n := asked.Load()
	h.do(http.MethodGet, "/api/user-libraries", nil)
	eq(t, asked.Load(), n, "ssh -G asked again")
}
