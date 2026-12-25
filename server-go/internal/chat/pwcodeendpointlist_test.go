package chat

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
)

// listedRows is the Code page's list by session id.
func listedRows(t *testing.T, base string) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	rows, _ := get(t, base+"/api/code/sessions")["sessions"].([]any)
	for _, x := range rows {
		if o, ok := x.(map[string]any); ok {
			out[o["id"].(string)] = o
		}
	}
	return out
}

// endpointChats are two chats of one person's: s1 on the endpoint lab (the
// endpoint daemon's), s2 on the account's daemon.
func endpointChats(m *Module) {
	c1 := m.Conv.Create(nil, "")
	m.Conv.SetPWCode(c1.ID, &conversations.PWCodeLink{Session: "s1", Site: "local", Endpoint: "lab", Model: "inference-server/lab/coder"})
	c2 := m.Conv.Create(nil, "")
	m.Conv.SetPWCode(c2.ID, &conversations.PWCodeLink{Session: "s2", Site: "local"})
}

// A chat on an endpoint runs in the endpoint daemon: its session is listed
// from there, with its machine, so the page's Stop names the machine; the
// account's daemon's chats are listed as before. Stop was sent with the
// machine unfilled, and the reply ran on to its end.
func TestAnEndpointChatsSessionIsListed(t *testing.T) {
	f := &fakePW{routes: map[string]http.HandlerFunc{"GET /v1/sessions": serveAs("application/json", `[{"id":"s2","status":"idle"},{"id":"theirs"}]`)}}
	e := &fakePW{model: "inference-server/lab/coder", routes: map[string]http.HandlerFunc{"GET /v1/sessions": serveAs("application/json", `[{"id":"s1","status":"running"},{"id":"other"}]`)}}
	m, base := endpointModule(t, f, e)
	endpointChats(m)

	rows := listedRows(t, base)
	if s1 := rows["s1"]; s1 == nil || s1["machineId"] != "studio" || s1["status"] != "running" {
		t.Errorf("the endpoint chat's session: %v (all %v)", s1, rows)
	}
	if s2 := rows["s2"]; s2 == nil || s2["machineId"] != "studio" {
		t.Errorf("the account's chat's session: %v", s2)
	}
	if rows["other"] != nil || rows["theirs"] != nil || len(rows) != 2 {
		t.Errorf("a session no chat holds is listed: %v", rows)
	}

	// The page's Stop, with the machine the list gives, reaches the
	// endpoint daemon.
	stopped := 0
	e.mu.Lock()
	e.routes["POST /v1/sessions/s1/stop"] = func(w http.ResponseWriter, r *http.Request) {
		stopped++
		serveAs("application/json", `{"id":"s1","status":"idle"}`)(w, r)
	}
	e.mu.Unlock()
	if code, out, _ := send(t, http.MethodPost, base+"/api/code/machines/studio/sessions/s1/stop", `{}`); code != 200 || stopped != 1 {
		t.Errorf("stop: %d %v, the endpoint daemon stopped %d", code, out, stopped)
	}
	if _, paths := f.took(); slices.Contains(paths, "POST /v1/sessions/s1/stop") {
		t.Errorf("the account's daemon was sent the stop: %v", paths)
	}

	// The notices read the same: a chat on an endpoint waiting on an
	// approval raises its notice and its mark from its own row.
	got := m.LocalSessions(httptest.NewRequest("GET", "/", nil), map[string]bool{"s1": true, "s2": true})
	if got["s1"] == nil || jsonv.Path(got["s1"], "machineId") != "studio" {
		t.Errorf("notices: %v", got)
	}
}

// Reading the list never starts the endpoint daemon, and one that is off
// or stalls neither empties the rest of the list nor holds it up for
// longer than its wait; once it answers again its session is listed.
func TestTheListGoesOnWithoutTheEndpointDaemon(t *testing.T) {
	f := &fakePW{routes: map[string]http.HandlerFunc{"GET /v1/sessions": serveAs("application/json", `[{"id":"s2","status":"idle"}]`)}}
	release := make(chan struct{})
	stall := make(chan bool, 1)
	stall <- false
	e := &fakePW{model: "inference-server/lab/coder", routes: map[string]http.HandlerFunc{"GET /v1/sessions": serveAs("application/json", `[{"id":"s1","status":"idle"}]`)}}
	e.before = func(route string) {
		if route != "GET /v1/sessions" {
			return
		}
		s := <-stall
		stall <- s
		if s {
			<-release
		}
	}
	t.Cleanup(func() { close(release) })
	m, base := endpointModule(t, f, e)
	endpointChats(m)

	// Off: no socket. The list has the account's chat, and nothing was
	// started (its state folder is made by a start).
	live := pwcodetest.Socket(t, e)
	off := filepath.Join(t.TempDir(), "off.sock")
	pwSites().Daemon.TestEndpointSocket(off)
	state := filepath.Join(m.A.Cfg.IndexBase, "piko", "endpoint")
	rows := listedRows(t, base)
	if rows["s2"] == nil || rows["s1"] != nil {
		t.Errorf("off: %v", rows)
	}
	if _, err := os.Stat(state); err == nil {
		t.Errorf("the list started the endpoint daemon: %s was made", state)
	}

	// Stalled: the list answers within the endpoint's wait, with the rest.
	pwSites().Daemon.TestEndpointSocket(live)
	<-stall
	stall <- true
	at := time.Now()
	rows = listedRows(t, base)
	if took := time.Since(at); took > 4*time.Second {
		t.Errorf("a stalled endpoint daemon held the list up %v", took)
	}
	if rows["s2"] == nil || rows["s1"] != nil {
		t.Errorf("stalled: %v", rows)
	}

	// Answering again: listed.
	<-stall
	stall <- false
	if rows = listedRows(t, base); rows["s1"] == nil || rows["s1"]["machineId"] != "studio" || rows["s2"] == nil {
		t.Errorf("back: %v", rows)
	}
}

// The endpoint daemon's rows keep its order: the list does not change from
// one read to the next with nothing changed.
func TestEndpointRowsKeepTheDaemonsOrder(t *testing.T) {
	f := &fakePW{routes: map[string]http.HandlerFunc{"GET /v1/sessions": serveAs("application/json", `[]`)}}
	e := &fakePW{model: "inference-server/lab/coder", routes: map[string]http.HandlerFunc{"GET /v1/sessions": serveAs("application/json", `[{"id":"e3"},{"id":"e1"},{"id":"e4"},{"id":"e2"},{"id":"e5"}]`)}}
	m, base := endpointModule(t, f, e)
	for _, id := range []string{"e1", "e2", "e3", "e4", "e5"} {
		c := m.Conv.Create(nil, "")
		m.Conv.SetPWCode(c.ID, &conversations.PWCodeLink{Session: id, Site: "local", Endpoint: "lab", Model: "inference-server/lab/coder"})
	}
	for i := range 10 {
		rows, _ := get(t, base+"/api/code/sessions")["sessions"].([]any)
		var ids []string
		for _, x := range rows {
			ids = append(ids, x.(map[string]any)["id"].(string))
		}
		if !slices.Equal(ids, []string{"e3", "e1", "e4", "e2", "e5"}) {
			t.Fatalf("read %d: %v", i, ids)
		}
	}
}
