package remote

import (
	"testing"
	"time"
)

// A master that answered slowly lately, as the queue of a slow link grew
// beside an upload, has three times its slowest answer to answer next,
// up to a limit; one that answered quickly, or long ago, has the usual
// time.
func TestAMasterThatAnsweredSlowlyHasLongerToAnswer(t *testing.T) {
	p := New(Options{IndexBase: t.TempDir(), Getenv: func(string) string { return "" }})
	if got := p.waitFor("s", 20*time.Second); got != 20*time.Second {
		t.Fatalf("no answer yet: %v", got)
	}
	p.noteAnswer("s", 2*time.Second)
	if got := p.waitFor("s", 20*time.Second); got != 20*time.Second {
		t.Fatalf("after a quick answer: %v", got)
	}
	p.noteAnswer("s", 17*time.Second)
	p.noteAnswer("s", 9*time.Second)
	if got := p.waitFor("s", 20*time.Second); got != 51*time.Second {
		t.Fatalf("after answers of 17 s and 9 s: %v", got)
	}
	if got := p.waitFor("other", 20*time.Second); got != 20*time.Second {
		t.Fatalf("another master: %v", got)
	}
	p.noteAnswer("s", 40*time.Second)
	if got := p.waitFor("s", 20*time.Second); got != answerMost {
		t.Fatalf("after an answer of 40 s: %v", got)
	}
	p.staleMu.Lock()
	p.slow["s"] = slowAnswer{40 * time.Second, time.Now().Add(-slowKept - time.Second)}
	p.staleMu.Unlock()
	if got := p.waitFor("s", 20*time.Second); got != 20*time.Second {
		t.Fatalf("a slow answer long ago: %v", got)
	}
}
