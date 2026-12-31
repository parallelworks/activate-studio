package userlibs

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// A library built on another computer has a Check: it asks that computer
// again as the person's act, once a press, and changes nothing. Once the
// sign-in works, it clears "Last search failed" of each library of the
// person's on the same computer where the computer was the cause, and
// leaves a cause of a library's own (its index not readable) as it was.
func TestACheckAsksTheComputerAgainAndChangesNothing(t *testing.T) {
	forgetThere(t)
	h, sessions, _, _ := thereHarness(t, "me@shut-box", "u-a", "u-b", "u-c")
	reg := withRegistry(t, h)
	defs := func() string {
		b, _ := json.Marshal(h.m.load(single))
		return string(b)
	}
	before := defs()
	h.failing["me@shut-box"] = "me@shut-box: Permission denied (publickey)."
	refused := "me@shut-box refused the sign-in over ssh: press Check on u-a's card in Settings, Indexing, Libraries, or run ssh me@shut-box in a terminal to see why"
	lib := func(id string) libraries.Library {
		return libraries.Library{ID: id, Label: id, IndexRoot: libraries.RemoteRootOf(single, id)}
	}
	reg.NoteSearch(lib("u-a"), time.Now(), &libraries.Omission{ID: "u-a", Label: "u-a", Reason: refused})
	reg.NoteSearch(lib("u-b"), time.Now(), &libraries.Omission{ID: "u-b", Label: "u-b", Reason: refused})
	reg.NoteSearch(lib("u-c"), time.Now(), &libraries.Omission{ID: "u-c", Label: "u-c", Reason: "its index cannot be read"})
	check := func(want int) map[string]any {
		t.Helper()
		r := h.do(http.MethodPost, "/api/user-libraries/u-a/check", map[string]any{})
		if r.Status != want {
			t.Fatalf("Check: %d %v, want %d", r.Status, r.Body, want)
		}
		return r.Body
	}
	for n := range 2 {
		b := check(502)
		if e, _ := b["error"].(string); !strings.Contains(e, "me@shut-box refused the sign-in over ssh") || !strings.Contains(e, "press Check") {
			t.Fatalf("a refused Check says %v", b)
		}
		if got := sessions(); got != n+1 {
			t.Fatalf("Check %d: %d sign-in tries in all, want %d", n+1, got, n+1)
		}
	}
	delete(h.failing, "me@shut-box")
	if b := check(200); b["id"] != "u-a" {
		t.Fatalf("a Check that went through: %v", b)
	}
	for _, id := range []string{"u-a", "u-b"} {
		if _, said, ok := reg.SearchHeard(libraries.RemoteRootOf(single, id)); ok && said != nil {
			t.Errorf("%s still says its last search failed: %q", id, said.Reason)
		}
	}
	if _, said, ok := reg.SearchHeard(libraries.RemoteRootOf(single, "u-c")); !ok || said == nil || said.Reason != "its index cannot be read" {
		t.Errorf("a Check on u-a cleared u-c's own cause: %v %v", said, ok)
	}
	if after := defs(); after != before {
		t.Errorf("a Check changed the libraries:\n%s\n%s", before, after)
	}
}

// cutOff presses Check on id and cuts the request off once the computer
// has been asked, as a page reloaded meanwhile does; meanwhile runs before.
func cutOff(t *testing.T, h *harness, id string, asked func() bool, meanwhile func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(remote.Act(t.Context(), time.Now()))
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		r := httptest.NewRequest(http.MethodPost, "/api/user-libraries/"+id+"/check", strings.NewReader("{}")).WithContext(ctx)
		r.Header.Set("Content-Type", "application/json")
		h.mux.ServeHTTP(httptest.NewRecorder(), r)
	}()
	for end := time.Now().Add(10 * time.Second); !asked(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the computer was never asked")
		}
	}
	meanwhile()
	cancel()
	select {
	case <-ended:
	case <-time.After(time.Second):
		t.Fatal("the request waited on after it was cut off")
	}
}

