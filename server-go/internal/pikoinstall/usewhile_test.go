package pikoinstall

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// endpointReady gives m an endpoint piko can take, and counts the starts
// of what answers chats on it.
func endpointReady(m *Module) *atomic.Int32 {
	e := &StudioEndpoint{URL: "https://lab.example.org/v1", Token: "tok-studio", Models: []string{"coder"}}
	m.StudioEndpoint = func() *StudioEndpoint { return e }
	started := &atomic.Int32{}
	m.StartEndpoint = func(context.Context) error { started.Add(1); return nil }
	return started
}

// Use piko, with piko here, gives the endpoint and starts a daemon from
// this pw: it waits while an update replaces pw, and while a removal
// takes it away, where it would start piko on the pw going and leave an
// endpoint behind the removal.
func TestUseWaitsForAnUpdateAndARemoval(t *testing.T) {
	t.Run("update", func(t *testing.T) {
		m, mux, _, _ := updating(t, "v8.3.0")
		old := waitEvery
		waitEvery = 10 * time.Millisecond
		t.Cleanup(func() { waitEvery = old })
		started := endpointReady(m)
		d := &fakeDaemon{up: true, version: "v8.3.0", pid: 10, turns: 1, startAs: func() string { return "v8.5.0" }}
		m.Daemons = daemonsOf(d)
		if w := call(mux, "POST", "/api/piko/update", `{"update":true,"whenIdle":true}`, "Sec-Fetch-Site", "same-origin"); w.Code != http.StatusAccepted {
			t.Fatalf("update: %d %s", w.Code, w.Body)
		}
		if p := m.UpdateState(); p.Phase != UpdateWaiting {
			t.Fatalf("waiting: %+v", p)
		}
		w := call(mux, "POST", "/api/piko/install", `{"useEndpoint":true}`, "Sec-Fetch-Site", "same-origin")
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "updated") {
			t.Errorf("use while the update waits: %d %s", w.Code, w.Body)
		}
		call(mux, "POST", "/api/piko/update/stop", "", "Sec-Fetch-Site", "same-origin")
		deadline := time.Now().Add(5 * time.Second)
		for m.UpdateState().Phase != UpdateIdle && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		time.Sleep(50 * time.Millisecond)
		if n := started.Load(); n != 0 {
			t.Errorf("piko started on the endpoint %d times during the update", n)
		}
	})

	t.Run("removal", func(t *testing.T) {
		m, mux, d := installed(t)
		started := endpointReady(m)
		// As the removal stops piko, the person presses Use piko.
		var mid struct {
			code int
			body string
		}
		m.Daemons = func() []Daemon {
			ds := daemonsOf(d)()
			stop := ds[0].Stop
			ds[0].Stop = func(ctx context.Context) error {
				if mid.code == 0 {
					w := call(mux, "POST", "/api/piko/install", `{"useEndpoint":true}`, "Sec-Fetch-Site", "same-origin")
					mid.code, mid.body = w.Code, w.Body.String()
				}
				return stop(ctx)
			}
			return ds
		}
		if code, _, body := removeCall(mux); code != http.StatusOK {
			t.Fatalf("remove: %d %s", code, body)
		}
		if mid.code != http.StatusConflict || !strings.Contains(mid.body, "removed") {
			t.Errorf("use during the removal: %d %s", mid.code, mid.body)
		}
		wait(t, m)
		if n := started.Load(); n != 0 {
			t.Errorf("piko started on the endpoint %d times during the removal", n)
		}
		if h := m.Handed(); h != "" {
			t.Errorf("an endpoint was left behind the removal: %q", h)
		}
	})
}
