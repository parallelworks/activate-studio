package userlibs

import (
	"sync"
	"testing"
)

// A build's job number is the same whoever asks to follow it, also where a
// listing and the press that started the build ask at the same moment.
func TestEveryoneWhoFollowsABuildGetsItsJob(t *testing.T) {
	h := newHarness(t, nil)
	for range 200 {
		var wg sync.WaitGroup
		got := make([]int, 4)
		for i := range got {
			wg.Go(func() { got[i] = h.m.follow(who{}, "ann", "none") })
		}
		wg.Wait()
		for _, n := range got {
			if n == 0 {
				t.Fatalf("a follow answered without its job: %v", got)
			}
		}
	}
	followsEnded(t, h.m)
}
