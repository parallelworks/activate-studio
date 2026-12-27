//go:build !windows

package chat

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// pathsOf is what f was asked so far.
func pathsOf(f *fakePW) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.paths...)
}

// A Studio of one signed in to ACTIVATE, with its own endpoint, whose
// account's daemon takes each request and answers none (as SIGSTOP leaves
// it): the first read that finds that out waits the daemon's time to
// answer, and is the only one. Each read the page makes by itself after
// it (the chats' sessions and names, a new chat's machines, the menu) is
// answered at once, the machine says piko is not answering and that the
// endpoint daemon answers, and a message on the endpoint goes at once.
func TestThePagesReadsDoNotWaitOnASilentAccountsDaemon(t *testing.T) {
	// A daemon's time to answer long enough to tell a wait from none.
	t.Cleanup(pwcode.TestWaits(1500*time.Millisecond, 3*time.Second))
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: labModel}
	m, base, _ := activateDownBed(t, f, e, nil)
	// A chat on ACTIVATE, in the account's daemon, and one on the endpoint.
	m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s1", Workspace: "/w"})
	ours := m.Conv.Create(nil, "")
	sendIn(t, base, ours.ID, "u1", "Hello", map[string]any{"pwcodeModel": labModel})
	thaw := freeze(t, f, "")
	defer thaw()
	start := time.Now()
	if out := get(t, base+"/api/chat/engine"); out["activateWhy"] == nil {
		t.Fatalf("down: %v", out)
	}
	if took := time.Since(start); took < time.Second {
		t.Fatalf("the first read took %v: the daemon was not found silent", took)
	}
	if !pwSites().Daemon.Silent(pwSites().Daemon.Local()) {
		t.Fatal("not kept as silent")
	}
	for _, u := range []string{"/api/code/sessions", "/api/chat/pwcode/names", "/api/chat/pwcode/start?machines=own", "/api/chat/pwcode/start", "/api/chat/engine"} {
		start := time.Now()
		out := get(t, base+u)
		if took := time.Since(start); took > 500*time.Millisecond {
			t.Errorf("%s took %v", u, took)
		}
		if strings.HasPrefix(u, "/api/chat/pwcode/start") {
			ms, _ := out["machines"].([]any)
			own, _ := ms[0].(map[string]any)
			if own["notAnswering"] != true || own["endpointAnswers"] != true {
				t.Errorf("%s: the machine %v", u, own)
			}
		}
	}
	start = time.Now()
	if sse := sendIn(t, base, ours.ID, "u2", "And then?", nil); !strings.Contains(sse, "event: pwcode") {
		t.Fatalf("the endpoint's chat:\n%s", sse)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("a message on the endpoint took %v", took)
	}
}

// With every chat of the person's on the endpoint, reading their chats'
// names, and their sessions for the notices, asks the account's daemon
// nothing: those sessions are the endpoint daemon's.
func TestWithEveryChatOnTheEndpointTheAccountsDaemonIsNotAsked(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: labModel}
	m, base, _ := activateDownBed(t, f, e, nil)
	ours := m.Conv.Create(nil, "")
	sendIn(t, base, ours.ID, "u1", "Hello", map[string]any{"pwcodeModel": labModel})
	l := m.Conv.Get(ours.ID).PWCode
	if l == nil || l.Endpoint != "lab" {
		t.Fatalf("link %+v", l)
	}
	settle(m)
	before, endpointBefore := pathsOf(f), len(pathsOf(e))
	get(t, base+"/api/chat/pwcode/names")
	r, _ := http.NewRequest(http.MethodGet, base+"/api/notices", nil)
	m.LocalSessions(r, map[string]bool{l.Session: true})
	if asked := pathsOf(e)[endpointBefore:]; !strings.Contains(strings.Join(asked, " "), "GET /v1/sessions") {
		t.Errorf("the endpoint daemon was not asked for its sessions: %q", asked)
	}
	if after := pathsOf(f); len(after) != len(before) {
		t.Errorf("the account's daemon was asked %q", after[len(before):])
	}
}
