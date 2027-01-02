package userlibs

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// Where people sign in, a computer's threads are shown to everyone with a
// library on it and changed by administrators only; two people's own
// "gpu" are two computers, and a count for one is not the other's.
func TestAComputersThreadsOnTheCard(t *testing.T) {
	h := newHarness(t, nil)
	h.auth = true
	keys := map[string]string{"ada": "key-ada", "bob": "key-bob"}
	h.m.OwnerKey = func(owner, _ string) (string, bool) { return keys[owner], true }
	who := map[string]string{"key-ada": "ada", "key-bob": "bob"}
	h.m.Pool = remote.New(remote.Options{IndexBase: filepath.Join(h.dir, "ix"), Getenv: func(string) string { return "" },
		SSHLocal: func([]string, time.Duration) remote.LocalResult { return remote.LocalResult{Code: 255} },
		Whoami: func(_ context.Context, key string) (string, bool, error) {
			name, ok := who[key]
			return name, ok, nil
		}})
	t.Cleanup(h.m.Pool.Close)
	h.m.Admin = func(r *http.Request) (bool, string) {
		u := auth.UserFromContext(r.Context())
		return u != nil && u.ID == "ada", "administrators only"
	}
	gpu := func() []libraries.UserDef {
		return []libraries.UserDef{{ID: "u-gpu", Label: "GPU", Site: "gpu", State: "ready"}}
	}
	h.m.Users.Save("ada", gpu())
	h.m.Users.Save("bob", gpu())
	ada, bob := &auth.User{ID: "ada", Username: "ada"}, &auth.User{ID: "bob", Username: "bob"}
	url := "/api/user-libraries/u-gpu/threads"

	h.user = bob
	a := h.do(http.MethodGet, url, nil)
	eq(t, []any{a.Status, a.Body["from"], a.Body["mayChange"]}, []any{200, remote.FromNotRead, false}, "bob reads")
	eq(t, h.do(http.MethodPut, url, map[string]any{"threads": 12}).Status, 403, "bob changes")

	h.user = ada
	for _, bad := range []any{0, 257, 2.5, "many", true} {
		eq(t, h.do(http.MethodPut, url, map[string]any{"threads": bad}).Status, 400, "a count out of range")
	}
	a = h.do(http.MethodPut, url, map[string]any{"threads": "12"})
	eq(t, []any{a.Status, a.Body["threads"], a.Body["from"], a.Body["mayChange"]}, []any{200, float64(12), remote.FromComputer, true}, "ada sets 12")
	if n := h.m.Pool.Threads(context.Background(), "gpu", "key-ada"); n != 12 {
		t.Errorf("ada's next query: %d threads", n)
	}

	// Bob's "gpu" is his own computer.
	h.user = bob
	eq(t, h.do(http.MethodGet, url, nil).Body["from"], remote.FromNotRead, "bob's own gpu")

	h.user = ada
	a = h.do(http.MethodPut, url, map[string]any{"threads": ""})
	eq(t, []any{a.Status, a.Body["from"]}, []any{200, remote.FromNotRead}, "taken back")
	eq(t, h.do(http.MethodGet, "/api/user-libraries/u-nope/threads", nil).Status, 404, "no such library")
}
