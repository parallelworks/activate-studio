package app

import (
	"sync"
	"testing"
	"time"
)

// Every stop hook's first half runs before any hook waits, whatever the
// order they were registered in, and the waits run side by side: two waits
// of 300 ms take about 300 ms, not 600.
func TestTheStopCutsEverythingFirstAndWaitsSideBySide(t *testing.T) {
	a := testApp(t, map[string]string{"STUDIO_NODE": "off"}, nil)
	var mu sync.Mutex
	var order []string
	note := func(s string) {
		mu.Lock()
		order = append(order, s)
		mu.Unlock()
	}
	wait := func(name string) func() {
		return func() {
			time.Sleep(300 * time.Millisecond)
			note(name + " waited")
		}
	}
	a.OnStopWait("first", func() int { note("first cut"); return 0 }, wait("first"))
	a.OnStopWait("second", func() int { note("second cut"); return 0 }, wait("second"))
	a.OnStop("third", func() int { note("third cut"); return 0 })
	t0 := time.Now()
	a.Drain("the test stops the Studio", 0)
	d := time.Since(t0)
	if len(order) != 5 || order[0] != "first cut" || order[1] != "second cut" || order[2] != "third cut" {
		t.Errorf("order: %v", order)
	}
	if d < 300*time.Millisecond || d > 550*time.Millisecond {
		t.Errorf("the stop took %v, want about 300 ms", d)
	}
	if !a.Stopping() {
		t.Error("not stopping after the stop")
	}
}
