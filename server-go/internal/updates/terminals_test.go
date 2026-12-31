package updates

import (
	"strings"
	"sync"
	"testing"
	"time"
)

// An automatic install that waits says what for: a program running in an
// open terminal keeps it waiting, the status names it, and once that ends
// the update installs.
func TestAnAutoInstallSaysWhatItWaitsFor(t *testing.T) {
	fx := newFixture(t, "macos", "v1.139", nodeLayout)
	fx.setPolicy(map[string]any{"check": true, "install": "auto", "channel": "stable"})
	var mu sync.Mutex
	waits := []string{"a program running in an open terminal"}
	fx.u.o.BusyWith = func() []string { mu.Lock(); defer mu.Unlock(); return waits }
	fx.feed.set(fx.rel("v1.140", nodeLayout, relOpts{}))
	fx.u.Check()
	end := time.Now().Add(10 * time.Second)
	for {
		if st := fx.u.Status(); len(st.WaitingFor) > 0 {
			if st.WaitingFor[0] != "a program running in an open terminal" {
				t.Fatalf("waiting for %q", st.WaitingFor)
			}
			break
		}
		if time.Now().After(end) {
			t.Fatal("the status never said what the install waits for")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if code, body := call(fx, "GET", "/api/updates", nil); code != 200 || !strings.Contains(body, `"waitingFor":["a program running in an open terminal"]`) {
		t.Fatalf("GET /api/updates: %d %s", code, body)
	}
	time.Sleep(150 * time.Millisecond)
	if v := fx.versionIn(fx.app); v != "v1.139" {
		t.Fatal("installed while a terminal was in use")
	}
	mu.Lock()
	waits = nil
	mu.Unlock()
	for time.Now().Before(end) && fx.versionIn(fx.app) != "v1.140" {
		time.Sleep(20 * time.Millisecond)
	}
	if v := fx.versionIn(fx.app); v != "v1.140" {
		t.Fatalf("not installed once the terminal was free: %s", v)
	}
	if st := fx.u.Status(); len(st.WaitingFor) > 0 {
		t.Fatalf("still says it waits for %q", st.WaitingFor)
	}
}

// The open terminals are counted for someone who may update the Studio
// only: anyone else is refused, and the update status they read holds
// nothing of what an install waits for.
func TestOnlyWhoMayUpdateCountsTerminals(t *testing.T) {
	fx := deployed(t, "v1.188")
	fx.inLoop("")
	fx.administeredBy("alice")
	fx.setenv("PW_USER", "alice")
	fx.u.o.Terminals = func() (int, int, int) { return 3, 2, 1 }
	if code, body := callAs(fx, alice, "GET", "/api/updates/terminals"); code != 200 || strings.TrimSpace(body) != `{"inUse":2,"open":3,"unseen":1}` {
		t.Fatalf("alice: %d %s", code, body)
	}
	fx.u.mu.Lock()
	fx.u.idleStop = make(chan struct{})
	fx.u.waitingFor = []string{"a program running in an open terminal"}
	fx.u.mu.Unlock()
	t.Cleanup(func() { fx.u.mu.Lock(); fx.u.stopIdleWait(); fx.u.mu.Unlock() })
	for _, who := range []struct {
		name string
		code int
	}{{"bob", 403}, {"nobody", 403}} {
		user := bob
		if who.name == "nobody" {
			user = nil
		}
		code, body := callAs(fx, user, "GET", "/api/updates/terminals")
		if code != who.code || strings.Contains(body, "open") || strings.Contains(body, "inUse") {
			t.Fatalf("%s: %d %s", who.name, code, body)
		}
		if _, body := callAs(fx, user, "GET", "/api/updates"); strings.Contains(body, "waitingFor") || strings.Contains(body, "terminal") {
			t.Fatalf("%s reads what an install waits for: %s", who.name, body)
		}
	}
	if _, body := callAs(fx, alice, "GET", "/api/updates"); !strings.Contains(body, `"waitingFor":["a program running in an open terminal"]`) {
		t.Fatalf("alice is not told what the install waits for: %s", body)
	}
	// Without sign-in the Studio is one person's, who may update it.
	fx.u.o.AuthEnabled = false
	if code, body := callAs(fx, nil, "GET", "/api/updates/terminals"); code != 200 || !strings.Contains(body, `"open":3`) {
		t.Fatalf("without sign-in: %d %s", code, body)
	}
}
