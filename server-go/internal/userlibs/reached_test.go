package userlibs

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// refusedText is what a search that could not sign in at box says.
func refusedText(box string) string { return box + " refused the sign-in over ssh (Permission denied)" }

// becomes waits until known says want of the person h acts as.
func becomes(t *testing.T, h *harness, when, want string) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); knownIDs(h) != want; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%s: %s, not %s", when, knownIDs(h), want)
		}
	}
}

// Whatever a person did that got through to a computer says it of all their
// libraries there, with one try: what the last searches were told, and what
// the last look at the cards was. A cause of a library's own stays, and an
// index gone meanwhile is found by the one look that follows.
func TestAComputerReachedAgainIsSoForEveryLibraryThere(t *testing.T) {
	ids := []string{"u-a", "u-b", "u-c", "u-d", "u-e", "u-own"}
	for _, by := range []string{"a search over the session", "a copy's update, a call run once"} {
		t.Run(by, func(t *testing.T) {
			forgetThere(t)
			h, tries, asks, _ := thereHarness(t, "me@lab-box", ids...)
			reg := withRegistry(t, h)
			site := sshSiteOf(&h.m.load(single)[0])
			h.failing["me@lab-box"] = "me@lab-box: Permission denied (publickey)."
			h.do(http.MethodGet, "/api/user-libraries/there?fresh=1", nil)
			for _, id := range ids {
				why := refusedText("me@lab-box")
				if id == "u-own" {
					why = "its index cannot be read"
				}
				reg.NoteSearch(libraries.Library{ID: id, Label: id, IndexRoot: libraries.RemoteRootOf(single, id)}, time.Now(), &libraries.Omission{ID: id, Label: id, Reason: why})
			}
			if got := knownIDs(h); got != "[u-a u-b u-c u-d u-e u-own] []" || tries() != 1 {
				t.Fatalf("refused: %s, %d tries", got, tries())
			}
			if err := os.Rename(filepath.Join(h.dir, "me@lab-box", "idx-u-e", "u-e"), filepath.Join(h.dir, "away")); err != nil {
				t.Fatal(err)
			}

			delete(h.failing, "me@lab-box")
			act := remote.Act(t.Context(), time.Now())
			var err error
			if strings.HasPrefix(by, "a copy") {
				_, err = h.m.Pool.RunOnce(act, site, "", []string{"true"}, 10*time.Second, nil)
			} else {
				_, err = h.m.Pool.Run(act, site, "", []string{"true"}, 10*time.Second)
			}
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(by, "a copy") {
				// No connection is left open here, so nothing looks: a look
				// would be one more sign-in.
				becomes(t, h, "reached", "[] [u-a u-b u-c u-d u-e]")
				time.Sleep(300 * time.Millisecond)
				if asks() != 0 {
					t.Errorf("%d looks with no connection open", asks())
				}
			} else {
				becomes(t, h, "reached", "[u-e] []")
				if asks() != 1 {
					t.Errorf("%d looks, not 1", asks())
				}
			}
			if n := tries(); n != 2 {
				t.Errorf("%d tries in all, not the refused one and the one that got through", n)
			}
			last, _ := h.do(http.MethodGet, "/api/user-libraries/known", nil).Body["lastSearch"].(map[string]any)
			for _, id := range ids {
				if (last[id] != nil) != (id == "u-own") {
					t.Errorf("the last search of %s: %v", id, last[id])
				}
			}
		})
	}
}

// Two people whose keys reach one cluster: that one's sign-in works again
// says nothing of the other's, who is not tried for it either.
func TestAComputerReachedAgainIsSoForThatPersonAlone(t *testing.T) {
	forgetThere(t)
	h := newHarness(t, nil)
	reg := withRegistry(t, h)
	h.auth = true
	keys := map[string]string{"ada": "key-ada", "bob": "key-bob"}
	h.m.OwnerKey = func(owner, _ string) (string, bool) { return keys[owner], true }
	h.homes["cluster-a"] = filepath.Join(h.dir, "cluster-a")
	at := "2026-12-30T00:00:00Z"
	for owner := range keys {
		for _, id := range []string{"u-1", "u-2"} {
			dir := filepath.Join(h.homes["cluster-a"], owner, id)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := h.m.appendDef(owner, libraries.UserDef{ID: id, Label: id, Site: "cluster-a", SourceRoot: &dir, IndexRoot: &dir,
				Build: &libraries.RemoteBuild{IndexDir: dir, SourceRoot: dir}, BuiltAt: &at, State: "ready"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	as := func(who string) { h.user = &auth.User{ID: who, Username: who} }
	tries := func(key string) (n int) {
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, s := range h.sessions {
			if s.key == key {
				n++
			}
		}
		return n
	}
	h.failing["cluster-a"] = "cluster-a: Permission denied (publickey)."
	for owner := range keys {
		as(owner)
		h.do(http.MethodGet, "/api/user-libraries/there?fresh=1", nil)
		for _, id := range []string{"u-1", "u-2"} {
			reg.NoteSearch(libraries.Library{ID: id, Label: id, IndexRoot: libraries.RemoteRootOf(owner, id)}, time.Now(), &libraries.Omission{ID: id, Label: id, Reason: refusedText("cluster-a")})
		}
		if got := knownIDs(h); got != "[u-1 u-2] []" {
			t.Fatalf("%s refused: %s", owner, got)
		}
	}
	delete(h.failing, "cluster-a")
	if _, err := h.m.Pool.Run(remote.Act(t.Context(), time.Now()), "cluster-a", "key-ada", []string{"true"}, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	as("ada")
	becomes(t, h, "ada reached it", "[] []")
	time.Sleep(200 * time.Millisecond)
	as("bob")
	if got := knownIDs(h); got != "[u-1 u-2] []" {
		t.Errorf("bob, whose sign-in was not tried: %s", got)
	}
	last, _ := h.do(http.MethodGet, "/api/user-libraries/known", nil).Body["lastSearch"].(map[string]any)
	if last["u-1"] == nil || last["u-2"] == nil {
		t.Errorf("bob's last searches: %v", last)
	}
	if a, b := tries("key-ada"), tries("key-bob"); a != 2 || b != 1 {
		t.Errorf("%d tries as ada and %d as bob, not 2 and 1", a, b)
	}
}
