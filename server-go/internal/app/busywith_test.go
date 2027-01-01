package app

import (
	"slices"
	"testing"
)

// What an automatic update waits on is said in words, each once, in the
// order the checks were added, an answer streaming first; a check added
// without words is work under way. Terminals is 0, 0 until counted.
func TestBusyWithSaysWhatAnUpdateWaitsOn(t *testing.T) {
	a := &App{}
	transfer, terminal, other := false, false, false
	a.AddBusyAs("a transfer", func() bool { return transfer })
	a.AddBusyAs("a program running in an open terminal", func() bool { return terminal })
	a.AddBusyAs("a transfer", func() bool { return transfer })
	a.AddBusy(func() bool { return other })
	if w := a.BusyWith(); len(w) != 0 || a.Busy() {
		t.Fatalf("idle, yet waits on %q", w)
	}
	transfer, terminal, other = true, true, true
	done := a.Stream()
	want := []string{"a chat reply", "a transfer", "a program running in an open terminal", "work under way"}
	if w := a.BusyWith(); !slices.Equal(w, want) || !a.Busy() {
		t.Fatalf("waits on %q, want %q", w, want)
	}
	done()
	transfer, other = false, false
	if w := a.BusyWith(); !slices.Equal(w, []string{"a program running in an open terminal"}) {
		t.Fatalf("waits on %q", w)
	}
	if o, n, u := a.Terminals(); o != 0 || n != 0 || u != 0 {
		t.Fatalf("terminals %d, %d, %d before they are counted", o, n, u)
	}
	a.SetTerminals(func() (int, int, int) { return 2, 1, 1 })
	if o, n, u := a.Terminals(); o != 2 || n != 1 || u != 1 {
		t.Fatalf("terminals %d, %d, %d", o, n, u)
	}
}
