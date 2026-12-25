package search

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// granted reports whether take returns within a short while.
func granted(t *testing.T, p *personPlaces, site, who string) (func(), bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	rel, err := p.take(ctx, site, who)
	return rel, err == nil
}

// People's gufi_query on one system share a fixed number of places: a
// person holds one at a time, the rest wait in turn, and each system has
// its own.
func TestPersonPlacesAreSharedInTurn(t *testing.T) {
	p := newPersonPlaces(2)
	relA, ok := granted(t, p, "s", "ada")
	if !ok {
		t.Fatal("the first place")
	}
	if _, ok := granted(t, p, "s", "ada"); ok {
		t.Fatal("one person holds two places while others could wait")
	}
	relB, ok := granted(t, p, "s", "bo")
	if !ok {
		t.Fatal("a second person, a place free")
	}
	if _, ok := granted(t, p, "s", "cy"); ok {
		t.Fatal("a third person past the limit")
	}
	if rel, ok := granted(t, p, "t", "cy"); !ok {
		t.Fatal("another system is held up by this one")
	} else {
		rel()
	}
	// Waiters given up on leave no place held: both above timed out.
	if n := p.inUse("s"); n != 2 {
		t.Fatalf("%d places in use, want 2", n)
	}
	// First come, first served: cy waits first, then dee; a freed place
	// goes to cy.
	got := make(chan string, 2)
	for _, who := range []string{"cy", "dee"} {
		go func(who string) {
			rel, err := p.take(context.Background(), "s", who)
			if err == nil {
				got <- who
				time.Sleep(50 * time.Millisecond)
				rel()
			}
		}(who)
		time.Sleep(20 * time.Millisecond)
	}
	relA()
	if w := <-got; w != "cy" {
		t.Fatalf("the freed place went to %s, who came later", w)
	}
	relB()
	if w := <-got; w != "dee" {
		t.Fatalf("then %s", w)
	}
	relA() // a second release does nothing
	time.Sleep(100 * time.Millisecond)
	if n := p.inUse("s"); n != 0 {
		t.Fatalf("%d places left in use", n)
	}
}

// Fifty people searching over and over: never more than the limit at once,
// never one person twice, and everyone is served.
func TestPersonPlacesUnderFiftyPeople(t *testing.T) {
	p := newPersonPlaces(6)
	var now, most atomic.Int32
	var mu sync.Mutex
	held := map[string]int{}
	served := map[string]int{}
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		who := string(rune('A'+i/26)) + string(rune('a'+i%26))
		for j := 0; j < 3; j++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for k := 0; k < 4; k++ {
					rel, err := p.take(context.Background(), "s", who)
					if err != nil {
						t.Error(err)
						return
					}
					n := now.Add(1)
					for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
					}
					mu.Lock()
					held[who]++
					if held[who] > 1 {
						t.Errorf("%s holds %d places", who, held[who])
					}
					served[who]++
					mu.Unlock()
					time.Sleep(time.Millisecond)
					mu.Lock()
					held[who]--
					mu.Unlock()
					now.Add(-1)
					rel()
				}
			}()
		}
	}
	wg.Wait()
	if m := most.Load(); m > 6 {
		t.Errorf("%d at once, over the limit of 6", m)
	}
	if len(served) != 50 {
		t.Errorf("%d of 50 people served", len(served))
	}
	for who, n := range served {
		if n != 12 {
			t.Errorf("%s served %d times, want 12", who, n)
		}
	}
	if n := p.inUse("s"); n != 0 {
		t.Errorf("%d places left in use", n)
	}
}

// Label walks have three places of their own on each system and take none
// of the six searches share; one person holds one of each at most.
func TestLabelWalksHavePlacesOfTheirOwn(t *testing.T) {
	p := newPersonPlaces(6)
	ctx := context.Background()
	for i := range 6 {
		if _, err := p.take(ctx, "s", "p"+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	granted := func(who string) bool {
		c, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		defer cancel()
		_, err := p.take(c, "s", who)
		return err == nil
	}
	for i := range 3 {
		if !granted("w" + strconv.Itoa(i) + labelKind) {
			t.Fatalf("label walk %d waited while six searches ran", i)
		}
	}
	if granted("w3" + labelKind) {
		t.Error("a fourth label walk ran at once")
	}
	if granted("w0" + labelKind) {
		t.Error("one person held two label walks")
	}
	if p.inUse("s") != 6 {
		t.Errorf("searches hold %d places", p.inUse("s"))
	}
}
