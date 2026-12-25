package server

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"

	"os"
)

// twoPeopleRoutes are the reads of the shared library that keep what they
// read: search, label counts, a folder's counts, the tree, the library's
// counts and folder sizes.
var twoPeopleRoutes = []string{
	"/api/search?q=" + secretWord, "/api/search?q=" + openWord, "/api/search?q=zq", "/api/search?q=" + secretWord + "&library=all",
	"/api/tags", "/api/kb/details?path=&count=1", "/api/kb/details?path=open&count=1", "/api/kb/details?path=nolist&count=1",
	"/api/kb/tree", "/api/kb/tree?path=nolist", "/api/kb/stats", "/api/kb/topology", "/api/kb/topology?path=nolist",
}

// twoPeopleTimes are the parts of an answer that change from one asking
// to the next whoever asks: times, durations and file times.
var twoPeopleTimes = regexp.MustCompile(`"(elapsedMs|ms|at|mtime|modified|builtAt|startedAt|finishedAt|took|tookMs|time|date|ctime|atime|lastIndexed|indexedAt)":("[^"]*"|-?[0-9.e+]+)`)

// Two people read the shared library one after the other, through every
// route above, again and again, and then both at once: each answer is the one that person gets
// with no one else having asked. nob runs as nobody and may not open
// nolist; boss runs as the Studio's account and may.
func TestTwoPeopleEachGetTheirOwnThroughEveryCache(t *testing.T) {
	label := func(b *twoAccountBed) {
		labelAsTheStudio(b.t, b.a, b.kbRoot, b.gufiIndex, map[string][]string{
			"nolist/secret.md": {"zqsecretlabel"}, "open/alpha.md": {"zqopenlabel"},
		}, map[string]os.FileMode{"nolist": 0o700})
	}
	norm := func(b *twoAccountBed, s string) string {
		s = strings.ReplaceAll(s, b.kbRoot, "KB")
		return twoPeopleTimes.ReplaceAllString(s, `"$1":#`)
	}
	alone := map[string]map[string]string{}
	for _, who := range []string{"nob", "boss"} {
		b := newTwoAccountBed(t, false)
		label(b)
		alone[who] = map[string]string{}
		for _, u := range twoPeopleRoutes {
			code, out := b.get(who, u)
			alone[who][u] = fmt.Sprintf("%d %s", code, norm(b, out))
		}
	}
	// What the two are told differs where nolist is concerned: else the
	// test would not tell one's answer from the other's.
	differ := 0
	for _, u := range twoPeopleRoutes {
		if alone["nob"][u] != alone["boss"][u] {
			differ++
		}
	}
	if differ < 8 {
		t.Fatalf("only %d of %d routes answer the two differently", differ, len(twoPeopleRoutes))
	}
	b := newTwoAccountBed(t, false)
	label(b)
	for round := 0; round < 3; round++ {
		for _, u := range twoPeopleRoutes {
			for _, who := range []string{"nob", "boss", "nob", "boss"}[round%2:][:3] {
				code, out := b.get(who, u)
				if got := fmt.Sprintf("%d %s", code, norm(b, out)); got != alone[who][u] {
					t.Errorf("round %d, %s %s:\n got  %.400s\n alone %.400s", round, who, u, got, alone[who][u])
				}
			}
		}
	}
	// And at once: a search of one never joins the other's walk.
	var wg sync.WaitGroup
	var mu sync.Mutex
	for i := 0; i < 6; i++ {
		for _, who := range []string{"nob", "boss"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for _, u := range twoPeopleRoutes[:4] {
					code, out := b.get(who, u)
					if got := fmt.Sprintf("%d %s", code, norm(b, out)); got != alone[who][u] {
						mu.Lock()
						t.Errorf("at once, %s %s:\n got  %.400s\n alone %.400s", who, u, got, alone[who][u])
						mu.Unlock()
					}
				}
			}()
		}
	}
	wg.Wait()
	if strings.Contains(alone["nob"]["/api/tags"], "zqsecretlabel") || !strings.Contains(alone["boss"]["/api/tags"], "zqsecretlabel") {
		t.Errorf("labels: nob %.200s; boss %.200s", alone["nob"]["/api/tags"], alone["boss"]["/api/tags"])
	}
}