// A page reloaded while a slow Check runs says nothing of the computer: the
// ask goes on, its answer is kept, and a page that asked meanwhile takes it.
func TestACheckCutOffGoesOnAndItsCardsAreWell(t *testing.T) {
	forgetThere(t)
	h, tries, asks, slow := thereHarness(t, "me@lab-box", "u-a", "u-b")
	reg := withRegistry(t, h)
	for _, id := range []string{"u-a", "u-b"} {
		reg.NoteSearch(libraries.Library{ID: id, Label: id, IndexRoot: libraries.RemoteRootOf(single, id)}, time.Now(), &libraries.Omission{ID: id, Label: id, Reason: refusedText("me@lab-box")})
	}
	os.WriteFile(slow, nil, 0o644)
	other := make(chan answer, 1)
	cutOff(t, h, "u-a", func() bool { return asks() == 1 }, func() {
		go func() { other <- h.do(http.MethodGet, "/api/user-libraries/there?fresh=1", nil) }()
		time.Sleep(100 * time.Millisecond)
	})
	if r := <-other; r.Status != 200 || len(r.Body["gone"].([]any)) != 0 {
		t.Fatalf("a page that asked meanwhile: %v", r.Body)
	}
	becomes(t, h, "after the Check", "[] []")
	for _, id := range []string{"u-a", "u-b"} {
		if _, said, _ := reg.SearchHeard(libraries.RemoteRootOf(single, id)); said != nil {
			t.Errorf("%s: its last search still counts: %v", id, said)
		}
	}
	if r := h.do(http.MethodGet, "/api/user-libraries/there", nil); len(r.Body["gone"].([]any)) != 0 {
		t.Errorf("the cards: %v", r.Body)
	}
	if tries() != 1 || asks() != 1 {
		t.Errorf("%d tries and %d asks, not one", tries(), asks())
	}
}

// The same for a library connected as it is, whose test is kept with it.
func TestACheckOfAConnectedLibraryCutOffKeepsNoError(t *testing.T) {
	h, _, index := sshHarness(t)
	bin, slow, asked := filepath.Join(h.dir, "slow-bin"), filepath.Join(h.dir, "slow"), filepath.Join(h.dir, "asked")
	exe(t, filepath.Join(bin, "uname"), "#!/bin/sh\n[ -e "+slow+" ] && { echo x >> "+asked+"; sleep 1; }\nexec /usr/bin/uname \"$@\"\n")
	h.path["me@linux-box"] = bin
	added := h.post("/api/user-libraries/ssh", map[string]any{"destination": "me@linux-box", "label": "Lab", "indexRoot": index})
	eq(t, added.Status, 200, "add")
	id := added.Body["id"].(string)
	os.WriteFile(slow, nil, 0o644)
	h.m.update(single, id, func(d *libraries.UserDef) { d.Error = ptr("an error from before") })
	cutOff(t, h, id, func() bool { _, err := os.Stat(asked); return err == nil }, func() {})
	for end := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		d := h.def(id)
		if d.Error == nil {
			break
		}
		if *d.Error != "an error from before" || time.Now().After(end) {
			t.Fatalf("kept: %s", *d.Error)
		}
	}
}

// While a Check runs, also once its page was reloaded, what the Studio knows
// says so of that library alone, tells it as it begins and ends, and a page
// opened meanwhile makes no second try at a computer that refuses.
func TestACheckUnderWayIsKnown(t *testing.T) {
	forgetThere(t)
	h, tries, asks, slow := thereHarness(t, "me@lab-box", "u-a", "u-b")
	withRegistry(t, h)
	told := make(chan string, 100)
	checking := func() string {
		return fmt.Sprint(h.do(http.MethodGet, "/api/user-libraries/known", nil).Body["checking"])
	}
	h.m.SetKnown(func() { told <- checking() })
	becomes := func(want string) {
		t.Helper()
		for {
			select {
			case got := <-told:
				if got == want {
					return
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("never told of %s; it is %s", want, checking())
			}
		}
	}
	os.WriteFile(slow, nil, 0o644)
	cutOff(t, h, "u-a", func() bool { return asks() == 1 }, func() { becomes("[u-a]") })
	if got := checking(); got != "[u-a]" {
		t.Fatalf("after the page was reloaded: %s", got)
	}
	h.do(http.MethodGet, "/api/user-libraries/there?fresh=1", nil)
	becomes("[]")
	if tries() != 1 || asks() != 1 {
		t.Errorf("%d tries and %d asks, not one", tries(), asks())
	}
}
