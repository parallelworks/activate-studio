package userlibs

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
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
