package app

import (
	"slices"
	"sync"
	"testing"
	"time"
)

// Every stop hook's first half runs before any hook waits, whatever the
// order they were registered in, and the waits run side by side: each of
// two waits says it is there and waits for the other, which only waits
// side by side can do.
func TestTheStopCutsEverythingFirstAndWaitsSideBySide(t *testing.T) {
	a := testApp(t, map[string]string{"STUDIO_NODE": "off"}, nil)
	var mu sync.Mutex
	var order []string
	note := func(s string) {
		mu.Lock()
		order = append(order, s)
		mu.Unlock()
	}
	here := map[string]chan struct{}{"first": make(chan struct{}), "second": make(chan struct{})}
	wait := func(name, other string) func() {
		return func() {
			close(here[name])
			select {
			case <-here[other]:
				note(name + " met " + other)
			case <-time.After(30 * time.Second):
				note(name + " waited alone")
			}
		}
	}
	a.OnStopWait("first", func() int { note("first cut"); return 0 }, wait("first", "second"))
	a.OnStopWait("second", func() int { note("second cut"); return 0 }, wait("second", "first"))
	a.OnStop("third", func() int { note("third cut"); return 0 })
	a.Drain("the test stops the Studio", 0)
	mu.Lock()
	defer mu.Unlock()
	if len(order) != 5 || order[0] != "first cut" || order[1] != "second cut" || order[2] != "third cut" {
		t.Fatalf("order: %v", order)
	}
	if met := []string{order[3], order[4]}; !slices.Contains(met, "first met second") || !slices.Contains(met, "second met first") {
		t.Errorf("the waits did not run side by side: %v", order)
	}
	if !a.Stopping() {
		t.Error("not stopping after the stop")
	}
}
