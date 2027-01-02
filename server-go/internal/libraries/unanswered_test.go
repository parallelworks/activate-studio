package libraries

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// A library on a computer that did not answer is left out with that
// computer's name and what to check, in a clause, and never with a word
// of the search time limit; the same from the pool's own words.
func TestALibraryOnAComputerThatDidNotAnswer(t *testing.T) {
	l := Library{ID: "u-lab", Label: "Lab notes", Site: "me@labbox"}
	want := "me@labbox did not answer in 20 seconds: check that this computer can reach it, over a VPN for example"
	if got := UnansweredReason(l, 20*time.Second+300*time.Millisecond); got != want {
		t.Fatalf("UnansweredReason: %q, want %q", got, want)
	}
	got := FailureReason(l, errors.New("me@labbox did not answer in 30 seconds. Check the address, and that this machine can reach it (a VPN, for example)."))
	if got != strings.Replace(want, "20", "30", 1) {
		t.Fatalf("FailureReason: %q", got)
	}
	for _, w := range []string{"limit", "search failed", "ssh"} {
		if strings.Contains(got, w) {
			t.Fatalf("%q says %q", got, w)
		}
	}
}
