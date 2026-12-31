package main

import (
	"context"
	"sync"
	"testing"
	"time"
)

// A person's close of the window on Linux asks the page first (closeask.go):
// the page closes it at once where nothing is in use, asks where a program
// runs in a terminal and waits for the person however long that takes, and
// a page that does not answer, a second close, and the shell's own quit
// close the window without waiting.

// closeBed is an App on the Studio's page whose page answers each close as
// told.
func closeBed(t *testing.T, ready bool, page func(c *closeAsk)) (*App, func() int) {
	t.Helper()
	old, again := closeHeard, closeAgainAfter
	closeHeard, closeAgainAfter = 300*time.Millisecond, 100*time.Millisecond
	t.Cleanup(func() { closeHeard, closeAgainAfter = old, again })
	a := &App{}
	if ready {
		a.state = ShellState{Phase: "ready"}
	}
	var mu sync.Mutex
	told := 0
	a.ranJS = func(js string) {
		if js != closeEvent {
			t.Errorf("ran %q", js)
		}
		mu.Lock()
		told++
		mu.Unlock()
		if page != nil {
			go page(&a.closing)
		}
	}
	return a, func() int { mu.Lock(); defer mu.Unlock(); return told }
}

// closes runs a close and says whether the window closes, and how long the
// answer took.
func closes(a *App) (bool, time.Duration) {
	start := time.Now()
	keep := a.askBeforeClose(context.Background())
	return !keep, time.Since(start)
}

func TestACloseWithNothingInUseClosesAtOnce(t *testing.T) {
	a, told := closeBed(t, true, func(c *closeAsk) { c.answer(closeNow) })
	if ok, took := closes(a); !ok || took > 200*time.Millisecond {
		t.Fatalf("closes %v after %v", ok, took)
	}
	if told() != 1 {
		t.Fatalf("the page was told %d times", told())
	}
}

func TestACloseWaitsForThePersonTheQuestionAsks(t *testing.T) {
	for _, tc := range []struct {
		says  string
		close bool
	}{{closeStay, false}, {closeNow, true}} {
		a, _ := closeBed(t, true, func(c *closeAsk) {
			c.answer(closeAsking)
			// Longer than a page that does not answer gets.
			time.Sleep(2 * closeHeard)
			c.answer(tc.says)
		})
		ok, took := closes(a)
		if ok != tc.close || took < 2*closeHeard {
			t.Fatalf("%s: closes %v after %v", tc.says, ok, took)
		}
	}
}

func TestACloseThePageDoesNotAnswerCloses(t *testing.T) {
	a, told := closeBed(t, true, nil)
	ok, took := closes(a)
	if !ok || took < closeHeard || took > closeHeard+time.Second {
		t.Fatalf("closes %v after %v", ok, took)
	}
	if told() != 1 {
		t.Fatalf("the page was told %d times", told())
	}
}

func TestTheStartPageIsNotAsked(t *testing.T) {
	a, told := closeBed(t, false, nil)
	if ok, took := closes(a); !ok || took > 100*time.Millisecond || told() != 0 {
		t.Fatalf("closes %v after %v, told %d", ok, took, told())
	}
}

func TestASecondCloseWhileThePageAsksCloses(t *testing.T) {
	asked := make(chan struct{})
	a, _ := closeBed(t, true, func(c *closeAsk) { c.answer(closeAsking); close(asked) })
	first := make(chan bool)
	go func() { ok, _ := closes(a); first <- ok }()
	<-asked
	time.Sleep(2 * closeAgainAfter)
	if ok, took := closes(a); !ok || took > 100*time.Millisecond {
		t.Fatalf("the second close: closes %v after %v", ok, took)
	}
	// The first stops waiting without closing the window a second time.
	select {
	case ok := <-first:
		if ok {
			t.Fatal("the first close closed too")
		}
	case <-time.After(time.Second):
		t.Fatal("the first close still waits")
	}
}

func TestADoubleClickOnCloseIsOneClose(t *testing.T) {
	asked := make(chan struct{})
	a, told := closeBed(t, true, func(c *closeAsk) { c.answer(closeAsking); close(asked) })
	first := make(chan bool)
	go func() { ok, _ := closes(a); first <- ok }()
	<-asked
	if ok, _ := closes(a); ok {
		t.Fatal("the second press closed the window")
	}
	// The question stays, and its answer decides.
	a.closing.answer(closeNow)
	if ok := <-first; !ok {
		t.Fatal("the answer did not close the window")
	}
	if told() != 1 {
		t.Fatalf("the page was told %d times", told())
	}
}

func TestTheShellsOwnQuitDoesNotAsk(t *testing.T) {
	// A log out's TERM while the page asks: the waiting close lets the
	// shell's quit close the window.
	asked := make(chan struct{})
	a, told := closeBed(t, true, func(c *closeAsk) { c.answer(closeAsking); close(asked) })
	first := make(chan bool)
	go func() { ok, _ := closes(a); first <- ok }()
	<-asked
	a.closing.leave()
	if ok := <-first; ok {
		t.Fatal("the waiting close closed the window itself")
	}
	// The quit's own close does not ask.
	if ok, took := closes(a); !ok || took > 100*time.Millisecond || told() != 1 {
		t.Fatalf("the quit: closes %v after %v, told %d", ok, took, told())
	}
}

func TestAnAnswerWithNoCloseWaitingIsIgnored(t *testing.T) {
	a, _ := closeBed(t, true, func(c *closeAsk) { c.answer(closeNow) })
	b := &Bridge{app: a}
	if ok, err := b.WindowClose(closeStay); !ok || err != nil {
		t.Fatalf("answered %v %v", ok, err)
	}
	// The stale "stay" does not keep the next close from closing.
	if ok, _ := closes(a); !ok {
		t.Fatal("kept open")
	}
}
